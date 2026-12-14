---
version: 1
slug: "web-src-app-tsx"
primary_target: "web/src/App.tsx"
related_targets: ["web/src/styles/tokens.css"]
---

# App shell and global surfaces (S03)

- Scope: web/src app shell, GLB-01 to GLB-07, design tokens, shared components.
- Mode: Operate.
- Audience: customers on Android phones outdoors; front desks indoors all day; admins on desktop.
- Job: every global rule (errors, retries, offline, update, time, money) implemented once, so feature stages only build screens.
- Constraints: UI_FLOW_SPEC §2, TSP Appendix C (rewritten from this direction), PRODUCT.md, WCAG 2.2 AA, 44px targets, low-bandwidth mode.

## Direction contract

THESIS: Schedora is the calm moment before an appointment: a navy-to-blue dusk with one orange sun that only ever marks "now" or "chosen". It refuses the grey SaaS sidebar shell where colour is an afterthought.

OWN-WORLD: Midnight navy #0E1836 owns the header band and the dark theme ground; dark blue #2F5FA7 carries primary actions and links; sunset orange #FF6B35 is reserved for the current time, the selected day or slot, and the one thing to look at. Light content surfaces are a cool blue-tinted white. Onest throughout, tight 1.2 scale, rank by weight. Pills for small controls, 16px cards, borders not shadows.

STORY: The visitor sees where they are (area, business, page), what the app is doing (loading, offline, updating), and the one action to take next, then gets on with booking or running the day.

FIRST VIEWPORT: A navy dusk band across the top holding the Schedora wordmark, the area label and the menu control (44px), with a soft blue glow low in the band and a small orange sun dot in the wordmark. Below it the content region on the light surface, max 720px for customers and 1280px for provider and admin. Global banners slot between band and content. The top message drops from under the band.

FORM: Addis at dusk, impeccable's pick, list position 1 of 7; seed:417cc9c54a378ce1. Raises kept from declined challengers: split-flap board (columns never move), character catalogue (finished items go grey), timetable rack (rank by weight, not size).

FINISH: "unreviewed and undocumented is unfinished; this build ends with the finish review, the verdict, DESIGN.md, and every shipping raster carrying its provenance"
