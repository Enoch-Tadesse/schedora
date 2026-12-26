// Where to search without the device's location (PUB-04).
//
// Interim list until its source is decided (OD-14, UQ-18): New York
// neighborhoods with approximate centers.

import type { Position } from "../../lib/geolocation";

export interface Area extends Position {
  /** Null for the device's own position. */
  name: string | null;
}

export const areas: ReadonlyArray<Area & { name: string }> = [
  { name: "Astoria", lat: 40.764, lng: -73.923 },
  { name: "Bedford-Stuyvesant", lat: 40.687, lng: -73.942 },
  { name: "Brooklyn Heights", lat: 40.696, lng: -73.995 },
  { name: "Chelsea", lat: 40.746, lng: -74.001 },
  { name: "East Village", lat: 40.727, lng: -73.984 },
  { name: "Gramercy", lat: 40.737, lng: -73.984 },
  { name: "Harlem", lat: 40.811, lng: -73.946 },
  { name: "Long Island City", lat: 40.745, lng: -73.949 },
  { name: "Lower East Side", lat: 40.715, lng: -73.984 },
  { name: "Midtown", lat: 40.755, lng: -73.984 },
  { name: "Park Slope", lat: 40.671, lng: -73.977 },
  { name: "SoHo", lat: 40.723, lng: -74.001 },
  { name: "Tribeca", lat: 40.716, lng: -74.009 },
  { name: "Upper East Side", lat: 40.774, lng: -73.957 },
  { name: "Upper West Side", lat: 40.787, lng: -73.975 },
  { name: "West Village", lat: 40.736, lng: -74.004 },
  { name: "Williamsburg", lat: 40.714, lng: -73.958 },
];

/** Three decimals are about 100 m: enough to search by, and no exact address in the link. */
export function roundPosition({ lat, lng }: Position): Position {
  return { lat: Number(lat.toFixed(3)), lng: Number(lng.toFixed(3)) };
}

export function areaAt({ lat, lng }: Position): Area {
  return areas.find((a) => a.lat === lat && a.lng === lng) ?? { name: null, lat, lng };
}

export function parseArea(raw: string | null): Area | null {
  try {
    const value: unknown = JSON.parse(raw ?? "null");
    if (typeof value !== "object" || value === null) {
      return null;
    }
    const { lat, lng } = value as Partial<Position>;
    return typeof lat === "number" && typeof lng === "number" ? areaAt({ lat, lng }) : null;
  } catch {
    return null;
  }
}
