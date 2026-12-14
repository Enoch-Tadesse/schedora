import { useConnectivity } from "../app/contexts";
import { formatRelativeMinutes, formatTime } from "../lib/format";
import { fillMessage, messages } from "../lib/messages";
import { Icon } from "./Icon";

/** GLB-03: shown while the network is lost or the API answers 503; persists across pages. */
export function OfflineBanner() {
  const { online, lastLoadedAt } = useConnectivity();
  if (online) {
    return null;
  }
  return (
    <div className="banner banner--offline" role="status">
      <div className="banner__inner">
        <Icon name="offline" />
        <div className="banner__body">
          <p>{messages.offline}</p>
          <p className="banner__meta">
            {lastLoadedAt ? (
              <>
                {fillMessage(messages.offlineLastLoaded, { time: formatRelativeMinutes(lastLoadedAt) })}
                {" ("}
                <time className="tabular" dateTime={lastLoadedAt.toISOString()}>
                  {formatTime(lastLoadedAt)}
                </time>
                {")"}
              </>
            ) : (
              messages.offlineNeverLoaded
            )}
          </p>
        </div>
      </div>
    </div>
  );
}
