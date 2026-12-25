# Summarise pace-macos.sh output: medians of the interleaved runs per scenario.
import json, glob, sys, statistics as st, collections
tag = sys.argv[1]
rows = collections.defaultdict(list)
for f in glob.glob(f'out/{tag}-*.json'):
    _, name, pace, i = f[:-5].split('/')[-1].split('-')
    d = json.load(open(f))
    iv = d.get('intervals') or [{}]
    ph = d.get('phases') or {}
    errs = d.get('errors') or {}
    rows[(name, pace)].append(dict(
        first_req=iv[0].get('requests', 0), first_p99=iv[0].get('p99Ms', 0),
        p99=d['latency']['p99'], rps=d['metrics']['totalRequests'] / max(d.get('durationSec') or 3, 1e-9),
        failed=d['metrics']['failedRequests'], conns=ph.get('newConns') or 0,
        cmax=(ph.get('connect') or {}).get('max', 0), errs=list(errs)[:2]))
for k in sorted(rows):
    r = rows[k]
    med = lambda key: st.median(x[key] for x in r)
    print(k, 'n=%d' % len(r),
          'req/s med %d | first-second req med %d p99 med %.1f ms | run p99 med %.1f | connect max med %.1f (max %.1f) ms | failed %s | conns %d-%d'
          % (med('rps'), med('first_req'), med('first_p99'), med('p99'), med('cmax'), max(x['cmax'] for x in r),
             [x['failed'] for x in r], min(x['conns'] for x in r), max(x['conns'] for x in r)), r[0]['errs'])
