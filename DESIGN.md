---
name: Schedora
description: Booking marketplace for Ethiopia, light first, dusk navy and sunset orange.
colors:
  midnight-navy: "#0e1836"
  dusk-band-low: "#1c2f66"
  dark-blue: "#2f5fa7"
  dark-blue-deep: "#254d8a"
  sunset-orange: "#ff6b35"
  sunset-ink: "#b23f12"
  sunset-soft: "#ffe7dc"
  morning-sky: "#f4f7fc"
  paper: "#ffffff"
  haze: "#e8eef8"
  hairline: "#d3dbea"
  hairline-strong: "#a9b6cf"
  ink-secondary: "#46557a"
  sky-soft: "#e3ebf8"
  success: "#1d7a4b"
  warning: "#8f5b00"
  danger: "#b4232c"
typography:
  display:
    fontFamily: "Onest, system-ui, sans-serif"
    fontSize: "1.75rem"
    fontWeight: 700
    lineHeight: 1.286
    letterSpacing: "-0.02em"
  title:
    fontFamily: "Onest, system-ui, sans-serif"
    fontSize: "1.375rem"
    fontWeight: 600
    lineHeight: 1.273
    letterSpacing: "-0.02em"
  heading:
    fontFamily: "Onest, system-ui, sans-serif"
    fontSize: "1.125rem"
    fontWeight: 600
    lineHeight: 1.333
  body:
    fontFamily: "Onest, system-ui, sans-serif"
    fontSize: "1rem"
    fontWeight: 400
    lineHeight: 1.5
  small:
    fontFamily: "Onest, system-ui, sans-serif"
    fontSize: "0.875rem"
    fontWeight: 400
    lineHeight: 1.429
  caption:
    fontFamily: "Onest, system-ui, sans-serif"
    fontSize: "0.75rem"
    fontWeight: 500
    lineHeight: 1.333
rounded:
  control: "999px"
  field: "12px"
  card: "16px"
  sheet: "20px"
spacing:
  "1": "4px"
  "2": "8px"
  "3": "12px"
  "4": "16px"
  "5": "24px"
  "6": "32px"
  "7": "48px"
  "8": "64px"
components:
  button-primary:
    backgroundColor: "{colors.dark-blue}"
    textColor: "{colors.paper}"
    typography: "{typography.heading}"
    rounded: "{rounded.control}"
    padding: "0 24px"
    height: "44px"
  button-primary-hover:
    backgroundColor: "{colors.dark-blue-deep}"
  button-secondary:
    backgroundColor: "{colors.paper}"
    textColor: "{colors.midnight-navy}"
    rounded: "{rounded.control}"
    padding: "0 24px"
    height: "44px"
  field-input:
    backgroundColor: "{colors.paper}"
    textColor: "{colors.midnight-navy}"
    typography: "{typography.body}"
    rounded: "{rounded.field}"
    padding: "0 16px"
    height: "44px"
  card:
    backgroundColor: "{colors.paper}"
    rounded: "{rounded.card}"
    padding: "24px"
  chip:
    backgroundColor: "{colors.haze}"
    textColor: "{colors.ink-secondary}"
    typography: "{typography.caption}"
    rounded: "{rounded.control}"
    padding: "0 12px"
    height: "28px"
  top-message:
    backgroundColor: "{colors.midnight-navy}"
    textColor: "{colors.paper}"
    typography: "{typography.small}"
    rounded: "{rounded.control}"
---

# Design System: Schedora

## Overview

**Creative North Star: "Addis at dusk"**

Schedora is used at the end of a working day: a customer on a mid-range Android phone, on a slow connection, booking a haircut for tomorrow; a receptionist with a calendar open between walk-ins. The system takes its light from that hour. A navy dusk band sits across the top of every screen, the day's work sits beneath it on a cool, morning-clear surface, and the sun (one small orange disc) marks what is happening now.

The look is calm and plain on purpose. Times, prices and names carry the screen, and the chrome stays quiet. Orange is rare enough that it means something wherever it appears: the brand mark, "now", the selected item, or the request in flight. The palette comes from the owner's own references (a city skyline under a navy sky, and an orange sun at the horizon), so nothing here is a default.

Rejected on purpose: SaaS gradient washes, glassmorphism, drop shadows under every card, bottom snackbars, and title-case marketing copy.

**Key Characteristics:**
- A navy dusk band in both themes, with a soft blue glow rising from its lower edge.
- A 2px horizon line under the band, along which an orange sun travels while the app is loading or saving.
- Cool blue-white surfaces in light mode and deep navy surfaces in dark mode. The device chooses the theme.
- Onest throughout, with hierarchy shown by weight, not by size jumps.
- Pills for small controls, 16px cards, and hairline borders instead of shadows.

## Colors

The palette is a dusk sky over a clear morning page: two blues carry everything, and one orange marks the moment.

