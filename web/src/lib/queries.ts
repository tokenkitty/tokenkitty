import { keepPreviousData, QueryCache, QueryClient, useQuery } from "@tanstack/react-query";
import { api, ApiError } from "./api";
import { type Filters, toSearch } from "./filters";

/** The query key of a report, so tests can seed the cache. */
export function reportKey(endpoint: string, f: Filters, extra: Record<string, string> = {}): readonly unknown[] {
  return ["report", endpoint, toSearch(f, extra)];
}

/** Loads a report for the current filters; the previous result stays on screen while a new one loads. */
export function useReport<T>(endpoint: string, f: Filters, extra: Record<string, string> = {}, enabled = true) {
  const search = toSearch(f, extra);
  return useQuery({
    queryKey: reportKey(endpoint, f, extra),
    queryFn: () => api<T>(`/api/v1/${endpoint}${search}`),
    placeholderData: keepPreviousData,
    enabled,
  });
}

/** A query client that sends the app back to sign-in when a session ends. */
export function createQueryClient(): QueryClient {
  const client: QueryClient = new QueryClient({
    queryCache: new QueryCache({
      onError: (err, query) => {
        if (err instanceof ApiError && err.status === 401 && query.queryKey[0] !== "me") {
          void client.invalidateQueries({ queryKey: ["me"] });
        }
      },
    }),
    defaultOptions: {
      queries: {
        staleTime: 60_000,
        refetchOnWindowFocus: false,
        retry: (count, err) => !(err instanceof ApiError && err.status < 500) && count < 2,
      },
    },
  });
  return client;
}
