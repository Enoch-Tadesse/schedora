import { useQuery } from "@tanstack/react-query";

import { useTopMessage } from "../../app/contexts";
import { Button, ButtonLink } from "../../components/Button";
import { Field } from "../../components/Field";
import { Notice } from "../../components/Notice";
import { QueryView } from "../../components/QueryView";
import { NotFoundPage } from "../../components/StatusPages";
import type { Membership } from "../../lib/api";
import { fillMessage, messages } from "../../lib/messages";
import { providerApi } from "../../lib/providerApi";
import { BusinessGate } from "./BusinessGate";
import { providerKeys } from "./business";

/** Large enough to print on a door sign. */
const PRINT_SIZE = 1024;

function BookingLink({ provider: p }: { provider: Membership["provider"] }) {
  const { showMessage } = useTopMessage();
  const query = useQuery({ queryKey: providerKeys.link(p.id), queryFn: () => providerApi.bookingLink(p.id) });
  const copy = async (url: string) => {
    try {
      await navigator.clipboard.writeText(url);
      showMessage(messages.copied);
    } catch {
      showMessage(messages.copyFailed);
    }
  };
  const share = async (url: string) => {
    try {
      await navigator.share({ title: p.name, url });
    } catch {
      // Closing the share sheet is not a failure.
    }
  };
  const live = p.status === "verified";
  return (
    <section className="page page--narrow">
      <header className="page__header">
        <h1>{messages.bookingLink}</h1>
        <p className="page__lede">{messages.bookingLinkHint}</p>
      </header>
      {live ? null : <Notice tone="info">{messages.bookingLinkWaiting}</Notice>}
      <QueryView query={query} home="/business/calendar">
        {(link) => (
          <div className="card stack">
            {live ? (
              <img className="qr-code" src={link.qr_png_url} width={256} height={256} alt={fillMessage(messages.qrCode, { name: p.name })} />
            ) : null}
            <Field label={messages.link} readOnly value={link.url} onFocus={(e) => e.currentTarget.select()} />
            <div className="cluster">
              <Button onClick={() => void copy(link.url)}>{messages.copy}</Button>
              {typeof navigator.share === "function" ? (
                <Button variant="secondary" onClick={() => void share(link.url)}>
                  {messages.share}
                </Button>
              ) : null}
              {live ? (
                <>
                  <a className="button button--secondary" href={`${link.qr_png_url}?size=${PRINT_SIZE}`} download={`${p.slug}-qr.png`}>
                    {messages.downloadQr}
                  </a>
                  <ButtonLink variant="secondary" to={`/p/${encodeURIComponent(p.slug)}`}>
                    {messages.seePage}
                  </ButtonLink>
                </>
              ) : null}
            </div>
          </div>
        )}
      </QueryView>
    </section>
  );
}

/** PRV-39 Booking link and QR, for owners and receptionists. */
export default function BookingLinkPage() {
  return (
    <BusinessGate>
      {(b) => (b.role === "staff" ? <NotFoundPage home="/business/calendar" /> : <BookingLink key={b.provider.id} provider={b.provider} />)}
    </BusinessGate>
  );
}
