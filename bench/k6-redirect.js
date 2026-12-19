// k6 load script for GET /:code. Configure with environment variables:
//   MODE=closed   VUS=50                 closed loop (max throughput)
//   MODE=rate     RATE=1000              constant arrival rate
//   MODE=hammer   RATE=5                 one client over the rate limit (expects 302 and 429)
// Common: WARMUP=10 DURATION=60 BASE=http://127.0.0.1:8080 CODES=codes.json
import http from 'k6/http';
import { Counter } from 'k6/metrics';
import exec from 'k6/execution';

const BASE = __ENV.BASE || 'http://127.0.0.1:8080';
const MODE = __ENV.MODE || 'closed';
const WARMUP = parseInt(__ENV.WARMUP || '10');
const DURATION = parseInt(__ENV.DURATION || '60');
const RATE = parseInt(__ENV.RATE || '1000');
const VUS = parseInt(__ENV.VUS || '50');
const codes = JSON.parse(open(__ENV.CODES || 'codes.json'));

const status = {};
for (const s of [302, 404, 429, 500, 0]) {
  status[s] = new Counter('status_' + s);
}

function phaseScenario(phase, start, dur) {
  const tags = { phase: phase };
  if (MODE === 'closed') {
    return { executor: 'constant-vus', vus: VUS, duration: dur + 's', startTime: start + 's', tags: tags, exec: 'hit' };
  }
  return {
    executor: 'constant-arrival-rate',
    rate: RATE, timeUnit: '1s', duration: dur + 's', startTime: start + 's',
    preAllocatedVUs: Math.max(50, Math.floor(RATE / 10)),
    maxVUs: Math.max(200, RATE),
    tags: tags, exec: 'hit',
  };
}

const scenarios = {};
if (WARMUP > 0) scenarios.warmup = phaseScenario('warmup', 0, WARMUP);
scenarios.measure = phaseScenario('measure', WARMUP, DURATION);

export const options = {
  scenarios: scenarios,
  summaryTrendStats: ['avg', 'med', 'p(90)', 'p(95)', 'p(99)', 'max'],
  discardResponseBodies: true,
  thresholds: {
    // Empty-effect thresholds only create the per-phase submetrics in the summary.
    'http_req_duration{phase:measure}': ['max>=0'],
    'http_req_failed{phase:measure}': ['rate>=0'],
    'http_reqs{phase:measure}': ['count>=0'],
  },
};

export function hit() {
  const code = codes[Math.floor(Math.random() * codes.length)];
  const res = http.get(BASE + '/' + code, {
    redirects: 0,
    responseCallback: MODE === 'hammer' ? http.expectedStatuses(302, 429) : http.expectedStatuses(302),
  });
  if (exec.scenario.name === 'measure') {
    const c = status[res.status];
    (c || status[0]).add(1);
  }
}

export function handleSummary(data) {
  return { [__ENV.OUT || 'summary.json']: JSON.stringify(data, null, 2) };
}
