import { useCallback, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "react-router-dom";

import { useTopMessage } from "../../app/contexts";
import { useIdempotentAction } from "../../hooks/useIdempotentAction";
import { fillMessage, messages } from "../../lib/messages";
import { providerApi, type Staff } from "../../lib/providerApi";
import { scheduleApi, type ScheduleChange } from "../../lib/scheduleApi";
import { providerKeys } from "../provider/business";
import { newDraft, REVIEW_PATH } from "./draft";

/**
 * Gives or takes one service, for one or more staff members. It applies at
 * once when no booking is affected, and opens its review otherwise (PRV-23 and
 * PRV-27).
 */
export function useEligibilityChange(providerId: string) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const { showMessage } = useTopMessage();
  const send = useCallback(
    async (key: string, serviceId: string, staffIds: string[], performs: boolean[]) => {
      // The API replaces a person's whole list, so it starts from the latest one.
      const services = await queryClient.fetchQuery({
        queryKey: providerKeys.services(providerId, false),
        queryFn: async () => (await providerApi.listServices(providerId, false)).items,
        staleTime: 0,
      });
      const changes: ScheduleChange[] = staffIds.map((staffId, i) => {
        const others = services.filter((s) => s.id !== serviceId && s.eligible_staff_ids.includes(staffId)).map((s) => s.id);
        return { type: "set_service_eligibility", staff_id: staffId, service_ids: performs[i] ? [...others, serviceId] : others };
      });
      const preview = await scheduleApi.preview(providerId, changes);
      if (preview.affected.length === 0) {
        await scheduleApi.apply(providerId, { changes, preview_hash: preview.preview_hash, resolutions: [] }, key);
      }
      return { changes, review: preview.affected.length > 0 };
    },
    [providerId, queryClient],
  );
  const { run, ...action } = useIdempotentAction(send);
  const [busy, setBusy] = useState(false);

  const start = useCallback(
    async (serviceId: string, who: Array<{ staff: Staff; performs: boolean }>, back: string) => {
      setBusy(true);
      try {
        const done = await run(
          serviceId,
          who.map((w) => w.staff.id),
          who.map((w) => w.performs),
        );
        if (done?.review) {
          const summary = who.map((w) => fillMessage(messages.servicesChange, { name: w.staff.display_name }));
          navigate(REVIEW_PATH, { state: newDraft({ providerId, summary, changes: done.changes, back }) });
        } else if (done) {
          await queryClient.invalidateQueries({ queryKey: providerKeys.all(providerId) });
          showMessage(messages.saved);
        }
      } finally {
        setBusy(false);
      }
    },
    [run, navigate, providerId, queryClient, showMessage],
  );
  return { ...action, start, pending: action.pending || busy, canRun: action.canRun && !busy };
}
