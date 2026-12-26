// S15-AC2 / NFR-003 smoke: GET /v1/search/providers must have p95 <= 500 ms
// over 2,000 businesses.
//
// Run against the seeded local stack:
//   go run ./cmd/seed && go run ./cmd/seed search-load 2000
//   k6 run tests/load/search.js
// The limit is 60 searches per minute per IP, so this sends one per second.
import http from 'k6/http';
import { check } from 'k6';

const BASE = __ENV.API_URL || 'http://localhost:8080';

export const options = {
  scenarios: {
    search: { executor: 'constant-arrival-rate', rate: 1, timeUnit: '1s', duration: '55s', preAllocatedVUs: 5 },
  },
  thresholds: {
    http_req_duration: ['p(95)<=500'],
    checks: ['rate==1'],
  },
};

// From the usual search to the widest one with every filter.
const queries = [
  'radius_km=5',
  'radius_km=5&category=salon',
  'radius_km=50',
  'radius_km=50&rating_min=4&price_max_minor=30000',
  'radius_km=50&q=selam',
  'radius_km=50&service_q=massage',
  'radius_km=50&category=clinic&q=sheger%20studio&service_q=consult&rating_min=3&price_max_minor=90000',
  'radius_km=1&q=nobody%20here',
];

export default function () {
  const query = queries[__ITER % queries.length];
  const lat = 40.7484 + ((__ITER % 7) - 3) / 100;
  const res = http.get(`${BASE}/v1/search/providers?lat=${lat}&lng=-73.9857&${query}`, {
    headers: { Accept: 'application/json', 'X-Schedora-Client': 'web' },
  });
  check(res, {
    'status is 200': (r) => r.status === 200,
    'has cards or alternatives': (r) => r.json('data.items').length > 0 || r.json('data.alternatives') !== undefined,
  });
}
