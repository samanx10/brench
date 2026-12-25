"""Summarise the raw output of run.sh: one line per run, then medians.

python3 parse.py raw/ [--compact]   ->  tool, requests/s, p50/p90/p99/max (ms), CPU seconds
"""
import glob, json, os, re, statistics as st, sys, collections

D = sys.argv[1]

if '--compact' in sys.argv:
    # Drop the per-request lists before committing: ghz "details" (one entry
    # per call, 30 MB a run) and brench "samples". Every summary field stays.
    for f in glob.glob(os.path.join(D, '*-ghz-*.out')) + glob.glob(os.path.join(D, '*-brench*-*.json')):
        d = json.load(open(f))
        if d.pop('details', None) is not None or d.pop('samples', None) is not None:
            json.dump(d, open(f, 'w'), indent=1)

def cpu(name):
    try:
        t = open(os.path.join(D, name + '.cpu')).read()
        u, s = re.search(r'user=([\d.]+) sys=([\d.]+)', t).groups()
        return float(u) + float(s)
    except Exception:
        return float('nan')

def wrk_ms(v, unit):
    return float(v) * {'us': 1e-3, 'ms': 1, 's': 1e3, 'm': 6e4}[unit]

def parse(name):
    tool = name.split('-')[1]
    out = os.path.join(D, name + '.out')
    j = os.path.join(D, name + '.json')
    r = {}
    if tool in ('brench', 'brenchnet') and not os.path.exists(j):
        # BenchmarkEngineExternal (run-s9-h1.sh https rows): its log line and req/s metric
        t = open(out).read()
        m = re.search(r'requests (\d+) failed (\d+) p50 ([\d.]+) ms p99 ([\d.]+) ms', t)
        r = dict(n=int(m.group(1)), rps=float(re.search(r'([\d.]+) req/s', t).group(1)), p50=float(m.group(3)),
                 p90=None, p99=float(m.group(4)), max=None, fail=int(m.group(2)))
    elif tool in ('brench', 'brenchnet'):
        d = json.load(open(j)); l = d['latency']; m = d['metrics']
        r = dict(n=m['totalRequests'], rps=d['throughput'], p50=l['p50'], p90=l['p90'], p99=l['p99'], max=l['max'],
                 fail=m['failedRequests'], dropped=m.get('droppedIterations', 0))
        if d.get('serviceTime'):
            r['svc_p99'] = d['serviceTime'].get('p99')
    elif tool == 'oha':
        d = json.load(open(out)); s = d['summary']; p = d['latencyPercentiles']
        n = sum((d.get('statusCodeDistribution') or {}).values())
        r = dict(n=n, rps=n / s['total'], p50=p['p50'] * 1e3, p90=p['p90'] * 1e3, p99=p['p99'] * 1e3,
                 max=s['slowest'] * 1e3,
                 # oha counts the requests still in flight when -z ends as "aborted due to deadline"
                 fail=sum(v for k, v in (d.get('errorDistribution') or {}).items() if k != 'aborted due to deadline'),
                 aborted_at_end=(d.get('errorDistribution') or {}).get('aborted due to deadline', 0))
    elif tool == 'vegeta':
        d = json.load(open(out)); l = d['latencies']
        r = dict(n=d['requests'], rps=d['throughput'], sent_rate=d['rate'], p50=l['50th'] / 1e6, p90=l['90th'] / 1e6,
                 p99=l['99th'] / 1e6, max=l['max'] / 1e6, fail=d['requests'] - sum(v for k, v in d['status_codes'].items() if k.startswith('2')))
    elif tool == 'k6':
        d = json.load(open(j))['metrics']; h = d['http_req_duration']
        r = dict(n=d['http_reqs']['count'], rps=d['http_reqs']['rate'], p50=h['med'], p90=h['p(90)'], p99=h['p(99)'], max=h['max'],
                 fail=round(d.get('http_req_failed', {}).get('value', 0) * d['http_reqs']['count']),
                 dropped=d.get('dropped_iterations', {}).get('count', 0))
    elif tool in ('wrk2', 'wrk'):
        t = open(out).read()
        pct = {float(a): wrk_ms(b, c) for a, b, c in re.findall(r'^\s*([\d.]+)%\s+([\d.]+)(us|ms|s|m)\s*$', t, re.M)}
        n = int(re.search(r'(\d+) requests in', t).group(1))
        r = dict(n=n, rps=float(re.search(r'Requests/sec:\s+([\d.]+)', t).group(1)),
                 p50=pct.get(50.0), p90=pct.get(90.0), p99=pct.get(99.0), max=pct.get(100.0),
                 fail=sum(int(x) for x in re.findall(r'(?:Non-2xx or 3xx responses|Socket errors:.*?timeout)\s*:?\s*(\d+)', t)))
    elif tool == 'ghz':
        d = json.load(open(out)); ld = {x['percentage']: x['latency'] / 1e6 for x in d['latencyDistribution'] or []}
        ok = (d.get('statusCodeDistribution') or {}).get('OK', 0)
        r = dict(n=d['count'], rps=d['rps'], p50=ld.get(50), p90=ld.get(90), p99=ld.get(99), max=d['slowest'] / 1e6, fail=d['count'] - ok)
    r['cpu'] = cpu(name)
    return r

rows = collections.defaultdict(list)
for f in sorted(glob.glob(os.path.join(D, '*.cpu'))):
    name = os.path.basename(f)[:-4]
    try:
        r = parse(name)
    except Exception as e:
        print(f'{name}: no result ({e.__class__.__name__}: {e})'); continue
    key = name.rsplit('-', 1)[0]
    rows[key].append(r)
    print(name, ' '.join(f'{k}={v:.4g}' if isinstance(v, float) else f'{k}={v}' for k, v in r.items()))
print()
print('medians over rounds (requests/s, p50/p90/p99/max ms, CPU s per 100k requests)')
for key, rs in rows.items():
    med = lambda k: st.median([x[k] for x in rs if x.get(k) is not None] or [float('nan')])
    extra = ''.join(f' {k}={med(k):.4g}' for k in ('dropped', 'svc_p99', 'sent_rate', 'aborted_at_end') if any(k in x for x in rs))
    print(f"{key:20s} n={len(rs)} rps={med('rps'):,.0f} [{min(x['rps'] for x in rs):,.0f}-{max(x['rps'] for x in rs):,.0f}] "
          f"p50={med('p50'):.3g} p90={med('p90'):.3g} p99={med('p99'):.3g} max={med('max'):.4g} fail={[x['fail'] for x in rs]} "
          f"cpu/100k={st.median(x['cpu'] / x['n'] * 1e5 for x in rs):.2f}s{extra}")
