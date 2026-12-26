import { useCallback, useEffect, useRef, useState } from "react";
import { useIsFetching, useIsMutating } from "@tanstack/react-query";
import { Link, NavLink, Outlet, useLocation, useNavigate } from "react-router-dom";

import { AppMenu } from "../components/AppMenu";
import { Icon } from "../components/Icon";
import { IncidentBanner, type Incident } from "../components/IncidentBanner";
import { Mark } from "../components/Mark";
import { OfflineBanner } from "../components/OfflineBanner";
import { UpdateRequiredPage } from "../components/StatusPages";
import { UpdateNotice } from "../components/UpdateNotice";
import { useMe, useMemberships } from "../features/auth/useAuth";
import { useDevicePush } from "../features/notifications/useDevicePush";
import { useUnread } from "../features/notifications/useUnread";
import { DESKTOP, useMediaQuery } from "../hooks/useMediaQuery";
import type { Membership } from "../lib/api";
import { fillMessage, messages } from "../lib/messages";
import { areaForLocation, areaHome, areaLabels, menuModel, type Area } from "./areas";
import { useTopMessage, useUpdate } from "./contexts";
import { useSelectedProvider } from "./selectedProvider";

// Incidents arrive with S19 (GLB-04); the banner is wired and waits for data.
const NO_INCIDENTS: Incident[] = [];

/** The current area's pages, always in view where there is room; a phone has them in the app menu. */
function AreaNav({ area, selected }: { area: Area; selected: Membership | undefined }) {
  const { data: user } = useMe();
  const unread = useUnread(Boolean(user));
  if (!user || (area === "provider" && !selected)) {
    return null;
  }
  return (
    <nav className="band__nav" aria-label={messages.pages}>
      {menuModel(area, user, undefined, selected).destinations.map((d) => (
        <NavLink key={d.id} className="band__item" to={d.to} state={{ area }} end={d.to === areaHome[area]}>
          {area === "customer" ? null : <Icon name={d.icon} />}
          {d.label}
          {d.to === "/inbox" && unread > 0 ? (
            <span className="band__count" aria-label={fillMessage(messages.unreadCount, { count: unread })}>
              {unread}
            </span>
          ) : null}
        </NavLink>
      ))}
    </nav>
  );
}

/** The frame every screen renders inside: navigation, global banners, content region, app menu. */
export function AppShell() {
  const location = useLocation();
  const navigate = useNavigate();
  const area = areaForLocation(location);
  const { data: user } = useMe();
  const memberships = useMemberships(Boolean(user) && area === "provider");
  const { selected, select, lost } = useSelectedProvider(memberships.data);
  const { showMessage } = useTopMessage();
  const { required } = useUpdate();
  useDevicePush(user?.id);
  const [menuOpen, setMenuOpen] = useState(false);
  const busy = useIsFetching() + useIsMutating() > 0;
  const main = useRef<HTMLElement>(null);
  const desktop = useMediaQuery(DESKTOP);

  // A remembered business whose membership ended sends the user back to the Customer area (UFS §2.1).
  useEffect(() => {
    if (lost) {
      select(null);
      if (area === "provider") {
        navigate(areaHome.customer, { replace: true });
        showMessage(messages.lostBusinessAccess);
      }
    }
  }, [lost, area, select, navigate, showMessage]);

  // Move focus to the new page for keyboard and screen reader users, unless the page placed it.
  useEffect(() => {
    const region = main.current;
    if (region && !region.contains(document.activeElement)) {
      region.focus({ preventScroll: true });
    }
  }, [location.pathname]);

  const onSelectProvider = useCallback((providerId: string) => select(providerId), [select]);

  const signInTarget = location.pathname.startsWith("/sign-in")
    ? "/sign-in"
    : `/sign-in?return_to=${encodeURIComponent(location.pathname + location.search)}`;
  const context =
    area === "provider" ? (selected?.provider.name ?? areaLabels.provider) : area === "admin" ? areaLabels.admin : null;

  return (
    <div className="shell" data-area={area === "provider" ? "business" : area} data-home={location.pathname === "/"}>
      <a className="skip-link" href="#main">
        {messages.skipToContent}
      </a>
      <header className="band">
        <div className="band__inner">
          <Link className="band__brand" to={areaHome[area]}>
            <Mark className="h-9" />
            Schedora
          </Link>
          {context ? <span className="band__context">{context}</span> : null}
          {desktop ? <AreaNav area={area} selected={selected} /> : null}
          <div className="band__actions">
            {user === null ? (
              <Link className="band__link" to={signInTarget}>
                {messages.signIn}
              </Link>
            ) : null}
            <button
              type="button"
              className="band__menu"
              aria-haspopup="dialog"
              aria-expanded={menuOpen}
              aria-controls="app-menu"
              onClick={() => setMenuOpen(true)}
            >
              <Icon name="menu" />
              {messages.menu}
            </button>
          </div>
        </div>
        <div className="horizon" data-active={busy} aria-hidden="true">
          <span className="horizon__sun" />
        </div>
      </header>

      <div className="shell__banners">
        <OfflineBanner />
        <UpdateNotice />
        <IncidentBanner incidents={NO_INCIDENTS} />
      </div>

      <main id="main" className="shell__main" ref={main} tabIndex={-1}>
        {required ? <UpdateRequiredPage /> : <Outlet context={{ business: selected, selectBusiness: onSelectProvider }} />}
      </main>

      <AppMenu
        open={menuOpen}
        onOpenChange={setMenuOpen}
        area={area}
        selected={selected}
        onSelectProvider={onSelectProvider}
        showNotice={showMessage}
      />
    </div>
  );
}
