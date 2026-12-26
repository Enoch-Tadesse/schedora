import { useMutation, useQuery } from "@tanstack/react-query";
import { ArrowRight } from "lucide-react";

import { Notice } from "../../components/Notice";
import { authApi, type DemoAccount } from "../../lib/api";
import { messages } from "../../lib/messages";

/** The demo's people, each one press away. Shows nothing where the demo is off. */
export function DemoAccounts({ onSignedIn }: { onSignedIn: (account: DemoAccount) => Promise<void> }) {
  const accounts = useQuery({ queryKey: ["demo-accounts"], queryFn: authApi.demoAccounts, retry: false, staleTime: Infinity });
  const enter = useMutation({
    mutationFn: async (account: DemoAccount) => {
      await authApi.signInDemo(account.id);
      await onSignedIn(account);
    },
  });
  const items = accounts.data?.items ?? [];
  if (items.length === 0) {
    return null;
  }
  return (
    <section className="grid gap-4" aria-labelledby="demo-title">
      <div className="flex items-center gap-4">
        <span aria-hidden="true" className="h-px flex-1 bg-border" />
        <h2 id="demo-title" className="text-base font-semibold">
          {messages.tryDemo}
        </h2>
        <span aria-hidden="true" className="h-px flex-1 bg-border" />
      </div>
      <p className="small muted text-center">{messages.demoNeedsNoAccount}</p>
      <ul className="plain-list grid gap-2 sm:grid-cols-2">
        {items.map((a) => (
          <li key={a.id}>
            <button
              type="button"
              className="group flex min-h-16 w-full cursor-pointer items-center gap-3 rounded-xl border bg-background px-4 py-3 text-left transition-colors hover:border-primary hover:bg-primary-soft focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-default disabled:opacity-60"
              disabled={enter.isPending}
              aria-busy={(enter.isPending && enter.variables.id === a.id) || undefined}
              onClick={() => enter.mutate(a)}
            >
              <span className="grid min-w-0 flex-1">
                <strong>{a.part}</strong>
                <span className="small muted truncate">{a.display_name}</span>
              </span>
              <ArrowRight aria-hidden="true" className="size-4 shrink-0 text-muted-foreground transition-transform group-hover:translate-x-0.5" />
            </button>
          </li>
        ))}
      </ul>
      {enter.isError ? (
        <Notice tone="danger" role="alert">
          {messages.demoFailed}
        </Notice>
      ) : null}
    </section>
  );
}
