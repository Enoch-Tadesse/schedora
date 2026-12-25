import { useRef, useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Navigate, useLocation, useNavigate, useSearchParams } from "react-router-dom";

import { useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button } from "../../components/Button";
import { Field, SelectField } from "../../components/Field";
import { Skeleton } from "../../components/Skeleton";
import { useFocusFirstError } from "../../hooks/useFocusFirstError";
import { useLeaveConfirmation } from "../../hooks/useLeaveConfirmation";
import { ApiError } from "../../lib/api";
import { deviceKeys, writeDevice } from "../../lib/device";
import { categoryLabels } from "../../lib/categories";
import { messages } from "../../lib/messages";
import { providerApi, type LatLng } from "../../lib/providerApi";
import { MEMBERSHIPS_QUERY_KEY, useMe } from "../auth/useAuth";
import { suggestSlug } from "./business";
import { useWrite } from "./useWrite";

const SLUG = /^[a-z0-9-]{3,40}$/;
const PHONE = /^\+[1-9]\d{6,14}$/;

interface Details {
  name: string;
  slug: string;
  category: string;
  phone: string;
  region: string;
}

interface Place {
  landmark: string;
  subCity: string;
  woreda: string;
  lat: string;
  lng: string;
}

const emptyDetails: Details = { name: "", slug: "", category: "salon", phone: "+251", region: "Addis Ababa" };
const emptyPlace: Place = { landmark: "", subCity: "", woreda: "", lat: "", lng: "" };

function detailsProblems(d: Details): Record<string, string> {
  const p: Record<string, string> = {};
  if (!d.name.trim()) p.name = "Enter the business name";
  if (!SLUG.test(d.slug)) p.slug = "Use 3 to 40 lowercase letters, digits or hyphens";
  if (!PHONE.test(d.phone.trim())) p.business_phone_e164 = "Use the international format, for example +251911234567";
  if (!d.region.trim()) p.region = "Enter the region";
  return p;
}

function parseLocation(place: Place): LatLng | null {
  const lat = Number(place.lat);
  const lng = Number(place.lng);
  if (place.lat.trim() === "" || place.lng.trim() === "" || !Number.isFinite(lat) || !Number.isFinite(lng)) {
    return null;
  }
  if (lat < -90 || lat > 90 || lng < -180 || lng > 180 || (lat === 0 && lng === 0)) {
    return null;
  }
  return { lat, lng };
}

const step1Fields = new Set(["name", "slug", "category", "business_phone_e164", "region"]);

