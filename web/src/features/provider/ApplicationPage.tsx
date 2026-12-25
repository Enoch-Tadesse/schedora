import { useState, type FormEvent } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";

import { useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button, ButtonLink } from "../../components/Button";
import { Field } from "../../components/Field";
import { Notice } from "../../components/Notice";
import { QueryView } from "../../components/QueryView";
import { useLeaveConfirmation } from "../../hooks/useLeaveConfirmation";
import { formatDateTime } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import { rewordError } from "../../lib/outcomes";
import { providerApi, type Application } from "../../lib/providerApi";
import { MEMBERSHIPS_QUERY_KEY } from "../auth/useAuth";
import { FilesField } from "../booking/FilesField";
import { useEvidence } from "../booking/useEvidence";
import { applicationChip, applicationStatus } from "./applicationText";
import { BusinessGate } from "./BusinessGate";
import { providerKeys, toInt } from "./business";
import { useWrite } from "./useWrite";

function ApplicationForm({ providerId, again }: { providerId: string; again: boolean }) {
  const [rate, setRate] = useState("");
  const [sent, setSent] = useState(false);
  const files = useEvidence("verification_document");
  const write = useWrite();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  useLeaveConfirmation(!sent && (files.files.length > 0 || rate !== ""));

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    const percent = toInt(rate);
    const problems: Record<string, string> = {};
    if (files.files.length === 0) {
      problems.document_attachment_ids = messages.documentNeeded;
    }
    if (rate.trim() !== "" && (percent === null || percent < 0 || percent > 100)) {
      problems.baseline_no_show_rate = messages.noShowRateRange;
    }
    if (Object.keys(problems).length > 0) {
      write.setFieldErrors(problems);
      return;
    }
    const done = await write.run(async () => {
      try {
        return await providerApi.apply(providerId, { document_attachment_ids: files.ids, baseline_no_show_rate: percent });
      } catch (error) {
        throw rewordError(error, { APPLICATION_PENDING: messages.applicationPending });
      }
    });
    if (done) {
      setSent(true);
      showMessage(messages.applicationSent);
      queryClient.setQueryData(providerKeys.application(providerId), done);
      // A rejected business is waiting again.
      void queryClient.invalidateQueries({ queryKey: MEMBERSHIPS_QUERY_KEY });
    }
  };

  return (
    <form className="card stack" noValidate onSubmit={(e) => void submit(e)}>
      <FilesField label={messages.documents} evidence={files} error={files.files.length === 0 ? write.fieldError("document_attachment_ids") : null} />
      <Field
        label={messages.noShowRate}
        hint={messages.noShowRateHint}
        inputMode="numeric"
        value={rate}
        error={write.fieldError("baseline_no_show_rate")}
        onChange={(e) => setRate(e.target.value)}
      />
      <ActionError failure={write.failure} />
      {files.uploading ? <p className="small muted">{messages.uploadWait}</p> : null}
      <div>
        <Button type="submit" loading={write.pending} disabled={!write.canRun || files.uploading}>
          {again ? messages.sendAgain : messages.sendApplication}
        </Button>
      </div>
    </form>
  );
}

function Decision({ application: a }: { application: Application }) {
  switch (a.status) {
    case "submitted":
      return (
        <Notice tone="info">
          <p>{messages.applicationWait}</p>
          <p className="small">{fillMessage(messages.applicationSentOn, { time: formatDateTime(a.submitted_at) })}</p>
        </Notice>
      );
    case "approved":
      return (
        <Notice tone="success">
          {fillMessage(messages.applicationApprovedOn, { time: formatDateTime(a.decided_at ?? a.submitted_at) })}
        </Notice>
      );
    case "rejected":
      return (
        <Notice tone="warning">
          <div className="stack stack--tight">
            <strong>{messages.applicationRejectedHint}</strong>
            {a.reason ? <p className="prewrap">{a.reason}</p> : null}
            {a.missing_items.length > 0 ? (
              <>
                <p>{messages.missingItems}:</p>
                <ul>
                  {a.missing_items.map((item) => (
                    <li key={item}>{item}</li>
                  ))}
                </ul>
              </>
            ) : null}
          </div>
        </Notice>
      );
  }
}

function Application({ providerId }: { providerId: string }) {
  const query = useQuery({
    queryKey: providerKeys.application(providerId),
    queryFn: () => providerApi.application(providerId),
    // The decision arrives while the page is open.
    staleTime: 0,
    refetchOnWindowFocus: "always",
  });
  return (
    <section className="page page--narrow">
      <QueryView query={query} home="/business/calendar">
        {(a) => (
          <>
            <header className="page__header">
              <h1>{messages.application}</h1>
              <div>
                <span className={applicationChip(a)}>{applicationStatus(a)}</span>
              </div>
              {a ? null : <p className="page__lede">{messages.applicationIntro}</p>}
            </header>
            {a ? <Decision application={a} /> : null}
            {a === null || a.status === "rejected" ? <ApplicationForm providerId={providerId} again={a !== null} /> : null}
          </>
        )}
      </QueryView>
      <div>
        <ButtonLink variant="secondary" to="/business/setup">
          {messages.toChecklist}
        </ButtonLink>
      </div>
    </section>
  );
}

/** PRV-02 Application. */
export default function ApplicationPage() {
  return <BusinessGate ownerOnly>{(b) => <Application key={b.provider.id} providerId={b.provider.id} />}</BusinessGate>;
}
