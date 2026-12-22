// The API of the workbench as React sees it: one session, one client, one
// event stream and one query cache, made once for the page, and the hooks
// that the pages use.

import { QueryClientProvider, useQuery, type QueryClient, type UseQueryResult } from "@tanstack/react-query";
import { createContext, useCallback, useContext, useEffect, useRef, useSyncExternalStore, type ReactNode } from "react";

import type { ApiClient } from "./client";
import { proofHost } from "./devHost";
import { EventStream, type StreamStatus, type TopicListener } from "./events";
import { browserKeyStore } from "./keyStore";
import { followPage } from "./pageLife";
import { createQueryClient, linkTopics, queryKeys } from "./queries";
import { Session, type SessionEnv, type SessionState } from "./session";
import type { Meta } from "./types.gen";

/** Everything that talks to the daemon. */
export interface Api {
  readonly session: Session;
  readonly client: ApiClient;
  readonly stream: EventStream;
  readonly queries: QueryClient;
  /** Starts the session and the stream. It takes the login code out of the address before it returns. */
  start(): void;
  /** Stops the timers, the stream and the listeners. */
  stop(): void;
}

/** Returns the parts of this browser that the session uses. */
export function browserEnv(): SessionEnv {
  const crypto = globalThis.crypto as Crypto | undefined;
  const random = crypto && typeof crypto.getRandomValues === "function" ? crypto : undefined;
  return {
    fetch: (input, init) => globalThis.fetch(input, init),
    storage: () => window.localStorage,
    location: window.location,
    history: window.history,
    onStorage: (listener) => {
      window.addEventListener("storage", listener);
      return () => window.removeEventListener("storage", listener);
    },
    // crypto.getRandomValues works on plain HTTP too. A browser without it
    // gets no session: a challenge of zeros would prove nothing.
    fillRandom: random ? (bytes) => random.getRandomValues(bytes) : undefined,
    // Web Crypto is there only in a secure context: on plain HTTP at an
    // address of the network the session keeps no keys.
    subtle: crypto?.subtle,
    keys: browserKeyStore(() => window.indexedDB),
    secure: window.isSecureContext,
    proofHost: proofHost(window.location.host),
    now: () => Date.now(),
    random: () => Math.random(),
  };
}

/** Makes the API of the page. Tests give parts of the browser of their own. */
export function createApi(env: Partial<SessionEnv> = {}, options: { silenceMs?: number } = {}): Api {
  const full: SessionEnv = { ...browserEnv(), ...env };
  const session = new Session(full);
  const stream = new EventStream(session, { random: full.random, ...options });
  const queries = createQueryClient();
  let stops: (() => void)[] = [];
  return {
    session,
    client: session.client,
    stream,
    queries,
    start() {
      session.start();
      stops = [
        linkTopics(stream, queries),
        // A page put away or hidden for a while gives its connection back.
        followPage(stream, window, document),
        // The data of a session goes with it.
        session.subscribe(() => {
          if (session.getState().kind === "signedOut") {
            queries.clear();
          }
        }),
      ];
      stream.start();
    },
    stop() {
      stream.stop();
      session.stop();
      for (const stop of stops) {
        stop();
      }
      stops = [];
    },
  };
}

const ApiContext = createContext<Api | null>(null);

/** Gives the API to the components under it. */
export function ApiProvider({ api, children }: { readonly api: Api; readonly children: ReactNode }) {
  return (
    <ApiContext.Provider value={api}>
      <QueryClientProvider client={api.queries}>{children}</QueryClientProvider>
    </ApiContext.Provider>
  );
}

/** Returns the API of the page. */
export function useApi(): Api {
  const api = useContext(ApiContext);
  if (!api) {
    throw new Error("useApi needs an ApiProvider above it.");
  }
  return api;
}

/** Returns the client, for the queries and the mutations of a page. */
export function useApiClient(): ApiClient {
  return useApi().client;
}

/** Returns the state of the session, and renders again when it changes. */
export function useSessionState(): SessionState {
  const { session } = useApi();
  return useSyncExternalStore(
    useCallback((listener) => session.subscribe(listener), [session]),
    () => session.getState(),
  );
}

/** Returns the function that signs this browser out. */
export function useSignOut(): () => Promise<void> {
  const { session } = useApi();
  return useCallback(() => session.signOut(), [session]);
}

/** Returns the function that asks the daemon again at once. */
export function useRetry(): () => void {
  const { session } = useApi();
  return useCallback(() => session.retry(), [session]);
}

/** Returns the state of the event stream, and renders again when it changes. */
export function useStreamStatus(): StreamStatus {
  const { stream } = useApi();
  return useSyncExternalStore(
    useCallback((listener) => stream.onStatus(listener), [stream]),
    () => stream.status(),
  );
}

/** Calls the handler for each event of the topic while the component is shown. */
export function useTopic(topic: string, handler: TopicListener): void {
  const { stream } = useApi();
  const latest = useRef(handler);
  useEffect(() => {
    latest.current = handler;
  });
  useEffect(() => stream.subscribe(topic, (event) => latest.current(event)), [stream, topic]);
}

/** Reads GET /api/v1/meta: what this daemon is and what it can do. */
export function useMeta(): UseQueryResult<Meta> {
  const { client } = useApi();
  const state = useSessionState();
  return useQuery({
    queryKey: queryKeys.meta,
    queryFn: ({ signal }) => client.request<Meta>("GET", "/meta", { signal }),
    enabled: state.kind === "signedIn",
  });
}
