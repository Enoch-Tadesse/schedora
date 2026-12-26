import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";

import { TopMessage } from "../components/TopMessage";
import { subscribeApiEvents } from "../lib/api";
import { deviceKeys, deviceSavesData, readDevice, writeDevice } from "../lib/device";
import { applyServiceWorkerUpdate, registerServiceWorker } from "../sw/register";
import {
  ConnectivityContext,
  FormGuardContext,
  LowBandwidthContext,
  TopMessageContext,
  UpdateContext,
  type TopMessageAction,
} from "./contexts";

export const TOP_MESSAGE_MS = 2000;
/** While the API is down, active reads are retried this often to notice recovery. */
export const RECOVERY_PROBE_MS = 15_000;
const LOW_BANDWIDTH_PAGE_SIZE = 20;
const DEFAULT_PAGE_SIZE = 50;

interface Message {
  id: number;
  text: string;
  action?: TopMessageAction;
}

export function TopMessageProvider({ children }: { children: ReactNode }) {
  const [message, setMessage] = useState<Message | null>(null);
  const counter = useRef(0);

  const showMessage = useCallback((text: string, action?: TopMessageAction) => {
    counter.current += 1;
    setMessage({ id: counter.current, text, action });
  }, []);

  useEffect(() => {
    if (!message) {
      return;
    }
    const timer = window.setTimeout(() => setMessage(null), TOP_MESSAGE_MS);
    return () => window.clearTimeout(timer);
  }, [message]);

  const value = useMemo(() => ({ showMessage }), [showMessage]);

  return (
    <TopMessageContext.Provider value={value}>
      {children}
      <TopMessage message={message} onDone={() => setMessage(null)} />
    </TopMessageContext.Provider>
  );
}

function browserOnline(): boolean {
  return typeof navigator === "undefined" ? true : navigator.onLine !== false;
}

export function ConnectivityProvider({ children }: { children: ReactNode }) {
  const queryClient = useQueryClient();
  const [networkUp, setNetworkUp] = useState(browserOnline);
  const [apiUp, setApiUp] = useState(true);
  const [lastLoadedAt, setLastLoadedAt] = useState<Date | null>(null);

  useEffect(() => {
    const goOnline = () => setNetworkUp(true);
    const goOffline = () => setNetworkUp(false);
    window.addEventListener("online", goOnline);
    window.addEventListener("offline", goOffline);
    return () => {
      window.removeEventListener("online", goOnline);
      window.removeEventListener("offline", goOffline);
    };
  }, []);

  useEffect(
    () =>
      subscribeApiEvents((event) => {
        if (event.type === "reachable") {
          setApiUp(true);
          setLastLoadedAt(new Date());
        } else if (event.type === "unreachable") {
          setApiUp(false);
        }
      }),
    [],
  );

  const online = networkUp && apiUp;
  const wasOnline = useRef(online);

  // Reconnect: the banner goes away and the current page reloads its data (GLB-03).
  useEffect(() => {
    if (online && !wasOnline.current) {
      void queryClient.invalidateQueries({ refetchType: "active" });
    }
    wasOnline.current = online;
  }, [online, queryClient]);

  // The browser says it is online but the API is down: probe until it answers,
  // and at once when the network has just returned.
  const networkWasUp = useRef(networkUp);
  useEffect(() => {
    const returned = networkUp && !networkWasUp.current;
    networkWasUp.current = networkUp;
    if (apiUp || !networkUp) {
      return;
    }
    if (returned) {
      void queryClient.refetchQueries({ type: "active" });
    }
    const timer = window.setInterval(() => {
      void queryClient.refetchQueries({ type: "active" });
    }, RECOVERY_PROBE_MS);
    return () => window.clearInterval(timer);
  }, [apiUp, networkUp, queryClient]);

  const value = useMemo(
    () => ({ online, lastLoadedAt, writesDisabled: !online }),
    [online, lastLoadedAt],
  );
  return <ConnectivityContext.Provider value={value}>{children}</ConnectivityContext.Provider>;
}

function initialLowBandwidth(): boolean {
  const stored = readDevice(deviceKeys.lowBandwidth);
  if (stored === "on") {
    return true;
  }
  if (stored === "off") {
    return false;
  }
  return deviceSavesData();
}

export function LowBandwidthProvider({ children }: { children: ReactNode }) {
  const [enabled, setEnabledState] = useState(initialLowBandwidth);

  useEffect(() => {
    document.documentElement.toggleAttribute("data-low-bandwidth", enabled);
  }, [enabled]);

  const setEnabled = useCallback((next: boolean) => {
    setEnabledState(next);
    writeDevice(deviceKeys.lowBandwidth, next ? "on" : "off");
  }, []);

  const value = useMemo(
    () => ({ enabled, setEnabled, pageSize: enabled ? LOW_BANDWIDTH_PAGE_SIZE : DEFAULT_PAGE_SIZE }),
    [enabled, setEnabled],
  );
  return <LowBandwidthContext.Provider value={value}>{children}</LowBandwidthContext.Provider>;
}

export function UpdateProvider({ children }: { children: ReactNode }) {
  const [available, setAvailable] = useState(false);
  const [required, setRequired] = useState(false);
  const [updating, setUpdating] = useState(false);
  const [dismissed, setDismissed] = useState(false);

  useEffect(() => {
    registerServiceWorker({
      onWaiting: () => {
        setAvailable(true);
        setDismissed(false);
      },
    });
  }, []);

  useEffect(
    () =>
      subscribeApiEvents((event) => {
        if (event.type === "client-outdated") {
          setRequired(true);
        }
      }),
    [],
  );

  const applyUpdate = useCallback(() => {
    setUpdating(true);
    void applyServiceWorkerUpdate();
  }, []);

  const dismiss = useCallback(() => setDismissed(true), []);

  const value = useMemo(
    () => ({ available, required, updating, dismissed, dismiss, applyUpdate }),
    [available, required, updating, dismissed, dismiss, applyUpdate],
  );
  return <UpdateContext.Provider value={value}>{children}</UpdateContext.Provider>;
}

export function FormGuardProvider({ children }: { children: ReactNode }) {
  const [dirtyForms, setDirtyForms] = useState(0);

  const register = useCallback(() => {
    setDirtyForms((n) => n + 1);
    return () => setDirtyForms((n) => n - 1);
  }, []);

  const value = useMemo(() => ({ dirtyForms, register }), [dirtyForms, register]);
  return <FormGuardContext.Provider value={value}>{children}</FormGuardContext.Provider>;
}

/** Every global provider except the query client and router, which callers own. */
export function AppProviders({ children }: { children: ReactNode }) {
  return (
    <TopMessageProvider>
      <ConnectivityProvider>
        <LowBandwidthProvider>
          <UpdateProvider>
            <FormGuardProvider>{children}</FormGuardProvider>
          </UpdateProvider>
        </LowBandwidthProvider>
      </ConnectivityProvider>
    </TopMessageProvider>
  );
}
