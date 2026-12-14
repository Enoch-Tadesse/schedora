// Per-device preferences. These never hold tokens, cookies or personal data
// (CLAUDE.md: no tokens in localStorage), only UI choices.

const PREFIX = "schedora.";

export const deviceKeys = {
  lowBandwidth: "low-bandwidth",
  selectedProvider: "selected-provider",
  dismissedIncidents: "dismissed-incidents",
} as const;

type DeviceKey = (typeof deviceKeys)[keyof typeof deviceKeys];

export function readDevice(key: DeviceKey): string | null {
  try {
    return window.localStorage.getItem(PREFIX + key);
  } catch {
    return null;
  }
}

export function writeDevice(key: DeviceKey, value: string | null): void {
  try {
    if (value === null) {
      window.localStorage.removeItem(PREFIX + key);
    } else {
      window.localStorage.setItem(PREFIX + key, value);
    }
  } catch {
    // Storage can be full or blocked (private mode); the preference just won't persist.
  }
}

interface NetworkInformationLike {
  saveData?: boolean;
}

/** True when the device or browser asks to save data. */
export function deviceSavesData(): boolean {
  if (typeof navigator === "undefined") {
    return false;
  }
  const connection = (navigator as Navigator & { connection?: NetworkInformationLike }).connection;
  return connection?.saveData === true;
}
