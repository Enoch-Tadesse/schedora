# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

- **Customers in Ethiopia**, mostly on Android phones (Chrome on Android 8 and later, Safari on iOS 16.4 and later), often outdoors or on the move, on slow or metered mobile data. They want to find a salon, barber, clinic or tutor, see real availability and book a slot in under a minute without calling.
- **Guests** browse and find a provider's earliest open slot before signing in.
- **Provider owners** run one single-location business with 1 to 15 staff. They want a calendar that cannot be double-booked and that protects them from unpaid no-shows.
- **Receptionists** sit at a front desk all day and add walk-ins and phone bookings in seconds. They have no billing or policy access.
- **Staff members** (barbers, doctors, tutors) see their own day and record what actually happened.
- **Platform admins** verify providers, resolve disputes, moderate reviews and declare regional incidents.

## Product Purpose

Schedora is a mobile-first booking marketplace. Customers book time slots and providers run staff calendars that PostgreSQL guarantees can never be double-booked. Success means no double bookings, fewer no-shows, at least 40% of bookings made by customers themselves, and providers active every week (PRD-2026-001 §2).

## Positioning

Small Ethiopian service businesses take bookings by phone, paper and chat today, and generic calendar tools neither prevent conflicts across staff nor enforce deposits, cancellation rules and reminders. Schedora does all of that at no per-message cost: reminders are Web Push and an in-app inbox only.

## Operating Context

- A single Progressive Web App, in English only, with no app-store package. It is installable, and Web Push on iPhone needs it on the Home Screen.
- Sign-in is Telegram or Google only: no passwords, SMS or OTP. Owners and admins use TOTP two-step verification.
- Payments happen outside the app, directly to the provider by Telebirr, CBE Birr, bank transfer or cash. Providers confirm them by hand.
- Front desks may lose connection; the calendar then shows the last loaded data read-only, and writes are never queued offline.

## Capabilities and Constraints

- Three areas: Customer (the default), Provider (scoped to one selected business) and Admin. Navigation is role-based (UI_FLOW_SPEC §3.2).
- Times always show AM or PM and the provider's zone abbreviation; dates show the weekday. Money shows "ETB", with decimals only when santim are not zero.
- Text is sentence case with no exclamation marks. Transient notices are a 2-second top message, never a bottom snackbar.
- Low-bandwidth mode is on when the device asks to save data: no images, no maps, 20 items per list.
- No third-party analytics, error trackers, Google Maps or any service that sends personal data abroad (data residency is an open legal decision). Fonts and assets are self-hosted.
- Hidden and missing resources look the same (404, never 403).
- Undecided: final brand identity and production domains (PRD Q11). Decision 28 on design tokens is being settled by this design work.

## Brand Commitments

- Name: Schedora.
- Brand colours set by the owner: Midnight Navy `#0E1836` and Dark Blue `#2F5FA7` as the base, Sunset Orange `#FF6B35` as the accent. References: `inspirations/` (a dusk navy-to-blue scene with one orange sun; a rounded, pill-based mobile calendar; a calm sidebar scheduling app).
- Typeface: Onest, self-hosted.
- Theme: light first, dark when the device asks.
- Voice: plain, calm and specific. Errors say what happened and what to do next.

## Evidence on Hand

- Product and flow specs: `docs/prd/schedora.md`, `docs/spec/schedora-tech-spec.md`, `docs/ui/UI_FLOW_SPEC.md` (kept locally, not in git).
- No real provider names, photos, reviews or customer data exist yet. Demo content must be labelled synthetic.

## Product Principles

1. Correctness is visible: what the screen shows is what the database guarantees, and conflicts are explained, never hidden.
2. Respect slow networks and small screens first; desktop is the wide case, not the base case.
3. Every state is designed: loading, empty, offline, conflict and failure each tell the user what to do next.
4. One rule, one place: global behaviour (errors, retries, time, money) is implemented once and reused by every screen.
5. Nobody is punished for something the system or an outage caused.

## Accessibility & Inclusion

WCAG 2.2 AA. Every interactive element is reachable by keyboard and screen reader with a text label, status is never conveyed by colour alone, touch targets are at least 44 px, and motion honours `prefers-reduced-motion` (NFR-017).
