// Search and categories (TSP §4.4).

import type { components } from "../api/schema";
import { apiRequest } from "./api";

type Schemas = components["schemas"];
export type ProviderCard = Schemas["ProviderCard"];
export type SearchPage = Schemas["SearchPage"];
export type Category = Schemas["Categories"]["items"][number];

export interface SearchQuery {
  lat: number;
  lng: number;
  radiusKm: number;
  category: string;
  name: string;
  service: string;
  /** Whole dollars; null for any price. */
  priceMax: number | null;
  /** Null for any rating. */
  ratingMin: number | null;
}

export const SEARCH_PAGE_SIZE = 20;

export const searchApi = {
  categories: () => apiRequest<{ items: Category[] }>("/v1/categories"),
  providers: (q: SearchQuery, lowBandwidth: boolean, cursor?: string) => {
    const params = new URLSearchParams({
      lat: String(q.lat),
      lng: String(q.lng),
      radius_km: String(q.radiusKm),
      limit: String(SEARCH_PAGE_SIZE),
    });
    const optional: Record<string, string | number | null | undefined> = {
      category: q.category,
      q: q.name,
      service_q: q.service,
      price_max_minor: q.priceMax === null ? null : q.priceMax * 100,
      rating_min: q.ratingMin,
      low_bandwidth: lowBandwidth ? "true" : null,
      cursor,
    };
    for (const [name, value] of Object.entries(optional)) {
      if (value !== null && value !== undefined && value !== "") {
        params.set(name, String(value));
      }
    }
    return apiRequest<SearchPage>(`/v1/search/providers?${params.toString()}`);
  },
};
