import { lazy, type ComponentType } from "react";

import { PageFailed } from "../components/PageFailed";

/** A page in a bundle of its own, loaded when it is first opened (NFR-004). */
export function lazyPage(load: () => Promise<{ default: ComponentType }>) {
  return lazy(() => load().catch(() => ({ default: PageFailed })));
}
