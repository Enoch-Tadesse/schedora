import { useEffect, useRef } from "react";
import { divIcon, latLngBounds, map as createMap, marker, tileLayer, type Map, type Marker } from "leaflet";
import "leaflet/dist/leaflet.css";

import type { Position } from "../lib/geolocation";
import { pinHtml } from "./pin";

export interface MapPlace {
  id: string;
  name: string;
  location: Position;
}

export interface ResultsMapProps {
  /** Where the search started. */
  center: Position;
  places: MapPlace[];
  /** The place pointed at in the list. */
  activeId: string | null;
  label: string;
  onOpen: (id: string) => void;
}

const icon = (size: number) => divIcon({ className: "map-pin", html: pinHtml, iconSize: [size, size], iconAnchor: [4, size - 2] });

/** Every result on one map, beside the list. Load it lazily and never in low-bandwidth mode (TSP §6.1). */
export default function ResultsMap({ center, places, activeId, label, onOpen }: ResultsMapProps) {
  const box = useRef<HTMLDivElement>(null);
  const map = useRef<Map | null>(null);
  const pins = useRef(new globalThis.Map<string, Marker>());
  const open = useRef(onOpen);
  useEffect(() => {
    open.current = onOpen;
  }, [onOpen]);

  useEffect(() => {
    if (!box.current) {
      return;
    }
    const created = createMap(box.current, { scrollWheelZoom: true });
    created.attributionControl.setPrefix(false);
    tileLayer("https://tile.openstreetmap.org/{z}/{x}/{y}.png", {
      maxZoom: 19,
      attribution: '&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a>',
    }).addTo(created);
    map.current = created;
    // The pane keeps its share of the window when that changes size.
    const watch = new ResizeObserver(() => created.invalidateSize());
    watch.observe(box.current);
    return () => {
      watch.disconnect();
      map.current = null;
      created.remove();
    };
  }, []);

  const { lat, lng } = center;
  useEffect(() => {
    const target = map.current;
    if (!target) {
      return;
    }
    const drawn = pins.current;
    for (const place of places) {
      const pin = marker([place.location.lat, place.location.lng], { icon: icon(38), riseOnHover: true })
        .bindTooltip(place.name, { direction: "top", offset: [14, -34] })
        .on("click", () => open.current(place.id))
        .addTo(target);
      pin.getElement()?.setAttribute("aria-label", place.name);
      drawn.set(place.id, pin);
    }
    if (places.length > 0) {
      const all = latLngBounds(places.map((p) => [p.location.lat, p.location.lng] as [number, number])).extend([lat, lng]);
      target.fitBounds(all, { padding: [56, 56], maxZoom: 15, animate: false });
    } else {
      target.setView([lat, lng], 13, { animate: false });
    }
    return () => {
      drawn.forEach((pin) => pin.remove());
      drawn.clear();
    };
  }, [places, lat, lng]);

  useEffect(() => {
    pins.current.forEach((pin, id) => {
      const active = id === activeId;
      pin.getElement()?.setAttribute("data-active", String(active));
      pin.setZIndexOffset(active ? 1000 : 0);
      if (active) {
        pin.openTooltip();
      } else {
        pin.closeTooltip();
      }
    });
  }, [activeId, places]);

  return <div ref={box} className="map h-full rounded-none" role="region" aria-label={label} />;
}
