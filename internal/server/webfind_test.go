package server

import (
	"strings"
	"testing"
)

// The Find view's terminal line, latency format, SLO line and chart.
func TestWebFind(t *testing.T) {
	got := runWebModule(t, `
const { fmtFindMs, findCli, sloLatency, findChart } = await import('./js/find.js');
console.log([0.9823, 13.21, 845.2, 1200, 0, -1].map(fmtFindMs).join('|'));
console.log(findCli({ url: 'http://127.0.0.1:8080/api?a=1&b=2', slo: 'p99<200ms,error-rate<1%', start: 50, stepSeconds: 10, warmupSeconds: 2, precision: 0.05 }));
console.log(findCli({ url: 'https://api.example.com/', method: 'POST', headers: { Authorization: 'Bearer x' }, body: '{}', slo: 'p95<1s', start: 100, max: 5000, stepSeconds: 5, warmupSeconds: 0, precision: 0.1 }));
const steps = [
  { n: 1, rate: 50, p99Ms: 12, pass: true, checks: [{ metric: 'error-rate', op: '<', threshold: 1, unit: '%' }, { metric: 'p99', op: '<', threshold: 0.2, unit: 's' }] },
  { n: 2, rate: 100, p99Ms: 400, pass: false, why: 'p99 was 400 ms' },
  { n: 3, rate: 75, p99Ms: 300, pass: false, repeated: true },
];
console.log(JSON.stringify(sloLatency(steps)), JSON.stringify(sloLatency([{ checks: [{ metric: 'error-rate', op: '<', threshold: 1, unit: '%' }] }])));
const svg = findChart(steps, sloLatency(steps));
console.log([svg.includes('class="pt pass"'), svg.includes('class="pt fail"'), svg.includes('class="pt rep"'), svg.includes('SLO p99 &lt; 200 ms'), svg.includes('2 steps') || svg.includes('3 steps, 1 passed'), findChart([], null) === ''].join(','));
console.log(findCli({ url: 'http://10.0.0.5/', slo: 'p99<1s', start: 50, stepSeconds: 10, warmupSeconds: 2, precision: 0.05 }));
console.log(findCli({ url: 'http://127.0.0.1:8080/a', scenario: { mode: 'sequence', steps: [{ url: 'http://127.0.0.1:8080/a' }, { url: 'http://127.0.0.1:8080/b' }] }, slo: 'p99<1s', start: 50, stepSeconds: 10, warmupSeconds: 2, precision: 0.05 }));
console.log(findChart(steps, null, 'iterations/s').includes('rate, iterations/s'));
`)
	want := strings.Join([]string{
		`0.982 ms|13.2 ms|845 ms|1.20 s|0 ms|n/a`,
		`brench find 'http://127.0.0.1:8080/api?a=1&b=2' --slo 'p99<200ms,error-rate<1%' --allow-loopback`,
		`brench find https://api.example.com/ --slo 'p95<1s' -m POST -H 'Authorization: …' -b … --start 100 --max 5000 --step-duration 5s --warmup 0s --precision 10%`,
		`{"metric":"p99","ms":200} null`,
		`true,true,true,true,true,true`,
		`brench find http://10.0.0.5/ --slo 'p99<1s' --allow-private`,
		`brench find -f brench.json --slo 'p99<1s' --allow-loopback`,
		`true`,
	}, "\n")
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
