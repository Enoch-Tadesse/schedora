import { useCallback, useState } from "react";

import type { Membership } from "../lib/api";
import { deviceKeys, readDevice, writeDevice } from "../lib/device";

/**
 * The selected provider is remembered per device until the membership ends
 * (UFS §2.1). Returns the selected live membership, falling back to the first.
 */
export function useSelectedProvider(memberships: Membership[] | undefined) {
  const [storedId, setStoredId] = useState<string | null>(() => readDevice(deviceKeys.selectedProvider));

  const select = useCallback((providerId: string | null) => {
    writeDevice(deviceKeys.selectedProvider, providerId);
    setStoredId(providerId);
  }, []);

  const live = memberships ?? [];
  const selected = live.find((m) => m.provider.id === storedId) ?? live[0];
  /** True when the remembered business is no longer among the account's live memberships. */
  const lost = memberships !== undefined && storedId !== null && !live.some((m) => m.provider.id === storedId);

  return { selected, select, lost };
}
