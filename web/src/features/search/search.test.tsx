import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { messages } from "../../lib/messages";
import type { ProviderCard } from "../../lib/searchApi";
import { apiError, json, ok, renderApp, stubFetch, type FetchHandler } from "../../test/harness";
import { areas } from "./areas";
import { parseSearch, searchPath } from "./query";

vi.mock("../../sw/register", () => ({
  registerServiceWorker: vi.fn(),
  applyServiceWorkerUpdate: vi.fn(),
}));

afterEach(() => {
  vi.unstubAllGlobals();
});

/** What the test is sure to have. */
function sure<T>(value: T | undefined | null): T {
  if (value === undefined || value === null) {
    throw new Error("missing in the test");
  }
  return value;
}

const soho = sure(areas.find((a) => a.name === "SoHo"));
const inSoHo = `lat=${soho.lat}&lng=${soho.lng}`;

function card(slug: string, overrides: Partial<ProviderCard> = {}): ProviderCard {
  return {
    id: `prv_${slug}`,
    slug,
    name: `Shop ${slug}`,
    category: "salon",
    time_zone: "Africa/Addis_Ababa",
    location: { lat: 9, lng: 38.79 },
    distance_km: 1.2,
    rating_average: 4.5,
    review_count: 12,
    price_from: { amount_minor: 50000, currency: "USD" },
    earliest_slot: { start: "2030-06-04T06:00:00Z", service_id: "svc_1", staff_id: "stf_1" },
    reliability_band: "reliable",
    photo_url: "/media/att_1",
    ...overrides,
  };
}

/** Answers searches and keeps their query strings. */
function serve(pages: (params: URLSearchParams) => Response, handlers: Record<string, FetchHandler> = {}) {
  const asked: URLSearchParams[] = [];
  stubFetch({
    "/v1/categories": () => ok({ items: [{ key: "salon", label: "Salon" }, { key: "spa", label: "Spa" }] }),
    "/v1/search/providers": (_, url) => {
      const params = new URLSearchParams(url.split("?")[1]);
      asked.push(params);
      return pages(params);
    },
    ...handlers,
  });
  return asked;
}

const none = { items: [], next_cursor: null };

function geolocation(answer: { lat: number; lng: number } | "denied") {
  vi.stubGlobal("navigator", {
    ...window.navigator,
    userAgent: "test",
    onLine: true,
    geolocation: {
      getCurrentPosition: (done: PositionCallback, failed: PositionErrorCallback) =>
        answer === "denied"
          ? failed({ code: 1, PERMISSION_DENIED: 1 } as GeolocationPositionError)
          : done({ coords: { latitude: answer.lat, longitude: answer.lng } } as GeolocationPosition),
    },
  });
}

