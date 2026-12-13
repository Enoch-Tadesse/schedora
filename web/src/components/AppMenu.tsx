import { useEffect, useState } from "react";
import { Link } from "react-router-dom";

import { currentReturnTo } from "../lib/api";
import { useLogout, useMe, useMemberships } from "../features/auth/useAuth";

export interface AppMenuProps {
  showNotice: (msg: string) => void;
}

export function AppMenu({ showNotice }: AppMenuProps) {
  const [open, setOpen] = useState(false);
  const { data: user } = useMe();
  const memberships = useMemberships(Boolean(user) && open);
  const logout = useLogout(showNotice);

  const refetchMemberships = memberships.refetch;
  useEffect(() => {
    if (open && user) {
      void refetchMemberships();
    }
  }, [open, user, refetchMemberships]);

  const returnPath = currentReturnTo();
  const signInTarget = returnPath.startsWith("/sign-in")
    ? "/sign-in"
    : `/sign-in?return_to=${encodeURIComponent(returnPath)}`;
  const isOwner = memberships.data?.some((m) => m.role === "owner") ?? false;
  const needsMfaLink = Boolean(user && (user.platform_role === "admin" || isOwner || user.totp_enrolled));

  return (
    <header style={{ borderBottom: "1px solid #e5e7eb", padding: "0.75rem 1rem" }}>
      <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", maxWidth: "48rem", margin: "0 auto" }}>
        <Link to="/" style={{ fontWeight: 700, textDecoration: "none", color: "inherit" }}>
          Schedora
        </Link>
        <div style={{ display: "flex", alignItems: "center", gap: "0.75rem" }}>
          {user ? (
            <span>{user.display_name}</span>
          ) : (
            <Link to={signInTarget}>Sign in</Link>
          )}
          <button
            type="button"
            aria-expanded={open}
            aria-controls="app-menu-drawer"
            onClick={() => setOpen((v) => !v)}
          >
            Menu
          </button>
        </div>
      </div>

      {open ? (
        <nav
          id="app-menu-drawer"
          aria-label="App menu"
          style={{
            maxWidth: "48rem",
            margin: "0.75rem auto 0",
            padding: "0.75rem",
            border: "1px solid #e5e7eb",
            borderRadius: "0.375rem",
          }}
        >
          <div style={{ marginBottom: "0.5rem", fontWeight: 600 }}>
            {user ? user.display_name : <Link to={signInTarget} onClick={() => setOpen(false)}>Sign in</Link>}
          </div>

          <ul style={{ listStyle: "none", padding: 0, margin: 0, display: "grid", gap: "0.375rem" }}>
            <li>
              <Link to="/" onClick={() => setOpen(false)}>
                Home
              </Link>
            </li>
            {user ? (
              <>
                <li>
                  <Link to="/account" onClick={() => setOpen(false)}>
                    Account
                  </Link>
                </li>
                <li>
                  <Link to="/account/devices" onClick={() => setOpen(false)}>
                    Signed-in devices
                  </Link>
                </li>
                {needsMfaLink ? (
                  <li>
                    <Link
                      to={user.totp_enrolled ? "/verify" : "/verify/setup"}
                      onClick={() => setOpen(false)}
                    >
                      Two-step verification
                    </Link>
                  </li>
                ) : null}
              </>
            ) : null}
          </ul>

          {user ? (
            <div style={{ marginTop: "0.75rem" }}>
              {memberships.isLoading ? <p>Loading businesses...</p> : null}
              {memberships.isError ? (
                <div>
                  <p>Could not load businesses</p>
                  <button type="button" onClick={() => void memberships.refetch()}>
                    Retry
                  </button>
                </div>
              ) : null}
              {memberships.data && memberships.data.length > 1 ? (
                <div>
                  <p style={{ fontWeight: 600, marginBottom: "0.25rem" }}>Businesses</p>
                  <ul style={{ listStyle: "none", padding: 0, margin: 0 }}>
                    {memberships.data.map((m) => (
                      <li key={m.id}>
                        {m.provider.name} ({m.role})
                      </li>
                    ))}
                  </ul>
                </div>
              ) : null}

              <div style={{ marginTop: "0.75rem" }}>
                <button
                  type="button"
                  disabled={logout.isPending}
                  onClick={() => {
                    setOpen(false);
                    logout.mutate();
                  }}
                >
                  Sign out
                </button>
              </div>
            </div>
          ) : null}
        </nav>
      ) : null}
    </header>
  );
}
