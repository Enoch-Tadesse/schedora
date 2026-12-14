import { useState } from "react";

import { deviceKeys, readDevice, writeDevice } from "../lib/device";
import { formatDateTime } from "../lib/format";
import { fillMessage, messages } from "../lib/messages";
import { Icon } from "./Icon";

/** The incident fields GLB-04 shows. The data arrives with S19; until then the list is empty. */
export interface Incident {
  id: string;
  reason: string;
  region: string;
  starts_at: string;
  ends_at: string;
  /** Changes when the incident is extended, so a dismissal no longer applies. */
  updated_at: string;
  zone?: string;
}

function dismissalKey(incident: Incident): string {
  return `${incident.id}@${incident.updated_at}`;
}

function readDismissed(): string[] {
  try {
    const parsed: unknown = JSON.parse(readDevice(deviceKeys.dismissedIncidents) ?? "[]");
    return Array.isArray(parsed) ? parsed.filter((v): v is string => typeof v === "string") : [];
  } catch {
    return [];
  }
}

export interface IncidentBannerProps {
  incidents: Incident[];
}

/** GLB-04: the most recent active incident, with "and N more"; dismissible per device until it changes. */
export function IncidentBanner({ incidents }: IncidentBannerProps) {
  const [dismissed, setDismissed] = useState<string[]>(readDismissed);
  const visible = incidents
    .filter((incident) => !dismissed.includes(dismissalKey(incident)))
    .sort((a, b) => b.starts_at.localeCompare(a.starts_at));
  const latest = visible[0];
  if (!latest) {
    return null;
  }

  const dismiss = () => {
    const next = [...dismissed, ...visible.map(dismissalKey)].slice(-50);
    setDismissed(next);
    writeDevice(deviceKeys.dismissedIncidents, JSON.stringify(next));
  };

  return (
    <div className="banner banner--incident" role="region" aria-label={latest.reason}>
      <div className="banner__inner">
        <Icon name="info" />
        <div className="banner__body">
          <p>
            <strong>{latest.reason}</strong> in {latest.region},{" "}
            <span className="tabular">
              {formatDateTime(latest.starts_at, latest.zone)} to {formatDateTime(latest.ends_at, latest.zone)}
            </span>
            {visible.length > 1 ? ` ${fillMessage(messages.incidentMore, { count: visible.length - 1 })}` : null}.
          </p>
          <p className="banner__meta">{messages.incidentPenalty}</p>
        </div>
        <button type="button" className="icon-button" onClick={dismiss}>
          <Icon name="close" label={messages.dismiss} />
        </button>
      </div>
    </div>
  );
}
