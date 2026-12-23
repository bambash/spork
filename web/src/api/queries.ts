// The query cache of the workbench (TanStack Query), and the one table that
// links a topic of the event stream to the queries that it makes stale.
//
// A query key names a route and its parameters, never a secret: the cache
// and its keys can show up in developer tools.

import { QueryClient, type QueryKey } from "@tanstack/react-query";

import type { EventStream } from "./events";
import {
  TopicChats,
  TopicEngineInstall,
  TopicEngineInstallFinished,
  TopicFleetInstance,
  TopicFleetPolicy,
  TopicHubDownload,
  TopicHubDownloadFinished,
  TopicNotification,
} from "./types.gen";

/** The keys of the queries. A page lane adds its own here. */
export const queryKeys = {
  /** GET /api/v1/meta. */
  meta: ["meta"],
  /** GET /api/v1/models. */
  models: ["models"],
  /** GET /api/v1/models/{id}/settings. The query adds the model ID. */
  modelSettings: ["models.settings"],
  /** GET /api/v1/models/{id}/facts: what the model list of the gateway states. The query adds the model ID. */
  modelFacts: ["models.facts"],
  /** GET /api/v1/fleet. */
  fleet: ["fleet"],
  /** GET /api/v1/fleet/instances/{id}/log. The query adds the instance ID. */
  fleetLog: ["fleet.log"],
  /** GET /api/v1/fleet/policy: the idle time and the pinned models. */
  fleetPolicy: ["fleet.policy"],
  /** GET /api/v1/settings/gateway. */
  gatewaySettings: ["settings.gateway"],
  /** GET /api/v1/gateway/keys. It never holds the value of a key. */
  gatewayKeys: ["gateway.keys"],
  /** GET /api/v1/doctor: the last report of the doctor. A fresh run replaces it. */
  doctor: ["doctor"],
  /** GET /api/v1/settings/models. */
  modelFolders: ["settings.models"],
  /** GET /api/v1/engines. A read probes only an engine folder without a record; Check again probes one copy. */
  engines: ["engines"],
  /** GET /api/v1/settings/engines. */
  engineFolders: ["settings.engines"],
  /** GET /api/v1/engines/{engine}/releases from the cache of the daemon. The query adds the engine ID. */
  engineReleases: ["engines.releases"],
  /** GET /api/v1/engines/{engine}/installs. The query adds the engine ID. The event stream says when it changes. */
  engineInstalls: ["engines.installs"],
  /** GET /api/v1/engines/{engine}/repository: the repository that an engine follows. The query adds the engine ID. */
  engineRepository: ["engines.repository"],
  /**
   * GET /api/v1/vitals/history. Home appends each vitals.sample event to it,
   * so the topic has no row in topicQueries.
   */
  vitalsHistory: ["vitals.history"],
  /** GET /api/v1/usage/requests. The Usage page reads it again on a timer while it is shown. */
  usageRequests: ["usage.requests"],
  /** GET /api/v1/usage/history. The query adds the span. */
  usageHistory: ["usage.history"],
  /** GET /api/v1/hub/search. The query adds the search. Sent only when the user searches. */
  hubSearch: ["hub.search"],
  /** GET /api/v1/hub/repo. The query adds the repo ID. */
  hubRepo: ["hub.repo"],
  /** GET /api/v1/hub/card. The query adds the repo ID. */
  hubCard: ["hub.card"],
  /** GET /api/v1/hub/downloads. The event stream says when it changes. */
  hubDownloads: ["hub.downloads"],
  /** GET /api/v1/bench: the run that measures and the saved runs. The Bench page reads it again each second while a run measures. */
  bench: ["bench"],
  /** GET /api/v1/bench/{id}. The query adds the run ID. */
  benchRun: ["bench.run"],
  /** GET /api/v1/integrations. Never holds a key value. */
  integrations: ["integrations"],
  /** GET /api/v1/library/storage. The daemon keeps a measure of the folders for 30 seconds. */
  libraryStorage: ["library.storage"],
  /**
   * GET /api/v1/library/notes. The key starts with "models" on purpose: every
   * change that marks the list stale (a save of the folders, Scan again, a
   * delete, a finished download) marks the notes stale too.
   */
  libraryNotes: ["models", "notes"],
  /** GET /api/v1/settings/control: the workbench address and whether a password is set. */
  controlSettings: ["settings.control"],
  /** GET /api/v1/catalog. The catalog ships inside Spork and does not change while it runs. */
  catalog: ["catalog"],
  /** GET /api/v1/notifications: the list, newest first, with the unread count. */
  notifications: ["notifications"],
  /** GET /api/v1/chats: the conversations without their messages, and whether they are kept. */
  chats: ["chats"],
  /** GET /api/v1/settings/chat. */
  chatSettings: ["settings.chat"],
} as const satisfies Record<string, QueryKey>;

/**
 * The queries that each topic makes stale. An event of the topic marks them
 * stale, and the ones that a page shows are read again. A service that
 * publishes a topic adds its row here.
 *
 * The stream's own topics are not here: "lagged", and a "hello" after a
 * break, mark every query stale (linkTopics).
 */
export const topicQueries: Readonly<Record<string, readonly QueryKey[]>> = {
  // Every change of an instance: its state, its progress, its end.
  // A load or an unload also changes the context that the model list states.
  [TopicFleetInstance]: [queryKeys.fleet, queryKeys.fleetLog, queryKeys.modelFacts],
  // A change of the idle time or of the pinned models.
  [TopicFleetPolicy]: [queryKeys.fleetPolicy],
  // A change of a download: its state, a file, its progress while it runs.
  [TopicHubDownload]: [queryKeys.hubDownloads],
  // A download that finished: the library lists its model now.
  [TopicHubDownloadFinished]: [queryKeys.hubDownloads, queryKeys.models, queryKeys.libraryStorage],
  // A change of the notifications: a new one, read, dismissed or resolved.
  [TopicNotification]: [queryKeys.notifications],
  // A change of an install job: a step, the download, the output.
  [TopicEngineInstall]: [queryKeys.engineInstalls],
  // An install that ended: the copies and the releases change too.
  [TopicEngineInstallFinished]: [queryKeys.engineInstalls, queryKeys.engines, queryKeys.engineReleases],
  // A conversation was made, saved or deleted, or the setting changed.
  [TopicChats]: [queryKeys.chats, queryKeys.chatSettings],
};

/**
 * Returns the query client of the workbench.
 *
 * No request is sent twice: a request that changes something must not run
 * twice, and one that reads is read again when its topic says so. The
 * daemon is on loopback, so the browser's idea of being online says nothing
 * about it.
 */
export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: false,
        networkMode: "always",
        // The event stream says when data changes.
        staleTime: Infinity,
        refetchOnWindowFocus: false,
        refetchOnReconnect: false,
      },
      mutations: {
        retry: false,
        networkMode: "always",
      },
    },
  });
}

/** Marks queries stale when their topic has an event. Returns the removal. */
export function linkTopics(
  stream: Pick<EventStream, "subscribe" | "onMissed">,
  queries: Pick<QueryClient, "invalidateQueries">,
  table: Readonly<Record<string, readonly QueryKey[]>> = topicQueries,
): () => void {
  const removals = Object.entries(table).map(([topic, keys]) =>
    stream.subscribe(topic, () => {
      for (const queryKey of keys) {
        void queries.invalidateQueries({ queryKey });
      }
    }),
  );
  removals.push(stream.onMissed(() => void queries.invalidateQueries()));
  return () => {
    for (const remove of removals) {
      remove();
    }
  };
}
