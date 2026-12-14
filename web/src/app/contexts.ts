// Shared app state for the global rules in UFS §2. Providers live in
// providers.tsx; screens read these through the hooks below.

import { createContext, useContext } from "react";

export interface TopMessageAction {
  label: string;
  to: string;
}

export interface TopMessageState {
  /** Shows a 2 second top message (GLB-02); a new message replaces the current one. */
  showMessage: (text: string, action?: TopMessageAction) => void;
}

export interface ConnectivityState {
  /** False while the browser is offline or the API answers 503 (GLB-03). */
  online: boolean;
  /** When the API last answered; shown in the offline banner. */
  lastLoadedAt: Date | null;
  /** Writes are disabled, never queued, while offline. */
  writesDisabled: boolean;
}

export interface LowBandwidthState {
  enabled: boolean;
  setEnabled: (enabled: boolean) => void;
  /** List page size: 20 in low-bandwidth mode (NFR-027), the API maximum otherwise. */
  pageSize: number;
}

export interface UpdateState {
  /** A new service worker is installed and waiting (dismissible notice). */
  available: boolean;
  /** The API answered 426: the app is blocked until it updates (GLB-05). */
  required: boolean;
  updating: boolean;
  dismissed: boolean;
  dismiss: () => void;
  applyUpdate: () => void;
}

export interface FormGuardState {
  /** Number of forms on screen holding unsaved typed text. */
  dirtyForms: number;
  register: () => () => void;
}

function missing(name: string): never {
  throw new Error(`${name} is used outside its provider`);
}

export const TopMessageContext = createContext<TopMessageState | null>(null);
export const ConnectivityContext = createContext<ConnectivityState | null>(null);
export const LowBandwidthContext = createContext<LowBandwidthState | null>(null);
export const UpdateContext = createContext<UpdateState | null>(null);
export const FormGuardContext = createContext<FormGuardState | null>(null);

export function useTopMessage(): TopMessageState {
  return useContext(TopMessageContext) ?? missing("useTopMessage");
}

export function useConnectivity(): ConnectivityState {
  return useContext(ConnectivityContext) ?? missing("useConnectivity");
}

export function useLowBandwidth(): LowBandwidthState {
  return useContext(LowBandwidthContext) ?? missing("useLowBandwidth");
}

export function useUpdate(): UpdateState {
  return useContext(UpdateContext) ?? missing("useUpdate");
}

export function useFormGuard(): FormGuardState | null {
  return useContext(FormGuardContext);
}
