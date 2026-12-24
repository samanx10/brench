import json,glob,sys,statistics as st,collections
tag=sys.argv[1]
rows=collections.defaultdict(list)
for f in glob.glob(f'out/{tag}-*.json'):
    _,name,pace,i=f[:-5].split('/')[-1].split('-')
    d=json.load(open(f))
    iv=d.get('intervals') or [{}]
    ph=d.get('phases') or {}
    errs=d.get('errors') or {}
    refused=sum(v for k,v in errs.items() if 'refused' in k.lower() or 'reset' in k.lower())
    rows[(name,pace)].append(dict(first_req=iv[0].get('requests',0),first_p99=iv[0].get('p99Ms',0),first_max=iv[0].get('maxMs',0),
        p99=d['latency']['p99'],total=d['metrics']['totalRequests'],failed=d['metrics']['failedRequests'],refused=refused,
        conns=(ph.get('newConnections') or ph.get('newConns') or 0),errs=list(errs)[:2]))
for k in sorted(rows):
    r=rows[k]
    med=lambda key: st.median(x[key] for x in r)
    print(k, 'n=%d'%len(r), 'first-second req med %d p99 med %.1f ms max med %.1f | run p99 med %.1f | failed %s | conns %s'%(med('first_req'),med('first_p99'),med('first_max'),med('p99'),[x['failed'] for x in r],[x['conns'] for x in r]), r[0]['errs'])