describe("PUB-01 Home", () => {
  it("asks for an area first, then searches, and remembers both", async () => {
    const asked = serve(() => ok(none));
    const { unmount } = renderApp("/");
    fireEvent.click(await screen.findByRole("button", { name: "Spa" }));
    const modal = await screen.findByRole("dialog", { name: messages.chooseArea });
    fireEvent.change(within(modal).getByLabelText(messages.neighborhoodInCity), { target: { value: "soh" } });
    expect(within(modal).getAllByRole("listitem")).toHaveLength(1);
    fireEvent.click(within(modal).getByRole("button", { name: "SoHo" }));
    expect(await screen.findByRole("heading", { name: messages.searchResults })).toBeInTheDocument();
    await waitFor(() => expect(asked).toHaveLength(1));
    expect(Object.fromEntries(sure(asked[0]))).toEqual({ lat: String(soho.lat), lng: String(soho.lng), radius_km: "5", limit: "20", category: "spa" });
    expect(window.location.search).toBe(`?category=spa&${inSoHo}`);
    unmount();

    renderApp("/");
    expect(await screen.findByText("SoHo")).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: new RegExp(`^Spa.*${messages.lastSearched}`) })).toBeInTheDocument();
  });

  it("searches by name, and ignores one letter with a hint", async () => {
    window.localStorage.setItem("schedora.search-area", JSON.stringify(soho));
    const asked = serve(() => ok(none));
    renderApp("/");
    const name = await screen.findByLabelText(messages.businessNameOptional);
    fireEvent.change(name, { target: { value: "h" } });
    expect(screen.getByText(messages.typeTwoLetters)).toBeInTheDocument();
    fireEvent.change(name, { target: { value: "hana" } });
    fireEvent.click(screen.getByRole("button", { name: messages.search }));
    await waitFor(() => expect(asked).toHaveLength(1));
    expect(sure(asked[0]).get("q")).toBe("hana");
  });

  it("uses the device's place, not to the metre", async () => {
    geolocation({ lat: 9.012345, lng: 38.765432 });
    serve(() => ok(none));
    renderApp("/");
    fireEvent.click(await screen.findByRole("button", { name: messages.useMyLocation }));
    expect(await screen.findByText(messages.yourLocation)).toBeInTheDocument();
    expect(window.localStorage.getItem("schedora.search-area")).toBe('{"lat":9.012,"lng":38.765}');
  });

  it("forgets a slow location once an area is chosen", async () => {
    let answer: PositionCallback = () => undefined;
    vi.stubGlobal("navigator", {
      ...window.navigator,
      userAgent: "test",
      onLine: true,
      geolocation: { getCurrentPosition: (done: PositionCallback) => (answer = done) },
    });
    serve(() => ok(none));
    renderApp("/");
    // Both the page and the dialog are looking when SoHo is chosen.
    fireEvent.click(await screen.findByRole("button", { name: messages.useMyLocation }));
    const late = [answer];
    fireEvent.click(screen.getByRole("button", { name: "Spa" }));
    const modal = await screen.findByRole("dialog", { name: messages.chooseArea });
    fireEvent.click(within(modal).getByRole("button", { name: messages.useMyLocation }));
    late.push(answer);
    fireEvent.click(within(modal).getByRole("button", { name: "SoHo" }));
    await screen.findByRole("heading", { name: messages.searchResults });
    await act(async () => late.forEach((done) => done({ coords: { latitude: 9.1, longitude: 38.1 } } as GeolocationPosition)));
    expect(window.location.search).toBe(`?category=spa&${inSoHo}`);
    expect(window.localStorage.getItem("schedora.search-area")).toBe(JSON.stringify({ lat: soho.lat, lng: soho.lng }));
  });

  it("offers the list when the place is refused", async () => {
    geolocation("denied");
    serve(() => ok(none));
    renderApp("/");
    fireEvent.click(await screen.findByRole("button", { name: messages.useMyLocation }));
    const modal = await screen.findByRole("dialog", { name: messages.chooseArea });
    expect(within(modal).getByText(messages.searchLocationDenied)).toBeInTheDocument();
  });

  it("keeps the fixed categories when the list fails", async () => {
    serve(() => ok(none), { "/v1/categories": () => apiError(500, "INTERNAL", "internal server error") });
    renderApp("/");
    expect(await screen.findByRole("button", { name: "Clinic" })).toBeInTheDocument();
  });
});

