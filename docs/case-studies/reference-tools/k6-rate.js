// k6 open model: constant-arrival-rate keeps starting iterations on schedule
// while the target is slow, spawning VUs up to maxVUs.
import http from 'k6/http';
export const options = {
  discardResponseBodies: true,
  scenarios: { open: { executor: 'constant-arrival-rate', rate: Number(__ENV.RATE), timeUnit: '1s',
    duration: __ENV.DUR, preAllocatedVUs: 200, maxVUs: 2000 } },
  summaryTrendStats: ['min', 'med', 'p(90)', 'p(99)', 'p(99.9)', 'max'],
};
export default function () { http.get(__ENV.URL); }
