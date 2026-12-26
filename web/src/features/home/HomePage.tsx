import { useState, type FormEvent } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useNavigate } from "react-router-dom";

import { useLowBandwidth } from "../../app/contexts";
import { Button, ButtonLink } from "../../components/Button";
import { DateTile } from "../../components/DateTile";
import { Field } from "../../components/Field";
import { Icon } from "../../components/Icon";
import { Mark } from "../../components/Mark";
import { Skeleton } from "../../components/Skeleton";
import { SmartImage } from "../../components/SmartImage";
import { DESKTOP, useMediaQuery } from "../../hooks/useMediaQuery";
import { bookingApi } from "../../lib/bookingApi";
import { categoryIcon, categoryLabels } from "../../lib/categories";
import { deviceKeys, readDevice, writeDevice } from "../../lib/device";
import { formatDateTime } from "../../lib/format";
import type { LocationProblem } from "../../lib/geolocation";
import { fillMessage, messages } from "../../lib/messages";
import { searchApi, type Category } from "../../lib/searchApi";
import { useMe, useMemberships } from "../auth/useAuth";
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
    <section className="stack" aria-labelledby="next-title">
      <h2 id="next-title">{messages.nextBooking}</h2>
      <div className="flex items-center gap-4 rounded-xl border bg-card p-4 lg:p-5">
        <DateTile at={next.appointment.start} zone={next.time_zone} />
        <div className="min-w-0 flex-1">
          <p>
            <Link to={`/bookings/${encodeURIComponent(next.id)}`}>
              <strong>{next.service.name}</strong>
            </Link>
            , {next.provider.name}
          </p>
          <p className="small muted">{formatDateTime(next.appointment.start, next.time_zone)}</p>
        </div>
      </div>
    </section>
  );
}

const cityCentre = { lat: 40.735, lng: -73.985 };
const SHOWN = 4;

/** Real businesses with a free time, for the wide layout. It stays away when nothing can be shown. */
function Nearby({ area }: { area: Area | null }) {
  const { lat, lng } = area ?? cityCentre;
  const query = { lat, lng, radiusKm: 20, category: "", name: "", service: "", priceMax: null, ratingMin: null };
  const found = useQuery({ queryKey: ["search", "home", lat, lng], queryFn: () => searchApi.providers(query, false), retry: false });
  const cards = (found.data?.items ?? []).filter((c) => c.photo_url && c.earliest_slot).slice(0, SHOWN);
  if (cards.length < SHOWN) {
    return null;
  }
  return (
    <section className="grid gap-6" aria-labelledby="nearby-title">
      <div className="flex items-baseline justify-between gap-4">
        <h2 id="nearby-title" className="text-3xl leading-10 font-bold tracking-tight">
          {area?.name ? fillMessage(messages.bookableNear, { area: area.name }) : messages.bookableInCity}
        </h2>
        <Link to={searchPath({ lat, lng }, { radiusKm: 20 })}>{messages.seeAll}</Link>
      </div>
      <ul className="grid grid-cols-4 gap-5">
        {cards.map((c) => (
          <li key={c.id} className="group relative grid content-start gap-3">
            <div className="overflow-hidden rounded-xl bg-muted">
              <SmartImage
                src={c.photo_url ?? ""}
                alt=""
                width={400}
                height={300}
                className="aspect-4/3 w-full object-cover transition-transform duration-300 ease-out group-hover:scale-[1.03]"
              />
            </div>
            <div className="grid gap-0.5">
              <h3 className="text-lg">
                <Link className="text-foreground no-underline after:absolute after:inset-0 group-hover:text-primary" to={`/p/${encodeURIComponent(c.slug)}`}>
                  {c.name}
                </Link>
              </h3>
              <p className="small muted">{categoryLabels[c.category] ?? c.category}</p>
              {c.earliest_slot ? (
                <p className="mt-1 text-sm font-semibold text-success">
                  {fillMessage(messages.nextTime, { time: formatDateTime(c.earliest_slot.start, c.time_zone) })}
                </p>
              ) : null}
            </div>
          </li>
        ))}
      </ul>
    </section>
  );
}

/** For the people on the other side of the booking. */
function OwnerBand({ photo }: { photo: boolean }) {
  return (
    <section className="grid overflow-hidden rounded-2xl bg-leaf text-white lg:grid-cols-[minmax(0,1fr)_40%]" aria-labelledby="owner-title">
      <div className="grid content-center justify-items-start gap-4 p-6 lg:gap-5 lg:p-14">
        <h2 id="owner-title" className="max-w-[18ch] text-2xl leading-8 font-bold tracking-tight lg:text-4xl lg:leading-11">
          {messages.ownerTitle}
        </h2>
        <p className="max-w-[46ch] text-[#e6ebcb]">{messages.ownerPitch}</p>
        <ButtonLink variant="inverse" to="/business/new">
          {messages.registerBusiness}
        </ButtonLink>
      </div>
      {photo ? (
        <img src="/photos/owner.webp" alt="" width={960} height={640} loading="lazy" className="h-full min-h-72 w-full object-cover" />
      ) : null}
    </section>
  );
}

