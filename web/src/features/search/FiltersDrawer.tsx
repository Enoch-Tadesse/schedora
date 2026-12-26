import { useRef, useState, type FormEvent } from "react";

import { Button } from "../../components/Button";
import { Field, SelectField } from "../../components/Field";
import { Modal } from "../../components/Modal";
import { useFocusFirstError } from "../../hooks/useFocusFirstError";
import { fillMessage, messages } from "../../lib/messages";
import type { SearchQuery } from "../../lib/searchApi";
import { DEFAULT_RADIUS_KM, MIN_TEXT, radiusChoices, ratingChoices } from "./query";

type Filters = Omit<SearchQuery, "lat" | "lng">;

const withCurrent = (choices: number[], current: number | null) =>
  current === null || choices.includes(current) ? choices : [...choices, current].sort((a, b) => a - b);

/** PUB-03 Search filters. */
export function FiltersDrawer({ filters, onApply, onClose }: { filters: Filters; onApply: (filters: Filters) => void; onClose: () => void }) {
  const [price, setPrice] = useState(filters.priceMax === null ? "" : String(filters.priceMax));
  const [rating, setRating] = useState(filters.ratingMin === null ? "" : String(filters.ratingMin));
  const [service, setService] = useState(filters.service);
  const [radius, setRadius] = useState(String(filters.radiusKm));
  const [tried, setTried] = useState(0);
  const form = useRef<HTMLFormElement>(null);
  useFocusFirstError(form, tried);

  const priceBad = price.trim() !== "" && !/^[1-9]\d{0,8}$/.test(price.trim());
  const serviceBad = service.trim().length === 1;

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (priceBad || serviceBad) {
      setTried((n) => n + 1);
      return;
    }
    onApply({
      ...filters,
      priceMax: price.trim() === "" ? null : Number(price.trim()),
      ratingMin: rating === "" ? null : Number(rating),
      service: service.trim(),
      radiusKm: Number(radius),
    });
  };

  return (
    <Modal title={messages.filters} variant="drawer" onClose={onClose}>
      <form ref={form} className="stack" noValidate onSubmit={submit}>
        <Field
          label={messages.highestPrice}
          inputMode="numeric"
          className="tabular"
          value={price}
          error={tried > 0 && priceBad ? messages.wholeDollars : undefined}
          onChange={(e) => setPrice(e.target.value)}
        />
        <SelectField label={messages.lowestRating} value={rating} onChange={(e) => setRating(e.target.value)}>
          <option value="">{messages.anyRating}</option>
          {withCurrent(ratingChoices, filters.ratingMin).map((r) => (
            <option key={r} value={r}>
              {fillMessage(messages.ratingAndUp, { rating: r })}
            </option>
          ))}
        </SelectField>
        <Field
          label={messages.serviceName}
          type="search"
          minLength={MIN_TEXT}
          maxLength={80}
          value={service}
          error={tried > 0 && serviceBad ? messages.typeTwoLetters : undefined}
          onChange={(e) => setService(e.target.value)}
        />
        <SelectField label={messages.distance} value={radius} onChange={(e) => setRadius(e.target.value)}>
          {withCurrent(radiusChoices, filters.radiusKm).map((km) => (
            <option key={km} value={km}>
              {fillMessage(messages.upToKm, { km })}
            </option>
          ))}
        </SelectField>
        <div className="cluster">
          <Button type="submit">{messages.apply}</Button>
          <Button
            variant="secondary"
            onClick={() => onApply({ ...filters, priceMax: null, ratingMin: null, service: "", radiusKm: DEFAULT_RADIUS_KM })}
          >
            {messages.clear}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
