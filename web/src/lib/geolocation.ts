export interface Position {
  lat: number;
  lng: number;
}

export type LocationProblem = "denied" | "unavailable";

/** The device's position, or why there is none. The browser asks for permission. */
export function locate(options: PositionOptions = { timeout: 15_000, maximumAge: 300_000 }): Promise<Position | LocationProblem> {
  if (!("geolocation" in navigator)) {
    return Promise.resolve("unavailable");
  }
  return new Promise((resolve) => {
    navigator.geolocation.getCurrentPosition(
      ({ coords }) => resolve({ lat: coords.latitude, lng: coords.longitude }),
      (error) => resolve(error.code === error.PERMISSION_DENIED ? "denied" : "unavailable"),
      options,
    );
  });
}
