import { useQuery, useQueryClient } from "@tanstack/react-query";

import { pushState } from "../../lib/push";

const KEY = ["device", "push"] as const;

/** Whether this browser gets pushes; undefined while it is being found out. */
export function usePush() {
  const queryClient = useQueryClient();
  const query = useQuery({ queryKey: KEY, queryFn: pushState, staleTime: 0, networkMode: "always" });
  return { state: query.data, reload: () => queryClient.invalidateQueries({ queryKey: KEY }) };
}
