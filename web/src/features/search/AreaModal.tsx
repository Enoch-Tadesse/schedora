import { useState } from "react";

import { Button } from "../../components/Button";
import { Field } from "../../components/Field";
import { Modal } from "../../components/Modal";
import { Notice } from "../../components/Notice";
import type { LocationProblem, Position } from "../../lib/geolocation";
import { messages } from "../../lib/messages";
import { areas } from "./areas";
import { useLocate } from "./useLocate";

/** PUB-04 Choose area: a neighborhood, or the device's position. */
export function AreaModal({ problem, onChoose, onClose }: { problem?: LocationProblem | null; onChoose: (place: Position) => void; onClose: () => void }) {
  const [text, setText] = useState("");
  const [failed, setFailed] = useState<LocationProblem | null>(problem ?? null);
  const shown = areas.filter((a) => a.name.toLowerCase().includes(text.trim().toLowerCase()));

  const { locating, start, cancel } = useLocate((answer) => (typeof answer === "string" ? setFailed(answer) : onChoose(answer)));
  const findMe = () => {
    setFailed(null);
    void start();
  };
  const choose = (area: Position) => {
    cancel();
    onChoose(area);
  };

  return (
    <Modal title={messages.chooseArea} onClose={onClose}>
      {failed ? (
        <Notice tone="info" role="status">
          {failed === "denied" ? messages.searchLocationDenied : messages.searchLocationUnavailable}
        </Notice>
      ) : null}
      <Button variant="secondary" loading={locating} onClick={() => findMe()}>
        {messages.useMyLocation}
      </Button>
      <Field label={messages.neighborhoodInCity} type="search" value={text} onChange={(e) => setText(e.target.value)} />
      <ul className="list area-list" aria-label={messages.chooseArea}>
        {shown.map((a) => (
          <li key={a.name}>
            <button type="button" className="area-list__item" onClick={() => choose(a)}>
              {a.name}
            </button>
          </li>
        ))}
      </ul>
      {shown.length === 0 ? <p className="muted">{messages.noSuchArea}</p> : null}
      <Button variant="quiet" onClick={onClose}>
        {messages.close}
      </Button>
    </Modal>
  );
}
