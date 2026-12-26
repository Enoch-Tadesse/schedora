import { useCallback } from "react";

import { useConnectivity, useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button } from "../../components/Button";
import { useIdempotentAction } from "../../hooks/useIdempotentAction";
import { useNow } from "../../hooks/useNow";
import { deskApi, type ProviderBooking } from "../../lib/bookingApi";
import { messages } from "../../lib/messages";
import { rewordError } from "../../lib/outcomes";
import { dayActions } from "./dayWindows";

/** The outcomes of the day in PRV-05: for the desk, and for staff on their own bookings. */
export function DayActions({
  data,
  open,
  reload,
}: {
  data: ProviderBooking;
  open: (dialog: "late" | "missed") => void;
  reload: () => void;
}) {
  const now = useNow();
  const { showMessage } = useTopMessage();
  const { writesDisabled } = useConnectivity();
  const b = data.booking;
  const record = useCallback(
    async (key: string, action: "arrival" | "complete") => {
      try {
        return await deskApi[action](b, key);
      } catch (error) {
        throw rewordError(error, {
          INVALID_TRANSITION: messages.alreadyChanged,
          WINDOW_CLOSED: action === "arrival" ? messages.windowArrival : messages.windowComplete,
        });
      }
    },
    [b],
  );
  const arrival = useIdempotentAction(record);
  const completion = useIdempotentAction(record);
  const actions = dayActions(data, now);
  if (writesDisabled || actions.length === 0) {
    return null;
  }
  const busy = arrival.pending || completion.pending;
  const failed = arrival.failure ? arrival : completion;
  const run = async (action: "arrival" | "complete") => {
    const [mine, other] = action === "arrival" ? [arrival, completion] : [completion, arrival];
    other.reset();
    if (await mine.run(action)) {
      showMessage(action === "arrival" ? messages.arrivalRecorded : messages.completed);
      reload();
    }
  };
  return (
    <>
      <ActionError failure={failed.failure} retryIn={failed.retryIn} onRefresh={reload} />
      <div className="cluster">
        {actions.includes("arrived") ? (
          <Button loading={arrival.pending} disabled={busy || !arrival.canRun} onClick={() => void run("arrival")}>
            {messages.arrived}
          </Button>
        ) : null}
        {actions.includes("complete") ? (
          <Button
            variant={actions.includes("arrived") ? "secondary" : "primary"}
            loading={completion.pending}
            disabled={busy || !completion.canRun}
            onClick={() => void run("complete")}
          >
            {messages.complete}
          </Button>
        ) : null}
        {actions.includes("late") ? (
          <Button variant="secondary" disabled={busy} onClick={() => open("late")}>
            {messages.lateOutcome}
          </Button>
        ) : null}
        {actions.includes("missed") ? (
          <Button variant="danger" disabled={busy} onClick={() => open("missed")}>
            {messages.noShow}
          </Button>
        ) : null}
      </div>
    </>
  );
}
