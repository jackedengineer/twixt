import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useParams } from "react-router";
import { ApiError, api, type Mode, type Session } from "./api";

export const sessionKey = ["session"] as const;

/** The signed-in user, or null when nobody is signed in. */
export function useSession() {
  return useQuery({
    queryKey: sessionKey,
    queryFn: async (): Promise<Session | null> => {
      try {
        return await api<Session>("GET", "/session");
      } catch (e) {
        if (e instanceof ApiError && e.status === 401) return null;
        throw e;
      }
    },
    staleTime: 5 * 60_000,
    retry: false,
  });
}

export function useSignOut() {
  const client = useQueryClient();
  return async () => {
    await api("DELETE", "/session");
    client.clear(); // drop everything the last user could see
    client.setQueryData(sessionKey, null);
  };
}

/** The project and mode in the URL, and the API path prefix for them. */
export function useScope() {
  const { projectId = "", mode = "test" } = useParams();
  const m: Mode = mode === "live" ? "live" : "test";
  return { projectId, mode: m, base: `/projects/${projectId}/${m}`, home: `/p/${projectId}/${m}` };
}