/** PUB-01 Home: start a search. */
export function HomePage() {
  const navigate = useNavigate();
  const { data: user } = useMe();
  const memberships = useMemberships(Boolean(user));
  const ownsBusiness = memberships.data?.some((m) => m.role === "owner") ?? Boolean(user);
  const desktop = useMediaQuery(DESKTOP);
  const { enabled: lowBandwidth } = useLowBandwidth();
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
    <div className="bleed">
      <div className="relative overflow-hidden bg-pitaya text-white">
        {desktop && !lowBandwidth ? (
          <img
            src="/photos/hero.webp"
            alt=""
            width={960}
            height={640}
            fetchPriority="high"
            className="hero-photo absolute inset-y-0 right-0 h-full w-[56%] object-cover object-[15%_50%]"
          />
        ) : null}
        <div className="relative mx-auto grid max-w-[83rem] items-center gap-8 px-(--screen-padding) pt-6 pb-10 lg:min-h-[36rem] lg:grid-cols-[minmax(0,1fr)_27rem] lg:gap-16 lg:pt-8 lg:pb-16">
          <header className="grid gap-4 lg:gap-6">
            <h1 className="hero-title max-w-[11ch]">{user ? `Welcome back, ${user.display_name}` : "Book a time without calling"}</h1>
            <p className="max-w-[34ch] text-lg leading-7 text-[#ffe9f0] lg:max-w-[26ch] lg:text-xl lg:leading-8">
              Salons, barbers, clinics and tutors across New York, with real availability.
            </p>
          </header>

          <form
            className="grid gap-5 rounded-2xl bg-card p-5 text-foreground shadow-overlay lg:p-7"
            role="search"
            noValidate
            onSubmit={(e: FormEvent) => {
              e.preventDefault();
              search("");
            }}
          >
            <section className="grid gap-4" aria-labelledby="categories-title">
              <h2 id="categories-title">{messages.whatFor}</h2>
              {categories.isPending ? (
                <Skeleton rows={1} />
              ) : (
                <ul className="grid grid-cols-3 gap-x-2 gap-y-3">
                  {(categories.data?.items ?? fixedCategories).map((c) => (
                    <li key={c.key}>
                      <button
                        type="button"
                        className="group grid w-full justify-items-center gap-2 rounded-lg py-1 text-sm font-semibold"
                        onClick={() => search(c.key)}
                      >
                        <span className="grid size-14 place-items-center rounded-full bg-secondary transition-colors duration-150 group-hover:bg-pitaya group-hover:text-white">
                          <Icon name={categoryIcon(c.key)} className="size-6" />
                        </span>
                        <span className="grid gap-0.5">
                          {c.label}
                          {c.key === last ? <span className="text-xs font-normal text-muted-foreground">{messages.lastSearched}</span> : null}
                        </span>
                      </button>
                    </li>
                  ))}
                </ul>
              )}
            </section>
            <div className="grid gap-2 border-t pt-5">
              <div className="flex items-center gap-3">
                <Icon name="pin" className="text-primary" />
                <p className="min-w-0 flex-1">
                  <span className="block text-sm text-muted-foreground">{messages.searchNear}</span>
                  <strong>{area ? (area.name ?? messages.yourLocation) : messages.noAreaYet}</strong>
                </p>
                <Button variant="quiet" className="px-3" onClick={() => openAreas({})}>
                  {area ? messages.changeArea : messages.chooseArea}
                </Button>
              </div>
              <Button variant="secondary" loading={locating} onClick={() => void findMe()}>
                {locating ? null : <Icon name="locate" />}
                {messages.useMyLocation}
              </Button>
            </div>
            <Field
              label={messages.businessNameOptional}
              type="search"
              maxLength={80}
              value={name}
              hint={tooShort ? messages.typeTwoLetters : undefined}
              onChange={(e) => setName(e.target.value)}
            />
            <Button type="submit" className="min-h-13 text-lg">
              <Icon name="search" />
              {messages.search}
            </Button>
          </form>
        </div>
      </div>

      <div className="mx-auto grid max-w-[83rem] gap-12 px-(--screen-padding) py-8 lg:gap-20 lg:py-16">
        {user ? <NextBooking /> : null}
        {desktop && !lowBandwidth ? <Nearby area={area} /> : null}
        {user === undefined || ownsBusiness ? null : <OwnerBand photo={desktop && !lowBandwidth} />}
      </div>

      <footer className="border-t">
        <div className="mx-auto flex max-w-[83rem] flex-wrap items-center gap-x-4 gap-y-2 px-(--screen-padding) py-8">
          <Mark className="h-10" />
          <p className="muted">{messages.footerLine}</p>
        </div>
      </footer>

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
    </div>
  );
}
