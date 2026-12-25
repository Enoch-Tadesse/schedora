import { useCallback, useState } from "react";

import { deviceKeys, readDevice, writeDevice } from "../../lib/device";
import type { Position } from "../../lib/geolocation";
import { areaAt, parseArea, roundPosition, type Area } from "./areas";

/** Where to search, remembered on this device. */
export function useArea(): { area: Area | null; setArea: (place: Position) => Area } {
  const [area, set] = useState(() => parseArea(readDevice(deviceKeys.searchArea)));
  const setArea = useCallback((place: Position) => {
    const next = areaAt(roundPosition(place));
    writeDevice(deviceKeys.searchArea, JSON.stringify({ lat: next.lat, lng: next.lng }));
    set(next);
    return next;
  }, []);
  return { area, setArea };
}
