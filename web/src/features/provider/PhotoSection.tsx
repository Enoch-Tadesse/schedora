import { useId, useRef } from "react";
import { useQueryClient } from "@tanstack/react-query";

import { useLowBandwidth, useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button } from "../../components/Button";
import { SmartImage } from "../../components/SmartImage";
import { ApiError } from "../../lib/api";
import { caseApi } from "../../lib/bookingApi";
import { fillMessage, messages } from "../../lib/messages";
import { rewordError } from "../../lib/outcomes";
import { shrinkPhoto } from "../../lib/photo";
import { providerApi, type Provider } from "../../lib/providerApi";
import { providerKeys } from "./business";
import { useWrite } from "./useWrite";

/** The photo on the provider page and in search results (PRV-38). */
export function PhotoSection({ provider }: { provider: Provider }) {
  const write = useWrite();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  const { enabled: lowBandwidth } = useLowBandwidth();
  const input = useRef<HTMLInputElement>(null);
  const hintId = useId();

  const save = async (attachment: () => Promise<string | null>) => {
    const saved = await write.run(async () => providerApi.setPhoto(provider.id, await attachment()));
    if (saved) {
      queryClient.setQueryData(providerKeys.provider(provider.id), saved);
      showMessage(messages.saved);
    }
  };
  const upload = (file: File) =>
    save(async () => {
      try {
        return (await caseApi.upload(await shrinkPhoto(file), "provider_photo")).id;
      } catch (error) {
        const code = error instanceof ApiError ? error.code : "";
        throw rewordError(error, {
          [code]:
            error instanceof ApiError && error.status === 413
              ? fillMessage(messages.fileTooLarge, { name: file.name })
              : error instanceof ApiError && error.status === 415
                ? messages.photoType
                : undefined,
        });
      }
    });

  return (
    <section className="card stack" aria-labelledby="photo-heading">
      <h2 id="photo-heading">{messages.photo}</h2>
      <p id={hintId} className="muted">
        {messages.photoHint}
      </p>
      {provider.photo_url ? <SmartImage className="photo-preview" src={provider.photo_url} alt={messages.photo} placeholder={lowBandwidth} /> : null}
      <ActionError failure={write.failure} />
      <div className="cluster">
        <input
          ref={input}
          type="file"
          className="visually-hidden"
          accept="image/jpeg,image/png"
          tabIndex={-1}
          aria-label={messages.choosePhoto}
          onChange={(e) => {
            const file = e.target.files?.[0];
            e.target.value = "";
            if (file) {
              void upload(file);
            }
          }}
        />
        <Button variant="secondary" aria-describedby={hintId} loading={write.pending} disabled={!write.canRun} onClick={() => input.current?.click()}>
          {provider.photo_url ? messages.changePhoto : messages.choosePhoto}
        </Button>
        {provider.photo_url ? (
          <Button variant="quiet" disabled={!write.canRun} onClick={() => void save(() => Promise.resolve(null))}>
            {messages.removePhoto}
          </Button>
        ) : null}
      </div>
    </section>
  );
}
