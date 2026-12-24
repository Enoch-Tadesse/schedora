import { useQuery } from "@tanstack/react-query";

import { bookingApi } from "../../lib/bookingApi";

export function useProviderPage(slug: string) {
  return useQuery({ queryKey: ["public-provider", slug], queryFn: () => bookingApi.providerPage(slug) });
}

export function useBooking(bookingId: string, enabled: boolean) {
  return useQuery({
    queryKey: ["booking", bookingId],
    queryFn: () => bookingApi.get(bookingId),
    enabled,
    // The business may confirm or decline while the page is open.
    refetchOnWindowFocus: "always",
  });
}
