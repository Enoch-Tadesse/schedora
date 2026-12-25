// The address of PUB-02 holds the whole search, so refresh and Back restore it.

import type { Position } from "../../lib/geolocation";
import { formatMoney } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import type { SearchQuery } from "../../lib/searchApi";

export const DEFAULT_RADIUS_KM = 5;
export const radiusChoices = [2, 5, 10, 20, 50];
export const ratingChoices = [3, 4, 4.5];
export const MIN_TEXT = 2;

export interface ParsedSearch {
  /** Null when the address has no usable place. */
  query: SearchQuery | null;
  filters: Omit<SearchQuery, "lat" | "lng">;
  /** Parameters that cannot be used. */
  bad: string[];
}

export function parseSearch(params: URLSearchParams): ParsedSearch {
  const bad: string[] = [];
  const number = (name: string, ok: (n: number) => boolean): number | null => {
    const raw = params.get(name);
    if (raw === null || raw === "") {
      return null;
    }
    const value = Number(raw);
    if (Number.isFinite(value) && ok(value)) {
      return value;
    }
    bad.push(name);
    return null;
  };
  const text = (name: string): string => {
    const value = (params.get(name) ?? "").trim();
    if (value !== "" && (value.length < MIN_TEXT || value.length > 80)) {
      bad.push(name);
      return "";
    }
    return value;
  };
  const lat = number("lat", (n) => Math.abs(n) <= 90);
  const lng = number("lng", (n) => Math.abs(n) <= 180);
  const filters = {
    radiusKm: number("radius", (n) => n >= 1 && n <= 50) ?? DEFAULT_RADIUS_KM,
    category: params.get("category") ?? "",
    name: text("q"),
    service: text("service_q"),
    priceMax: number("price_max", (n) => Number.isInteger(n) && n > 0 && n <= 1_000_000_000),
    ratingMin: number("rating_min", (n) => n >= 1 && n <= 5),
  };
  return { query: lat === null || lng === null ? null : { lat, lng, ...filters }, filters, bad };
}

export function searchPath(place: Position | null, filters: Partial<Omit<SearchQuery, "lat" | "lng">>): string {
  const params = new URLSearchParams();
  const add = (name: string, value: string | number | null | undefined) => {
    if (value !== null && value !== undefined && value !== "") {
      params.set(name, String(value));
    }
  };
  add("category", filters.category);
  add("lat", place?.lat);
  add("lng", place?.lng);
  add("radius", filters.radiusKm === DEFAULT_RADIUS_KM ? null : filters.radiusKm);
  add("q", filters.name);
  add("service_q", filters.service);
  add("price_max", filters.priceMax);
  add("rating_min", filters.ratingMin);
  return `/search?${params.toString()}`;
}

/** The address parameter behind a field that the API refused. */
export const paramOfField: Record<string, string> = {
  lat: "lat",
  lng: "lng",
  radius_km: "radius",
  category: "category",
  q: "q",
  service_q: "service_q",
  price_max_minor: "price_max",
  rating_min: "rating_min",
};

/** The active filters in words, the distance always among them. */
export function filterTexts(f: Omit<SearchQuery, "lat" | "lng">): string[] {
  return [
    fillMessage(messages.withinKm, { km: f.radiusKm }),
    f.name ? fillMessage(messages.namedLike, { text: f.name }) : "",
    f.service ? fillMessage(messages.offering, { text: f.service }) : "",
    f.priceMax === null ? "" : fillMessage(messages.upToPrice, { price: formatMoney(f.priceMax * 100) }),
    f.ratingMin === null ? "" : fillMessage(messages.ratedAtLeast, { rating: f.ratingMin }),
  ].filter(Boolean);
}
