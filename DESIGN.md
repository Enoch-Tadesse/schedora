---
name: Schedora
description: Booking marketplace for local services in New York. Dragon fruit on stone, light first.
colors:
  pitaya: "#bd1150"
  pitaya-ink: "#b30f4b"
  pitaya-deep: "#8c0a3a"
  pitaya-soft: "#fce9f0"
  leaf: "#3b441a"
  leaf-rail: "#333b16"
  leaf-bright: "#c3d15c"
  leaf-soft: "#eef2d6"
  seed: "#201619"
  flesh: "#ffffff"
  stone: "#faf7f4"
  stone-sunken: "#f2ebe4"
  hairline: "#e6dcd3"
  hairline-strong: "#96857a"
  ink-secondary: "#685a5c"
  success: "#4c5a14"
  warning: "#855000"
  danger: "#a3280f"
typography:
  display:
    fontFamily: "Onest, system-ui, sans-serif"
    fontSize: "clamp(3.25rem, 5vw, 5rem)"
    fontWeight: 750
    lineHeight: 1.02
    letterSpacing: "-0.035em"
  title:
    fontFamily: "Onest, system-ui, sans-serif"
    fontSize: "2.125rem"
    fontWeight: 700
    lineHeight: 1.176
    letterSpacing: "-0.025em"
  heading:
    fontFamily: "Onest, system-ui, sans-serif"
    fontSize: "1.25rem"
    fontWeight: 650
    lineHeight: 1.4
    letterSpacing: "-0.012em"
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
    fontWeight: 550
    lineHeight: 1.333
rounded:
  badge: "6px"
  control: "10px"
  card: "14px"
  sheet: "18px"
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
    backgroundColor: "{colors.pitaya}"
    textColor: "{colors.flesh}"
    rounded: "{rounded.control}"
    padding: "0 20px"
    height: "44px"
  button-secondary:
    backgroundColor: "{colors.flesh}"
    textColor: "{colors.seed}"
    rounded: "{rounded.control}"
    padding: "0 20px"
    height: "44px"
  field-input:
    backgroundColor: "{colors.flesh}"
    textColor: "{colors.seed}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    padding: "0 14px"
    height: "44px"
  card:
    backgroundColor: "{colors.flesh}"
    rounded: "{rounded.card}"
    padding: "24px"
  badge:
    backgroundColor: "{colors.stone-sunken}"
    textColor: "{colors.seed}"
    typography: "{typography.caption}"
    rounded: "{rounded.badge}"
    padding: "0 8px"
    height: "24px"
  top-message:
    backgroundColor: "{colors.seed}"
    textColor: "{colors.flesh}"
    rounded: "{rounded.control}"
---

# Design System: Schedora

## Overview

**Creative North Star: "Dragon fruit on stone"**

The palette is one object: a cut dragon fruit on travertine. Pitaya magenta is the skin, olive is the leaf scales, white is the flesh, near-black is the seed, and the page is the warm stone underneath. The owner chose the picture. Each colour has one job, so a person can tell where they are and what to press without reading.

Desktop comes first. The front desk keeps the calendar open all day on a wide screen, and customers compare businesses side by side. A phone gets the same content in one column.

**Key characteristics:**
- Each area has its own ground: white header for customers, an olive rail for a business, a seed-black rail for administration.
- The home page opens on full pitaya, header included, with a photo cut by one long curve.
- Real photos of the work: hands, tools, rooms. No illustrations of shops.
- Side-by-side layouts: results beside a map, steps beside a summary, staff beside each other on a time grid.
- Onest throughout, large and tight for titles, plain for everything else.

## Colors

