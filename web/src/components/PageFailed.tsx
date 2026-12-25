import { ServerErrorPage } from "./StatusPages";

/** Shown when a page's code cannot be loaded, mostly because a new version replaced it. */
export function PageFailed() {
  return <ServerErrorPage retrying={false} onRetry={() => window.location.reload()} />;
}
