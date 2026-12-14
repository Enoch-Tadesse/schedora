import { useEffect, useRef } from "react";

import { useUpdate } from "../app/contexts";
import { messages } from "../lib/messages";
import { Button, ButtonLink } from "./Button";

function useFocusHeading() {
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    heading.current?.focus();
  }, []);
  return heading;
}

export interface NotFoundPageProps {
  /** Where "Go home" leads: PUB-01, PRV-04 or ADM-01 depending on the area. */
  home?: string;
}

/** GLB-06: the same answer for missing and hidden resources; never says whether something exists. */
export function NotFoundPage({ home = "/" }: NotFoundPageProps) {
  const heading = useFocusHeading();
  return (
    <section className="status-page" aria-labelledby="status-title">
      <div className="status-page__mark" data-tone="calm" aria-hidden="true" />
      <h1 id="status-title" ref={heading} tabIndex={-1}>
        {messages.notFound}
      </h1>
      <p className="muted">{messages.notFoundHint}</p>
      <ButtonLink to={home}>{messages.goHome}</ButtonLink>
    </section>
  );
}

export interface ServerErrorPageProps {
  requestId?: string;
  onRetry: () => void;
  retrying?: boolean;
}

/** GLB-07: a failed read (5xx) with Retry and the request ID for support. */
export function ServerErrorPage({ requestId, onRetry, retrying = false }: ServerErrorPageProps) {
  const heading = useFocusHeading();
  return (
    <section className="status-page" aria-labelledby="status-title">
      <div className="status-page__mark" aria-hidden="true" />
      <h1 id="status-title" ref={heading} tabIndex={-1}>
        {messages.serverError}
      </h1>
      <p className="muted">{messages.serverErrorHint}</p>
      <Button onClick={onRetry} loading={retrying}>
        {messages.retry}
      </Button>
      {requestId ? (
        <p className="status-page__meta">
          {messages.requestId}: <code>{requestId}</code>
        </p>
      ) : null}
    </section>
  );
}

/** GLB-05: replaces all content after a 426 until the app updates. */
export function UpdateRequiredPage() {
  const { updating, applyUpdate } = useUpdate();
  const heading = useFocusHeading();
  return (
    <section className="status-page" aria-labelledby="status-title">
      <div className="status-page__mark" aria-hidden="true" />
      <h1 id="status-title" ref={heading} tabIndex={-1}>
        {messages.updateRequired}
      </h1>
      <p className="muted">{messages.updateRequiredHint}</p>
      <Button onClick={applyUpdate} loading={updating}>
        {updating ? messages.updating : messages.update}
      </Button>
    </section>
  );
}

export interface PlannedScreenProps {
  name: string;
}

/** Holds a UFS address that a later stage fills in, so navigation never dead-ends. */
export function PlannedScreen({ name }: PlannedScreenProps) {
  return (
    <section className="page">
      <header className="page__header">
        <h1>{name}</h1>
      </header>
      <div className="empty-state">
        <h2>{messages.plannedScreen.replace("{name}", name)}</h2>
        <p className="muted">{messages.plannedScreenHint}</p>
      </div>
    </section>
  );
}