### Primary
- **Pitaya** (#bd1150): the filled primary button, the selected day or time, the current-time line, map pins and the home hero. **Pitaya Ink** (#b30f4b) is the same colour for text and links. **Pitaya Deep** (#8c0a3a) is its hover text and the active item on the home header. **Pitaya Soft** (#fce9f0) marks what is selected or confirmed.

### Secondary
- **Leaf** (#3b441a) and **Leaf Rail** (#333b16): the owner band and the business rail. **Leaf Bright** (#c3d15c) marks the current page on the rail. **Leaf Soft** (#eef2d6) with the success ink (#4c5a14) means finished, bookable or reliable.

### Neutral
- **Stone** (#faf7f4) is the page, **Flesh** (#ffffff) is cards and fields, **Stone Sunken** (#f2ebe4) is wells, skeletons and neutral badges.
- **Seed** (#201619) is text, the administration rail and the top message.

Dark mode follows the device. It keeps the grounds of the rails and the hero, moves the page to a warm near-black (#181113), and lifts pitaya text to #ff86ae.

### Named Rules
**The Skin Means Go Rule.** A pitaya fill is the way forward on a screen. Destructive buttons are tinted and outlined, never filled, so the two cannot be confused.

**The Status Pair Rule.** Every status has words. Colour alone never carries a state.

## Typography

**Font:** Onest (self-hosted variable WOFF2), with a system-ui fallback. Times and prices use tabular figures.

- **Display:** the home headline only.
- **Title:** the page `h1`; 1.625rem on a phone. A business's own name may go to 3rem.
- **Heading:** sections, cards and dialogs.
- **Body, Small, Caption:** reading text, facts and hints, badges and hour labels.

Sizes are fixed steps, except the home headline. Rank inside a page comes from weight.

## Layout

Customer pages are 78rem wide, the workspace fills up to 90rem beside a 16rem rail. The search page runs to the window's edges. From 64rem up:
- **Search:** results at 53%, a sticky map at 47%. Pointing at a result lifts its pin.
- **Business page:** a wide photo, then services beside a sticky card with the map and contact buttons.
- **Booking:** steps beside a sticky summary of the choices so far.
- **Calendar:** hours run down, one column per person. Block height is time.
- **Settings and account:** section name at left, fields at right.

Below 64rem the same content stacks, the menu moves into the drawer, and the map and the home page's list of businesses are left out to save data. Screen padding is 16, 24 and 40 px. Every target is at least 44 px high.

## Elevation & Depth

Flat, with hairlines. Shadows belong to things that float over the page: the drawer, dialogs, the top message, map pins and the search card on the home photo.

## Shapes

Controls 10 px, cards 14 px, photos and dialogs 18 px, badges 6 px. Circles are for category buttons, avatars and switches. The hero's long curve appears once.

## Components

Built on shadcn/ui (`web/src/components/ui`), restyled through the tokens. The app's own `Button`, `Field`, `Notice` and `Icon` wrap them; screens use those.

- **Buttons:** primary, secondary (white, outlined), quiet (text), danger (tinted), inverse (white on leaf). A busy button keeps its place, shows a spinner and sets `aria-busy`.
- **Lists:** rows in one card, split by hairlines. A date tile leads each appointment.
- **Calendar blocks:** soft pitaya for confirmed, a dashed amber outline for requests, soft leaf for completed.
- **Dialogs:** the native drawer and `Modal`. Radix dialogs inject style tags, which the content security policy blocks.
- **Icons:** Lucide line icons at one stroke width, behind the names in `Icon.tsx`.
- **Mark:** a dragon fruit cut open with a crown of leaf scales.

Motion is 150 to 260 ms with one ease-out curve, for state changes only. Reduced motion turns it off.

## Do's and Don'ts

### Do:
- **Do** use the width on desktop: put the thing being compared or summarised beside the list.
- **Do** show times as "9:00 AM EST" and money as "$35", through `web/src/lib/format.ts`.
- **Do** record the source and licence of every photo in `cmd/seed/photos/CREDITS.md`.

### Don't:
- **Don't** put small labels above headings, or a coloured bar on one side of a card.
- **Don't** use gradients, glass blur or shop illustrations.
- **Don't** show notices at the bottom of the screen. Use the 2-second top message.
- **Don't** load photos or maps in low-bandwidth mode.
