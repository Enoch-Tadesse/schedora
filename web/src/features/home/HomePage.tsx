import { useState, type FormEvent } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useNavigate } from "react-router-dom";

import { Button } from "../../components/Button";
import { Field } from "../../components/Field";
import { Skeleton } from "../../components/Skeleton";
import { bookingApi } from "../../lib/bookingApi";
import { categoryLabels } from "../../lib/categories";
import { deviceKeys, readDevice, writeDevice } from "../../lib/device";
import { formatDateTime } from "../../lib/format";
import type { LocationProblem } from "../../lib/geolocation";
import { messages } from "../../lib/messages";
import { searchApi, type Category } from "../../lib/searchApi";
import { useMe } from "../auth/useAuth";
import { AreaModal } from "../search/AreaModal";
import type { Area } from "../search/areas";
import { MIN_TEXT, searchPath } from "../search/query";
import { useArea } from "../search/useArea";
import { useLocate } from "../search/useLocate";

const fixedCategories: Category[] = Object.entries(categoryLabels).map(([key, label]) => ({ key, label }));

/** The next appointment of a signed-in customer. */
function NextBooking() {
  const query = useQuery({ queryKey: ["bookings", "next"], queryFn: () => bookingApi.list("upcoming", 1), staleTime: 0 });
  const next = query.data?.items[0];
  if (!next) {
    return null;
  }
  return (
    <section className="card stack stack--tight" aria-labelledby="next-title">
      <h2 id="next-title">{messages.nextBooking}</h2>
      <p>
        <Link to={`/bookings/${encodeURIComponent(next.id)}`}>
          <strong>{next.service.name}</strong>
        </Link>
        , {next.provider.name}
      </p>
      <p className="small muted">{formatDateTime(next.appointment.start, next.time_zone)}</p>
    </section>
  );
}

/** PUB-01 Home: start a search. */
export function HomePage() {
  const navigate = useNavigate();
  const { data: user } = useMe();
  const { area, setArea } = useArea();
  const [name, setName] = useState("");
  // Open while an area is chosen; a search that waits for it goes on afterwards.
  const [asking, setAsking] = useState<{ waiting?: string; problem?: LocationProblem } | null>(null);
  const categories = useQuery({ queryKey: ["categories"], queryFn: searchApi.categories, staleTime: Infinity, retry: false });
  const last = readDevice(deviceKeys.searchCategory);
  const typed = name.trim();
  const tooShort = typed.length > 0 && typed.length < MIN_TEXT;

  const go = (place: Area, category: string) => navigate(searchPath(place, { category, name: tooShort ? "" : typed }));
  const search = (category: string) => {
    if (category) {
      writeDevice(deviceKeys.searchCategory, category);
    }
    if (area) {
      go(area, category);
    } else {
      openAreas({ waiting: category });
    }
  };
  // The dialog has its own lookup: the one of the page must not answer into it.
  const openAreas = (next: { waiting?: string }) => {
    cancel();
    setAsking(next);
  };
  const { locating, start: findMe, cancel } = useLocate((answer) => {
    if (typeof answer === "string") {
      setAsking({ problem: answer });
    } else {
      setArea(answer);
    }
  });

  return (
    <section className="page">
      <header className="page__header">
        <h1>{user ? `Welcome back, ${user.display_name}` : "Book a time without calling"}</h1>
        <p className="page__lede">Salons, barbers, clinics and tutors across Ethiopia, with real availability.</p>
      </header>

      {user ? <NextBooking /> : null}

      <form
        className="card stack"
        role="search"
        noValidate
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          search("");
        }}
      >
        <div className="stack stack--tight">
          <p>
            {messages.searchNear} <strong>{area ? (area.name ?? messages.yourLocation) : messages.noAreaYet}</strong>
          </p>
          <div className="cluster">
            <Button variant="secondary" loading={locating} onClick={() => void findMe()}>
              {messages.useMyLocation}
            </Button>
            <Button variant="quiet" onClick={() => openAreas({})}>
              {area ? messages.changeArea : messages.chooseArea}
            </Button>
          </div>
        </div>
        <Field
          label={messages.businessNameOptional}
          type="search"
          maxLength={80}
          value={name}
          hint={tooShort ? messages.typeTwoLetters : undefined}
          onChange={(e) => setName(e.target.value)}
        />
        <div>
          <Button type="submit">{messages.search}</Button>
        </div>
      </form>

      <section className="stack" aria-labelledby="categories-title">
        <h2 id="categories-title">{messages.whatFor}</h2>
        {categories.isPending ? (
          <Skeleton />
        ) : (
          <ul className="tiles">
            {(categories.data?.items ?? fixedCategories).map((c) => (
              <li key={c.key}>
                <button type="button" className="tile" data-last={c.key === last || undefined} onClick={() => search(c.key)}>
                  {c.label}
                  {c.key === last ? <span className="small muted">{messages.lastSearched}</span> : null}
                </button>
              </li>
            ))}
          </ul>
        )}
      </section>

      {asking ? (
        <AreaModal
          problem={asking.problem}
          onChoose={(place) => {
            const chosen = setArea(place);
            setAsking(null);
            if (asking.waiting !== undefined) {
              go(chosen, asking.waiting);
            }
          }}
          onClose={() => setAsking(null)}
        />
      ) : null}
    </section>
  );
}
