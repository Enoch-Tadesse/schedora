// Where to search without the device's location (PUB-04).
//
// Interim list until its source is decided (OD-14, UQ-18): the sub-cities of
// Addis Ababa with approximate centers.

import type { Position } from "../../lib/geolocation";

export interface Area extends Position {
  /** Null for the device's own position. */
  name: string | null;
}

export const areas: ReadonlyArray<Area & { name: string }> = [
  { name: "Addis Ketema", lat: 9.037, lng: 38.734 },
  { name: "Akaky Kaliti", lat: 8.893, lng: 38.789 },
  { name: "Arada", lat: 9.037, lng: 38.752 },
  { name: "Bole", lat: 8.995, lng: 38.79 },
  { name: "Gullele", lat: 9.066, lng: 38.733 },
  { name: "Kirkos", lat: 9.003, lng: 38.762 },
  { name: "Kolfe Keranio", lat: 9.008, lng: 38.696 },
  { name: "Lemi Kura", lat: 9.035, lng: 38.87 },
  { name: "Lideta", lat: 9.01, lng: 38.733 },
  { name: "Nifas Silk-Lafto", lat: 8.956, lng: 38.733 },
  { name: "Yeka", lat: 9.039, lng: 38.81 },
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