describe("PUB-02 Search results", () => {
  it("shows what helps to choose, and links the earliest time to the booking flow", async () => {
    serve(() =>
      ok({
        items: [card("a"), card("b", { earliest_slot: null, reliability_band: null, review_count: 0, rating_average: null, photo_url: undefined })],
        next_cursor: null,
      }),
    );
    renderApp(`/search?${inSoHo}&category=salon`);
    const list = await screen.findByRole("list", { name: messages.searchResults });
    const items = within(list).getAllByRole("listitem");
    const [a, b] = [sure(items[0]), sure(items[1])];
    expect(within(a).getByText("Salon, 1.2 km away")).toBeInTheDocument();
    expect(within(a).getByText("4.5 out of 5 from 12 reviews")).toBeInTheDocument();
    expect(within(a).getByText("From $500")).toBeInTheDocument();
    expect(within(a).getByText(messages.reliable)).toBeInTheDocument();
    expect(within(a).getByRole("link", { name: "Book Shop a, Tue, 4 Jun at 9:00 AM EAT" })).toHaveAttribute(
      "href",
      "/p/a/book?step=time&service=svc_1&start=2030-06-04T06%3A00%3A00Z",
    );
    expect(a.querySelector("img")).toHaveAttribute("src", "/media/att_1");
    expect(within(b).getByText(messages.noReviews)).toBeInTheDocument();
    expect(within(b).getByRole("link", { name: `${messages.checkAvailability}, Shop b` })).toHaveAttribute("href", "/p/b");
  });

  it("asks for no photos in low-bandwidth mode", async () => {
    window.localStorage.setItem("schedora.low-bandwidth", "on");
    const asked = serve(() => ok({ items: [card("a")], next_cursor: null }));
    renderApp(`/search?${inSoHo}`);
    await screen.findByRole("link", { name: "Shop a" });
    expect(sure(asked[0]).get("low_bandwidth")).toBe("true");
    expect(document.querySelector("img")).toBeNull();
  });

  it("appends more pages", async () => {
    const asked = serve((p) => ok(p.get("cursor") ? { items: [card("b")], next_cursor: null } : { items: [card("a")], next_cursor: "next" }));
    renderApp(`/search?${inSoHo}`);
    fireEvent.click(await screen.findByRole("button", { name: messages.loadMore }));
    expect(await screen.findByRole("link", { name: "Shop b" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Shop a" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: messages.loadMore })).toBeNull();
    expect(asked.map((p) => p.get("cursor"))).toEqual([null, "next"]);
  });

  it("offers businesses further away when nothing matches", async () => {
    serve(() => ok({ ...none, alternatives: { providers: [card("far", { distance_km: 8 })] } }));
    renderApp(`/search?${inSoHo}`);
    expect(await screen.findByText(messages.noMatches)).toBeInTheDocument();
    const nearby = screen.getByRole("region", { name: messages.furtherAway });
    expect(within(nearby).getByRole("link", { name: "Shop far" })).toBeInTheDocument();
  });

  it("applies and clears filters through the address", async () => {
    const asked = serve(() => ok(none));
    renderApp(`/search?category=salon&${inSoHo}&q=hana`);
    fireEvent.click(await screen.findByRole("button", { name: messages.filters }));
    let drawer = await screen.findByRole("dialog", { name: messages.filters });
    fireEvent.change(within(drawer).getByLabelText(messages.highestPrice), { target: { value: "12.5" } });
    fireEvent.click(within(drawer).getByRole("button", { name: messages.apply }));
    expect(within(drawer).getByText(messages.wholeDollars)).toBeInTheDocument();
    fireEvent.change(within(drawer).getByLabelText(messages.highestPrice), { target: { value: "500" } });
    fireEvent.change(within(drawer).getByLabelText(messages.lowestRating), { target: { value: "4" } });
    fireEvent.change(within(drawer).getByLabelText(messages.serviceName), { target: { value: "cut" } });
    fireEvent.change(within(drawer).getByLabelText(messages.distance), { target: { value: "10" } });
    fireEvent.click(within(drawer).getByRole("button", { name: messages.apply }));
    await waitFor(() => expect(asked).toHaveLength(2));
    expect(window.location.search).toBe(`?category=salon&${inSoHo}&radius=10&q=hana&service_q=cut&price_max=500&rating_min=4`);
    expect(sure(asked[1]).get("price_max_minor")).toBe("50000");
    const active = screen.getByRole("list", { name: messages.activeFilters });
    expect(within(active).getAllByRole("listitem").map((i) => i.textContent)).toEqual([
      "Salon", "SoHo", "Within 10 km", "Name: hana", "Service: cut", "Up to $500", "Rated 4 or more",
    ]);

    fireEvent.click(screen.getByRole("button", { name: messages.filters }));
    drawer = await screen.findByRole("dialog", { name: messages.filters });
    fireEvent.click(within(drawer).getByRole("button", { name: messages.clear }));
    await waitFor(() => expect(window.location.search).toBe(`?category=salon&${inSoHo}&q=hana`));
  });

  it("takes a filter that is not valid out of the address", async () => {
    const asked = serve((p) =>
      p.get("category") === "bakery"
        ? json(400, { success: false, error: { code: "VALIDATION_FAILED", message: "Not valid.", details: { fields: { category: "must be one of" } } } })
        : ok({ items: [card("a")], next_cursor: null }),
    );
    renderApp(`/search?${inSoHo}&radius=900&category=bakery&rating_min=4`);
    await screen.findByText(messages.filterRemoved); // first: it goes after two seconds
    expect(await screen.findByRole("link", { name: "Shop a" })).toBeInTheDocument();
    expect(window.location.search).toBe(`?${inSoHo}&rating_min=4`);
    expect(sure(asked.at(-1)).get("radius_km")).toBe("5");
  });

  it("asks where to search when the address and the device do not say", async () => {
    const asked = serve(() => ok(none));
    renderApp("/search?category=salon");
    expect(await screen.findByText(messages.whereToSearch)).toBeInTheDocument();
    expect(asked).toHaveLength(0);
    fireEvent.click(screen.getByRole("button", { name: messages.chooseArea }));
    fireEvent.click(await screen.findByRole("button", { name: "SoHo" }));
    await waitFor(() => expect(window.location.search).toBe(`?category=salon&${inSoHo}`));
  });

  it("uses the last area for an address without one", async () => {
    window.localStorage.setItem("schedora.search-area", JSON.stringify(soho));
    serve(() => ok(none));
    renderApp("/search?category=salon");
    await waitFor(() => expect(window.location.search).toBe(`?category=salon&${inSoHo}`));
  });
});

describe("the search address", () => {
  it("reads back what it wrote", () => {
    const filters = { radiusKm: 12, category: "spa", name: "a & b", service: "", priceMax: 300, ratingMin: 4.5 };
    const params = new URLSearchParams(searchPath({ lat: 9, lng: 38.7 }, filters).split("?")[1]);
    expect(parseSearch(params)).toEqual({ query: { lat: 9, lng: 38.7, ...filters }, filters, bad: [] });
  });

  it("names every parameter that cannot be used", () => {
    const { query, bad } = parseSearch(new URLSearchParams("lat=91&lng=x&radius=0.5&q=a&price_max=1.5&rating_min=6"));
    expect(query).toBeNull();
    expect(bad).toEqual(["lat", "lng", "radius", "q", "price_max", "rating_min"]);
  });
});
