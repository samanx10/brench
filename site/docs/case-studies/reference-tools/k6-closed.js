// k6 closed loop: N VUs, each sends its next request when the last returns.
import http from 'k6/http';
export const options = { discardResponseBodies: true, summaryTrendStats: ['min', 'med', 'p(90)', 'p(99)', 'p(99.9)', 'max'] };
export default function () { http.get(__ENV.URL); }
