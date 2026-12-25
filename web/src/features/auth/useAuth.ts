import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "react-router-dom";

import { ApiError, authApi, type Membership, type User } from "../../lib/api";
import { turnOff } from "../../lib/push";

export const ME_QUERY_KEY = ["me"] as const;
export const MEMBERSHIPS_QUERY_KEY = ["me", "memberships"] as const;

export function useMe() {
  return useQuery<User | null, ApiError>({
    queryKey: ME_QUERY_KEY,
    queryFn: async () => {
      try {
        return await authApi.getMe();
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) {
          return null;
        }
        throw err;
      }
    },
    retry: false,
    staleTime: 30_000,
  });
}

export function useMemberships(enabled: boolean) {
  return useQuery<Membership[], ApiError>({
    queryKey: MEMBERSHIPS_QUERY_KEY,
    queryFn: async () => {
      const res = await authApi.getMemberships();
      return res.items;
    },
    enabled,
    retry: false,
  });
}

export function useLogout(showNotice: (msg: string) => void) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();

  return useMutation({
    mutationFn: async () => {
      await turnOff();
      return authApi.logout();
    },
    onSettled: () => {
      queryClient.setQueryData(ME_QUERY_KEY, null);
      queryClient.removeQueries({ queryKey: MEMBERSHIPS_QUERY_KEY });
      queryClient.removeQueries({ queryKey: ["me", "notifications"] });
      showNotice("Signed out");
      navigate("/", { replace: true });
    },
  });
}