### Primary
- **Dark Blue** (#2f5fa7): every primary action, link and focus ring, and the selected state in navigation. In dark mode, link text lifts to #7fa6e6, but filled buttons keep #2f5fa7 so white labels still pass contrast.
- **Midnight Navy** (#0e1836): primary text in light mode, the top of the dusk band, the top message pill, and the dark-mode background.

### Tertiary
- **Sunset Orange** (#ff6b35): the sun dot in the wordmark, the horizon sun, the GLB-05 and GLB-07 status marks, and "now" markers. **Sunset Ink** (#b23f12) is the text-safe form, for orange words on light surfaces.

### Neutral
- **Morning Sky** (#f4f7fc): page background in light mode.
- **Paper** (#ffffff): cards, fields, the drawer body and dialogs.
- **Haze** (#e8eef8): sunken wells, skeletons and chips.
- **Hairline** (#d3dbea) and **Hairline Strong** (#a9b6cf): borders on cards and lists (hairline), and on controls (strong).
- **Ink Secondary** (#46557a): ledes, hints, metadata and roles.

### Named Rules
**The One Sun Rule.** Each view shows at most one orange element besides the wordmark dot. If two things are orange, one of them is wrong.

**The Status Pair Rule.** Success, warning and danger always come with an icon and a text label. Colour alone never carries a state.

## Typography

**Font:** Onest (self-hosted variable WOFF2, weights 100 to 900, Latin and Latin Extended subsets), with a system-ui fallback. Its round, open shapes stay readable on low-DPI screens, and its figures line up in times and prices when `tabular-nums` is applied.

### Hierarchy
- **Display** (700, 1.75rem/2.25rem, -0.02em): status-page headings only (GLB-05, GLB-06, GLB-07).
- **Title** (600, 1.375rem/1.75rem, -0.02em): the page `h1`.
- **Heading** (600, 1.125rem/1.5rem): card and section headings, button labels and the wordmark.
- **Body** (400, 1rem/1.5rem): everything people read, at line lengths of 65 to 75 characters or fewer.
- **Small** (400, 0.875rem/1.25rem): metadata, hints and field errors.
- **Caption** (500, 0.75rem/1rem): chips and the drawer's section titles. Sentence case, never all caps.

**The Weight Not Size Rule.** To rank two things, change the weight or the colour before the size. The scale has six steps and stays at six.

## Layout

The customer area is one centred column, at most 45rem wide. The provider and admin areas widen to 80rem for calendars and tables. Screen padding is 16px on phones and 24px from 40rem up. Spacing follows a 4px grid (4, 8, 12, 16, 24, 32, 48 and 64px). Pages stack their sections with a 24px gap, and cards hold a 24px inset. Every interactive target is at least 44px high. The band is sticky and the drawer opens from the right edge, so content columns never move when chrome appears.

## Elevation & Depth

The system is flat in light mode and tonal in dark mode. Cards sit on hairline borders, and in dark mode on a lighter navy (#16224a over #0e1836). Only true overlays get a shadow.

**Shadow Vocabulary**
- **Overlay** (`0 12px 32px -8px rgb(14 24 54 / 0.35)`): the drawer, dialogs and the top message. Nothing else.

**The Overlay Only Rule.** A shadow means the element floats above the page and will go away. Cards, buttons and fields never get one.

## Shapes

Small controls (buttons, chips, segmented switches, the menu button and the top message) are full pills (999px), so they read as things you can press. Fields are 12px, so they read as places to type. Cards and list groups are 16px. Sheets and dialogs are 20px. Borders are 1px; card and list groups use Hairline, and controls use Hairline Strong.

## Components

**Buttons.** Pill buttons, 44px tall, with labels in heading weight. Primary is a Dark Blue fill with white text. Secondary is Paper with a strong hairline. Quiet is text only. Danger is reserved for destructive confirmations. While loading, a button keeps its width, shows a spinner and sets `aria-busy`. Disabled buttons drop to 50% opacity. Focus shows a 2px Dark Blue ring offset by 2px.

**Fields.** Each field has a label above, an optional hint, and an error below with a warning icon. An invalid field gets a danger border and `aria-invalid`, keeps what was typed, and takes focus when it is the first error.

**Cards and lists.** A card is a Paper panel with a 16px radius and a hairline border. A list inside a card separates rows with hairlines rather than gaps.

**Navigation (GLB-01 drawer).** A right-hand `dialog` with a dusk header showing the name and role. Below it come the area switch (segmented pills), the business list, the destinations (an icon and label, with the current one on Sky Soft), the low-bandwidth switch, and Sign in or Sign out in the footer. Escape, the backdrop or the browser Back button closes it.

**Banners.** Offline (GLB-03, warning), incident (GLB-04, info) and update available (GLB-05, info) stack full-width under the band, each with an icon and text.

**Top message (GLB-02).** A navy pill fixed under the band, with an orange dot and an optional link. It stays for 2 seconds, and a new message replaces the old one. It is never a bottom snackbar.

**Status pages (GLB-05, GLB-06, GLB-07).** A small sun-on-horizon mark (orange for problems, blue for calm states), a Display heading that receives focus, one line of help, and one primary action. GLB-07 adds the request ID in a monospace code.

**Signature: the horizon.** A 2px line under the band. While any query or mutation is in flight, an orange sun travels along it. Under reduced motion the sun stays still at the centre.

## Do's and Don'ts

### Do:
- **Do** use Dark Blue (#2f5fa7) for every primary action and Sunset Orange (#ff6b35) only for "now", selection and the brand sun.
- **Do** show times as "9:00 AM EAT" and money as "ETB 350" or "ETB 350.50", through `web/src/lib/format.ts`.
- **Do** keep every target at least 44px and every focus ring visible.
- **Do** write sentence case without exclamation marks. The message catalog lint enforces this.
- **Do** pair every status colour with an icon and text.

### Don't:
- **Don't** put a shadow on a card, button or field. Shadows are for overlays only.
- **Don't** use gradient washes, glass blur or decorative illustration on working screens. The dusk band is the only gradient.
- **Don't** show transient notices at the bottom of the screen. Use the 2-second top message.
- **Don't** load images in low-bandwidth mode or on screens that work without them.
- **Don't** add a second typeface or a monospace font for data labels. Use Onest with tabular figures.
