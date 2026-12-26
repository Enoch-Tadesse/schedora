import { useEffect, useRef, type ReactNode } from "react";
import { Browser, divIcon, map as createMap, marker, tileLayer } from "leaflet";
import "leaflet/dist/leaflet.css";

import { pinHtml } from "./pin";

export interface PlaceMapProps {
  lat: number;
  lng: number;
  label: string;
}

/** A small map with one pin. Load it lazily and never in low-bandwidth mode (TSP §6.1). */
export default function PlaceMap({ lat, lng, label }: PlaceMapProps): ReactNode {
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!box.current) {
      return;
    }
    // One finger scrolls the page on a phone, not the map.
    const map = createMap(box.current, { scrollWheelZoom: false, dragging: !Browser.mobile }).setView([lat, lng], 16);
    map.attributionControl.setPrefix(false);
    tileLayer("https://tile.openstreetmap.org/{z}/{x}/{y}.png", {
      maxZoom: 19,
      attribution: '&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a>',
    }).addTo(map);
    marker([lat, lng], { icon: divIcon({ className: "map-pin", html: pinHtml, iconSize: [42, 42], iconAnchor: [4, 40] }), interactive: false, keyboard: false }).addTo(map);
    return () => {
      map.remove();
    };
  }, [lat, lng]);
  return <div ref={box} className="map" role="region" aria-label={label} />;
}
