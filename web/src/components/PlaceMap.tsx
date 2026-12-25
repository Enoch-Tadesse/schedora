import { useEffect, useRef, type ReactNode } from "react";
import { Browser, circleMarker, map as createMap, tileLayer } from "leaflet";
import "leaflet/dist/leaflet.css";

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
    tileLayer("https://tile.openstreetmap.org/{z}/{x}/{y}.png", {
      maxZoom: 19,
      attribution: '&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a>',
    }).addTo(map);
    const color = getComputedStyle(document.documentElement).getPropertyValue("--accent-ink").trim() || "#b23f12";
    circleMarker([lat, lng], { radius: 10, color: "#ffffff", weight: 3, fillColor: color, fillOpacity: 1, interactive: false }).addTo(map);
    return () => {
      map.remove();
    };
  }, [lat, lng]);
  return <div ref={box} className="map" role="region" aria-label={label} />;
}
