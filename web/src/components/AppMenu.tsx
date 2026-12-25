import { useCallback, useEffect, useRef } from "react";
import { useIsMutating } from "@tanstack/react-query";
import { Link, useLocation, useNavigate } from "react-router-dom";

import { areaHome, areaLabels, businessHome, menuModel, roleLabels, type Area } from "../app/areas";
import { useLowBandwidth } from "../app/contexts";
import { useLogout, useMe, useMemberships } from "../features/auth/useAuth";
import { useUnread } from "../features/notifications/useUnread";
import type { Membership } from "../lib/api";
import { fillMessage, messages } from "../lib/messages";
import { Button } from "./Button";
import { Icon } from "./Icon";
import { Skeleton } from "./Skeleton";

const MENU_HISTORY_FLAG = "schedoraMenu";

function menuEntryIsCurrent(): boolean {
  const state: unknown = window.history.state;
  return typeof state === "object" && state !== null && MENU_HISTORY_FLAG in state;
}

export interface AppMenuProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  area: Area;
  selected: Membership | undefined;
  onSelectProvider: (providerId: string) => void;
  showNotice: (message: string) => void;
}

/**
 * GLB-01: one drawer for navigation and context switches, listing only what
 * the current role may use. Back closes it without performing an action.
 */
export function AppMenu({ open, onOpenChange, area, selected, onSelectProvider, showNotice }: AppMenuProps) {
  const dialog = useRef<HTMLDialogElement>(null);
  const navigate = useNavigate();
  const location = useLocation();
  const { data: user } = useMe();
  const memberships = useMemberships(Boolean(user) && (open || area === "provider"));
  const unread = useUnread(Boolean(user) && open);
  const logout = useLogout(showNotice);
  const writesInFlight = useIsMutating() > 0;
  const { enabled: lowBandwidth, setEnabled: setLowBandwidth } = useLowBandwidth();

  const model = menuModel(area, user, memberships.data, selected);

  // Memberships are re-read each time the menu opens (GLB-01 conditional behaviour).
  const refetchMemberships = memberships.refetch;
  useEffect(() => {
    if (open && user) {
      void refetchMemberships();
    }
  }, [open, user, refetchMemberships]);

  // Opening pushes a same-address history entry so the phone's Back closes the menu.
  useEffect(() => {
    const node = dialog.current;
    if (!node) {
      return;
    }
    if (open && !node.open) {
      node.showModal();
      if (!menuEntryIsCurrent()) {
        window.history.pushState({ ...(window.history.state as object), [MENU_HISTORY_FLAG]: true }, "");
      }
    } else if (!open && node.open) {
      node.close();
    }
  }, [open]);

  useEffect(() => {
    if (!open) {
      return;
    }
    const onPopState = () => onOpenChange(false);
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, [open, onOpenChange]);

  const close = useCallback(() => {
    if (menuEntryIsCurrent()) {
      window.history.back();
    }
    onOpenChange(false);
  }, [onOpenChange]);

  /** Leaves the menu for a destination, replacing the menu's history entry. */
  const go = useCallback(
    (to: string) => {
      onOpenChange(false);
      navigate(to, { replace: menuEntryIsCurrent() });
    },
    [navigate, onOpenChange],
  );

  const signInTarget = location.pathname.startsWith("/sign-in")
    ? "/sign-in"
    : `/sign-in?return_to=${encodeURIComponent(location.pathname + location.search)}`;

  const roleText =
    area === "provider" && selected
      ? `${selected.provider.name}, ${roleLabels[selected.role].toLowerCase()}`
      : area === "admin"
        ? areaLabels.admin
        : user
          ? areaLabels.customer
          : null;

  return (
    <dialog
      ref={dialog}
      id="app-menu"
      className="drawer"
      aria-label={messages.appMenu}
      onCancel={(event) => {
        event.preventDefault();
        close();
      }}
      onClick={(event) => {
        // A click on the backdrop lands on the dialog element itself.
        if (event.target === event.currentTarget) {
          close();
        }
      }}
    >
      <div className="drawer__head">
        <div className="drawer__identity">
          <span className="drawer__name">{user ? user.display_name : messages.guest}</span>
          {roleText ? <span className="drawer__role">{roleText}</span> : null}
        </div>
        <button type="button" className="icon-button" onClick={close}>
          <Icon name="close" label={messages.closeMenu} />
        </button>
      </div>

      <div className="drawer__body">
        {model.areas.length > 1 ? (
          <div className="drawer__section">
            <span className="drawer__section-title" id="menu-area-title">
              {messages.areaLabel}
            </span>
            <div className="segmented" role="group" aria-labelledby="menu-area-title">
              {model.areas.map((candidate) => (
                <button
                  key={candidate}
                  type="button"
                  className="segmented__option"
                  aria-pressed={candidate === area}
                  onClick={() => go(candidate === "provider" ? businessHome(selected) : areaHome[candidate])}
                >
                  {areaLabels[candidate]}
                </button>
              ))}
            </div>
          </div>
        ) : null}

        {user && area === "provider" ? (
          <div className="drawer__section">
            <span className="drawer__section-title">{messages.businessLabel}</span>
            {memberships.isPending ? <Skeleton rows={2} variant="line" /> : null}
            {memberships.isError ? (
              <div className="cluster">
                <span>{messages.couldNotLoadBusinesses}</span>
                <Button variant="quiet" onClick={() => void memberships.refetch()}>
                  {messages.retry}
                </Button>
              </div>
            ) : null}
            {memberships.data && memberships.data.length > 1 ? (
              <ul className="nav-list">
                {memberships.data.map((m) => (
                  <li key={m.id}>
                    <button
                      type="button"
                      className="nav-list__link switch-row"
                      aria-current={m.provider.id === selected?.provider.id ? "true" : undefined}
                      onClick={() => {
                        onSelectProvider(m.provider.id);
                        go(businessHome(m));
                      }}
                    >
                      <Icon name="store" />
                      <span className="switch-row__text">
                        <span>{m.provider.name}</span>
                        <span className="small muted">{roleLabels[m.role]}</span>
                      </span>
                    </button>
                  </li>
                ))}
              </ul>
            ) : null}
          </div>
        ) : null}

        <nav aria-label={areaLabels[area]}>
          <ul className="nav-list">
            {model.destinations.map((destination) => (
              <li key={destination.id}>
                <Link
                  className="nav-list__link"
                  to={destination.to}
                  aria-current={location.pathname === destination.to ? "page" : undefined}
                  onClick={(event) => {
                    event.preventDefault();
                    go(destination.to);
                  }}
                >
                  <Icon name={destination.icon} />
                  {destination.label}
                  {destination.to === "/inbox" && unread > 0 ? (
                    <span className="count">{fillMessage(messages.unreadCount, { count: unread })}</span>
                  ) : null}
                </Link>
              </li>
            ))}
            {model.showRegisterBusiness ? (
              <li>
                <Link
                  className="nav-list__link"
                  to="/business/new"
                  onClick={(event) => {
                    event.preventDefault();
                    go("/business/new");
                  }}
                >
                  <Icon name="store" />
                  {messages.registerBusiness}
                </Link>
              </li>
            ) : null}
          </ul>
        </nav>

        <div className="drawer__section">
          <button
            type="button"
            role="switch"
            aria-checked={lowBandwidth}
            className="switch-row"
            onClick={() => setLowBandwidth(!lowBandwidth)}
          >
            <Icon name="leaf" />
            <span className="switch-row__text">
              <span>{messages.lowBandwidth}</span>
              <span className="small muted">{messages.lowBandwidthHint}</span>
            </span>
            <span className="switch" aria-hidden="true" />
          </button>
        </div>
      </div>

      <div className="drawer__foot">
        {user ? (
          <Button
            variant="secondary"
            block
            loading={logout.isPending}
            disabled={writesInFlight}
            onClick={() => {
              onOpenChange(false);
              logout.mutate();
            }}
          >
            <Icon name="signOut" />
            {messages.signOut}
          </Button>
        ) : (
          <Link
            className="button button--primary button--block"
            to={signInTarget}
            onClick={(event) => {
              event.preventDefault();
              go(signInTarget);
            }}
          >
            <Icon name="signIn" />
            {messages.signIn}
          </Link>
        )}
      </div>
    </dialog>
  );
}
