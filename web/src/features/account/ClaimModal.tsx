import { useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";

import { useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button } from "../../components/Button";
import { Field } from "../../components/Field";
import { Modal } from "../../components/Modal";
import { ApiError } from "../../lib/api";
import { bookingApi } from "../../lib/bookingApi";
import { messages } from "../../lib/messages";
import { rewordError } from "../../lib/outcomes";
import { useWrite } from "../provider/useWrite";

/** CUS-18 Claim a walk-in profile. */
export function ClaimModal({ onClose }: { onClose: () => void }) {
  const [code, setCode] = useState("");
  const [conflict, setConflict] = useState<string | null>(null);
  const write = useWrite();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setConflict(null);
    if (!/^\d{6}$/.test(code)) {
      write.setFieldErrors({ code: "Enter the 6 digits" });
      return;
    }
    const claimed = await write.run(async () => {
      try {
        return await bookingApi.claimAttendee(code);
      } catch (error) {
        if (error instanceof ApiError && error.status === 404) {
          throw new ApiError(400, "VALIDATION_FAILED", messages.fixErrors, { fields: { code: messages.codeInvalid } });
        }
        const other = error instanceof ApiError ? error.details?.["booking_id"] : undefined;
        setConflict(typeof other === "string" ? other : null);
        throw rewordError(error, { ATTENDEE_OVERLAP: messages.claimOverlap });
      }
    });
    if (claimed) {
      void queryClient.invalidateQueries({ queryKey: ["attendees"] });
      void queryClient.invalidateQueries({ queryKey: ["bookings"] });
      showMessage(messages.claimed, { label: messages.myBookings, to: "/bookings" });
      onClose();
    }
  };
  return (
    <Modal title={messages.claimProfile} onClose={onClose}>
      <form className="stack" noValidate onSubmit={(e) => void submit(e)}>
        <Field
          label="Code"
          hint={messages.claimProfileHint}
          inputMode="numeric"
          autoComplete="one-time-code"
          maxLength={6}
          value={code}
          error={write.fieldError("code")}
          onChange={(e) => setCode(e.target.value.replace(/\D/g, ""))}
        />
        <ActionError failure={write.failure} />
        {conflict ? <Link to={`/bookings/${encodeURIComponent(conflict)}`}>{messages.viewThatBooking}</Link> : null}
        <div className="cluster">
          <Button type="submit" loading={write.pending} disabled={!write.canRun}>
            {messages.claim}
          </Button>
          <Button variant="secondary" onClick={onClose}>
            {messages.close}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
