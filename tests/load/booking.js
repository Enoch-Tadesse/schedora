// S06-AC8 / NFR-001 smoke: POST /v1/bookings must have p95 <= 300 ms.
//
// Run against a freshly seeded local stack (go run ./cmd/seed) with the fake
// sign-in service up:
//   k6 run tests/load/booking.js
// Each iteration signs in as a new customer and books two free times, the most
// one business allows a customer. A sign-in counts twice against the limit per
// address, so start the API with SIGNIN_RATE_LIMIT_PER_MINUTE=100 or more. The
// run fills real calendar time: use a throwaway database.
//
// Each customer also saves a device at the fake push service, so the run
// doubles as the load for NFR-005 (messages within 60 seconds, S12-AC6).
import http from 'k6/http';
import exec from 'k6/execution';
import { check } from 'k6';

const BASE = __ENV.API_URL || 'http://127.0.0.1:8080';
const PROVIDER = __ENV.PROVIDER_ID || 'prv_seed0000000000000001';
const SERVICE = __ENV.SERVICE_ID || 'svc_seed0000000000000001';
const CUSTOMERS = 40;
const PER_CUSTOMER = 2;
// A made-up browser's public key and secret; nobody reads these pushes.
const DEVICE_KEYS = {
  p256dh: 'BDLF03Eb8QSERTjA3ljsli1VqYucKval7PKujN08-ulvJUPT7HGqGGy0pFT-T3ihCZNRegalrTrc3HiGSQcBUTo',
  auth: 'dSyFvm60tNWBm3F43_5YmQ',
};

export const options = {
  scenarios: {
    booking: { executor: 'shared-iterations', vus: 4, iterations: CUSTOMERS, maxDuration: '60s' },
  },
  thresholds: {
    'http_req_duration{kind:booking}': ['p(95)<=300'],
    checks: ['rate==1'],
  },
};

const headers = { 'Content-Type': 'application/json', 'X-Schedora-Client': 'web' };

// The cleanup buffer makes neighbouring starts overlap: keep every fourth.
export function setup() {
  const starts = [];
  const today = Date.now(); // UTC days are close enough: the first is two days ahead
  for (let week = 0; week < 4 && starts.length < CUSTOMERS * PER_CUSTOMER; week += 1) {
    const from = new Date(today + (2 + week * 14) * 86400 * 1000).toISOString().slice(0, 10);
    const res = http.get(`${BASE}/v1/providers/${PROVIDER}/availability?service_id=${SERVICE}&from_date=${from}&days=14`, { headers });
    for (const day of res.json('data.days')) {
      day.slots.filter((_, i) => i % 4 === 0).forEach((s) => starts.push(s.start));
    }
  }
  return { starts };
}

export default function (data) {
  const n = exec.scenario.iterationInTest;
  const login = http.get(`${BASE}/v1/auth/telegram/start?return_to=%2F`);
  login.submitForm({ fields: { sub: `tg_load_${Date.now()}_${n}`, name: `Load ${n}` }, params: { redirects: 1 } });
  const attendee = http.get(`${BASE}/v1/me/attendees`, { headers }).json('data.items.0.id');
  const device = { endpoint: `https://push.localhost/send/load-${Date.now()}-${n}`, keys: DEVICE_KEYS, platform: 'android' };
  check(http.post(`${BASE}/v1/me/push-subscriptions`, JSON.stringify(device), { headers }), { 'device is saved': (r) => r.status === 201 });

  for (let i = 0; i < PER_CUSTOMER; i += 1) {
    // Half the list apart, so one customer never overlaps themselves.
    const start = data.starts[n + i * CUSTOMERS];
    const request = { provider_id: PROVIDER, service_id: SERVICE, start, attendee_id: attendee };
    const quote = http.post(`${BASE}/v1/quotes`, JSON.stringify(request), { headers }).json('data');
    const res = http.post(
      `${BASE}/v1/bookings`,
      JSON.stringify(Object.assign(request, {
        policy_version_id: quote.policy_version_id,
        accepted_total_minor: quote.total.amount_minor,
      })),
      { headers: Object.assign({ 'Idempotency-Key': `load-${Date.now()}-${n}-${i}` }, headers), tags: { kind: 'booking' } },
    );
    check(res, { 'status is 201': (r) => r.status === 201 });
  }
}