/** PRV-01 Register your business: two steps, values in memory only. */
export default function RegisterBusinessPage() {
  const me = useMe();
  const location = useLocation();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  const [params, setParams] = useSearchParams();
  const [details, setDetails] = useState<Details>(emptyDetails);
  const [slugEdited, setSlugEdited] = useState(false);
  const [place, setPlace] = useState<Place>(emptyPlace);
  const [locating, setLocating] = useState(false);
  const [locationNote, setLocationNote] = useState<string | null>(null);
  const write = useWrite();
  const form = useRef<HTMLFormElement>(null);
  useFocusFirstError(form, write.attempt);

  const dirty = details.name !== "" || place.landmark !== "" || place.lat !== "";
  useLeaveConfirmation(dirty && !write.pending);

  if (me.isPending) {
    return <Skeleton />;
  }
  if (!me.data) {
    return <Navigate to={`/sign-in?return_to=${encodeURIComponent(location.pathname)}`} replace />;
  }

  // Refresh returns to Step 1 empty: the location step needs Step 1 values.
  const step = params.get("step") === "location" && details.name !== "" ? "location" : "details";

  const setD = (patch: Partial<Details>) => setDetails((d) => ({ ...d, ...patch }));
  const setP = (patch: Partial<Place>) => setPlace((p) => ({ ...p, ...patch }));

  const onContinue = (e: FormEvent) => {
    e.preventDefault();
    const problems = detailsProblems(details);
    if (Object.keys(problems).length > 0) {
      write.setFieldErrors(problems);
      return;
    }
    write.clear();
    setParams({ step: "location" });
  };

  const useMyLocation = () => {
    if (!("geolocation" in navigator)) {
      setLocationNote(messages.locationUnavailable);
      return;
    }
    setLocating(true);
    setLocationNote(null);
    navigator.geolocation.getCurrentPosition(
      (pos) => {
        setLocating(false);
        setP({ lat: pos.coords.latitude.toFixed(6), lng: pos.coords.longitude.toFixed(6) });
      },
      (err) => {
        setLocating(false);
        setLocationNote(err.code === err.PERMISSION_DENIED ? messages.locationDenied : messages.locationUnavailable);
      },
      { enableHighAccuracy: true, timeout: 15_000 },
    );
  };

  const onCreate = async (e: FormEvent) => {
    e.preventDefault();
    const problems: Record<string, string> = {};
    const loc = parseLocation(place);
    if (!loc) problems.location = messages.locationNeeded;
    if (!place.landmark.trim()) problems.landmark = "Describe how to find the business";
    if (!place.subCity.trim()) problems.sub_city = "Enter the sub-city";
    if (!loc || Object.keys(problems).length > 0) {
      write.setFieldErrors(problems);
      return;
    }
    let backTo: "slug" | "details" | null = null;
    const created = await write.run(async () => {
      try {
        return await providerApi.create({
          name: details.name.trim(),
          slug: details.slug,
          category: details.category as CreateCategory,
          business_phone_e164: details.phone.trim(),
          region: details.region.trim(),
          location: loc,
          landmark: place.landmark.trim(),
          sub_city: place.subCity.trim(),
          woreda: place.woreda.trim() === "" ? null : place.woreda.trim(),
        });
      } catch (error) {
        if (error instanceof ApiError && error.code === "SLUG_TAKEN") {
          backTo = "slug";
        } else if (error instanceof ApiError && error.code === "VALIDATION_FAILED") {
          const fields = Object.keys((error.details?.["fields"] as Record<string, unknown> | undefined) ?? {});
          backTo = fields.some((f) => step1Fields.has(f)) ? "details" : null;
        }
        throw error;
      }
    });
    if (!created) {
      // 409 SLUG_TAKEN and Step 1 field errors go back to Step 1 (UFS PRV-01).
      if (backTo === "slug") {
        write.setFieldErrors({ slug: messages.slugTaken });
      }
      if (backTo) {
        setParams({});
      }
      return;
    }
    writeDevice(deviceKeys.selectedProvider, created.id);
    await queryClient.invalidateQueries({ queryKey: MEMBERSHIPS_QUERY_KEY });
    const next = encodeURIComponent("/business/setup");
    navigate(me.data?.totp_enrolled ? `/verify?return_to=${next}` : `/verify/setup?return_to=${next}`, {
      replace: true,
    });
    showMessage(messages.businessCreated);
  };

  const err = (name: string) => write.fieldError(name);

  return (
    <section className="page page--narrow">
      <header className="page__header">
        <h1>Register your business</h1>
        <p className="page__lede">Step {step === "details" ? 1 : 2} of 2</p>
      </header>

      {step === "details" ? (
        <form ref={form} className="stack" noValidate onSubmit={onContinue}>
          <Field
            label="Business name"
            value={details.name}
            maxLength={100}
            autoComplete="organization"
            error={err("name")}
            onChange={(e) => {
              const name = e.target.value;
              setD(slugEdited ? { name } : { name, slug: suggestSlug(name) });
            }}
          />
          <Field
            label="Booking link name"
            value={details.slug}
            maxLength={40}
            autoCapitalize="none"
            spellCheck={false}
            hint={`schedora.et/p/${details.slug || "your-business"}`}
            error={err("slug")}
            onChange={(e) => {
              setSlugEdited(true);
              setD({ slug: e.target.value.toLowerCase() });
            }}
          />
          <SelectField
            label="Category"
            value={details.category}
            error={err("category")}
            onChange={(e) => setD({ category: e.target.value })}
          >
            {Object.entries(categoryLabels).map(([value, label]) => (
              <option key={value} value={value}>
                {label}
              </option>
            ))}
          </SelectField>
          <Field
            label="Business phone"
            className="tabular"
            inputMode="tel"
            autoComplete="tel"
            value={details.phone}
            error={err("business_phone_e164")}
            onChange={(e) => setD({ phone: e.target.value })}
          />
          <Field
            label="Region"
            value={details.region}
            maxLength={80}
            error={err("region")}
            onChange={(e) => setD({ region: e.target.value })}
          />
          <ActionError failure={write.failure?.fields ? null : write.failure} />
          <div className="cluster">
            <Button type="submit">Continue</Button>
          </div>
        </form>
      ) : (
        <form ref={form} className="stack" noValidate onSubmit={(e) => void onCreate(e)}>
          <fieldset className="stack">
            <legend className="field__label">Location</legend>
            <div className="cluster">
              <Button variant="secondary" loading={locating} onClick={useMyLocation}>
                Use my current location
              </Button>
            </div>
            {locationNote ? <p className="small muted">{locationNote}</p> : null}
            <div className="cluster">
              <Field
                label="Latitude"
                inputMode="decimal"
                className="tabular"
                value={place.lat}
                aria-invalid={write.fieldError("location") ? true : undefined}
                onChange={(e) => setP({ lat: e.target.value })}
              />
              <Field
                label="Longitude"
                inputMode="decimal"
                className="tabular"
                value={place.lng}
                aria-invalid={write.fieldError("location") ? true : undefined}
                onChange={(e) => setP({ lng: e.target.value })}
              />
            </div>
            {write.fieldError("location") ? (
              <p className="field__error" role="alert">
                {write.fieldError("location")}
              </p>
            ) : null}
          </fieldset>
          <Field
            label="Landmark directions"
            hint="For example: second floor above the Edna Mall pharmacy"
            value={place.landmark}
            maxLength={200}
            error={err("landmark")}
            onChange={(e) => setP({ landmark: e.target.value })}
          />
          <Field
            label="Sub-city"
            value={place.subCity}
            maxLength={80}
            error={err("sub_city")}
            onChange={(e) => setP({ subCity: e.target.value })}
          />
          <Field
            label="Woreda (optional)"
            value={place.woreda}
            maxLength={40}
            error={err("woreda")}
            onChange={(e) => setP({ woreda: e.target.value })}
          />
          <ActionError failure={write.failure?.fields ? null : write.failure} />
          <div className="cluster">
            <Button type="submit" loading={write.pending} disabled={!write.canRun}>
              Create business
            </Button>
            <Button variant="quiet" onClick={() => setParams({})}>
              Back
            </Button>
          </div>
        </form>
      )}
    </section>
  );
}

type CreateCategory = Parameters<typeof providerApi.create>[0]["category"];
