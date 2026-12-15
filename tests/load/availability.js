// S05-AC6 / NFR-002 smoke: availability for one staff-day must have
// p95 <= 150 ms from the cache and <= 400 ms from PostgreSQL.
//
// Run against the seeded local stack (go run ./cmd/seed):
//   k6 run tests/load/availability.js
// The uncached scenario asks for a different date on every request, so each
// one misses the cache. Redis-off runs reuse the uncached threshold: stop
// Redis and run with CACHED_P95=400.
//
// The availability limit is 120 per minute per IP, so each scenario sends
// one request per second. With Redis down the limit is 10 per minute: use
// TIME_UNIT=7s there.
import http from 'k6/http';
import { check } from 'k6';

const BASE = __ENV.API_URL || 'http://localhost:8080';
const PROVIDER = __ENV.PROVIDER_ID || 'prv_seed0000000000000001';
const SERVICE = __ENV.SERVICE_ID || 'svc_seed0000000000000001';
const STAFF = __ENV.STAFF_ID || 'stf_seed0000000000000001';
const CACHED_P95 = Number(__ENV.CACHED_P95 || 150);
const TIME_UNIT = __ENV.TIME_UNIT || '1s';

export const options = {
  scenarios: {
    cached: {
      executor: 'constant-arrival-rate',
      rate: 1, timeUnit: TIME_UNIT, duration: '50s', preAllocatedVUs: 2,
      exec: 'cached', tags: { kind: 'cached' },
    },
    uncached: {
      executor: 'constant-arrival-rate',
      rate: 1, timeUnit: TIME_UNIT, duration: '50s', preAllocatedVUs: 2,
      startTime: '65s', exec: 'uncached', tags: { kind: 'uncached' },
    },
  },
  thresholds: {
    'http_req_duration{kind:cached}': [`p(95)<=${CACHED_P95}`],
    'http_req_duration{kind:uncached}': ['p(95)<=400'],
    checks: ['rate==1'],
  },
};

function localDate(offsetDays) {
  // Addis Ababa is UTC+3 all year.
  const d = new Date(Date.now() + 3 * 3600 * 1000 + offsetDays * 86400 * 1000);
  return d.toISOString().slice(0, 10);
}

function get(date) {
  const url = `${BASE}/v1/providers/${PROVIDER}/availability?service_id=${SERVICE}&staff_id=${STAFF}&from_date=${date}&days=1`;
  const res = http.get(url, { headers: { Accept: 'application/json', 'X-Schedora-Client': 'web' } });
  check(res, { 'status is 200': (r) => r.status === 200 });
}

export function cached() {
  get(localDate(3));
}

let n = 0;
export function uncached() {
  n += 1;
  get(localDate(4 + (n % 50)));
}
