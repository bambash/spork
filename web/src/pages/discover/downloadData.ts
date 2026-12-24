// The downloads of the Hub as the Discover tab shows them: the list, the
// start of a download and the actions on one, and the rules that turn a
// download into the text of the list.

import { useMutation, useQuery, useQueryClient, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";

import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  HubChoiceCheckpoint,
  HubDownloadCancelled,
  HubDownloadDone,
  HubDownloadFailed,
  HubDownloadPaused,
  HubDownloadQueued,
  HubDownloadRunning,
  type HubDownload,
  type HubDownloadList,
  type HubDownloadRequest,
  type HubDownloadState,
  type HubRepo,
} from "../../api/types.gen";
import type { StringKey, Translate } from "../../strings";
import type { Tone } from "../../ui/Badge";
import { formatAmount, formatPercent, sizeText } from "../../ui/format";

/** The name of the download manager in the features of the meta. */
export const DOWNLOADS_FEATURE = "downloads";

/** An action on one download. */
export type DownloadAction = "pause" | "resume" | "retry" | "cancel";

/** What an action on a download sends. */
export interface ActionInput {
  readonly id: string;
  readonly action: DownloadAction;
  /** For a cancel: also remove the folder of the download with its files. */
  readonly removeFiles?: boolean;
}

/** How often the list is read while a download waits or runs, in milliseconds. */
export const DOWNLOADS_POLL_MS = 2000;

/**
 * Returns the interval of the list query: each 2 seconds while a download is
 * queued or running, and none otherwise.
 */
export function downloadsPollMs(list: HubDownloadList | undefined): number | false {
  const busy = (list?.downloads ?? []).some(
    (job) => job.state === HubDownloadQueued || job.state === HubDownloadRunning,
  );
  return busy ? DOWNLOADS_POLL_MS : false;
}

/** Reads GET /api/v1/hub/downloads while signed in and enabled. The event stream says when it changes, and the list is read again while a download runs. */
export function useHubDownloads(enabled: boolean): UseQueryResult<HubDownloadList> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: queryKeys.hubDownloads,
    queryFn: ({ signal }) => client.call("hubDownloads", { signal }),
    enabled: state.kind === "signedIn" && enabled,
    refetchInterval: (query) => downloadsPollMs(query.state.data),
  });
}

/** Adds a download of a choice. The list is read again when the add settles. */
export function useAddDownload(): UseMutationResult<HubDownload, unknown, HubDownloadRequest> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: HubDownloadRequest) => client.call("hubDownloadAdd", { body }),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.hubDownloads }),
  });
}

/** The operation of each action that takes no body. */
const plainActions = {
  pause: "hubDownloadPause",
  resume: "hubDownloadResume",
  retry: "hubDownloadRetry",
} as const;

/** Runs an action on a download. The list is read again when it settles. */
export function useDownloadAction(): UseMutationResult<HubDownload, unknown, ActionInput> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, action, removeFiles }: ActionInput) =>
      action === "cancel"
        ? client.call("hubDownloadCancel", { params: { id }, body: { remove_files: removeFiles === true } })
        : client.call(plainActions[action], { params: { id } }),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.hubDownloads }),
  });
}

// The commit that a download of the repo keeps: the commit of the answer, or its revision.
function commitOf(repo: HubRepo): string {
  return repo.commit === "" ? repo.revision : repo.commit;
}

/** Returns the request that downloads a choice of the repo at the commit that the user saw. */
export function downloadRequest(repo: HubRepo, choice: string): HubDownloadRequest {
  return { repo: repo.id, revision: commitOf(repo), choice };
}

/** Reports whether a download of the choice is in the list and has not finished or been cancelled. */
export function inList(list: HubDownloadList | undefined, repo: HubRepo, choice: string): boolean {
  return requestInList(list, downloadRequest(repo, choice));
}

/**
 * Reports whether a download of the request is in the list and has not
 * finished or been cancelled. The repo ID is compared without regard to case.
 */
export function requestInList(list: HubDownloadList | undefined, request: HubDownloadRequest): boolean {
  return (list?.downloads ?? []).some(
    (job) =>
      job.repo.toLowerCase() === request.repo.toLowerCase() &&
      job.commit === request.revision &&
      job.choice === request.choice &&
      job.state !== HubDownloadDone &&
      job.state !== HubDownloadCancelled,
  );
}

// The states that are not over, in the order of the list.
const ACTIVE: readonly HubDownloadState[] = [HubDownloadRunning, HubDownloadQueued, HubDownloadPaused, HubDownloadFailed];

/**
 * Returns the downloads in the order of the list: the one that runs, then
 * the waiting, paused and failed ones in the order they were added, then
 * the finished and cancelled ones, newest first.
 */
export function ordered(downloads: readonly HubDownload[]): HubDownload[] {
  const active = downloads.filter((job) => ACTIVE.includes(job.state));
  active.sort((a, b) => ACTIVE.indexOf(a.state) - ACTIVE.indexOf(b.state));
  const ended = downloads.filter((job) => !ACTIVE.includes(job.state)).reverse();
  return [...active, ...ended];
}

/** The actions that a download in the state offers, in the order of the buttons. */
export function actionsOf(state: HubDownloadState): readonly DownloadAction[] {
  switch (state) {
    case HubDownloadRunning:
    case HubDownloadQueued:
      return ["pause", "cancel"];
    case HubDownloadPaused:
      return ["resume", "cancel"];
    case HubDownloadFailed:
      return ["retry", "cancel"];
    case HubDownloadCancelled:
      return ["retry"];
    default:
      return [];
  }
}

/** Returns the key of the label of an action button. */
export function actionKey(action: DownloadAction): StringKey {
  switch (action) {
    case "pause":
      return "action.pause";
    case "resume":
      return "action.resume";
    case "retry":
      return "action.retry";
    default:
      return "action.cancelDownload";
  }
}

/** Returns the key of the accessible name of an action button: the action and the download's name. */
export function actionNamedKey(action: DownloadAction): StringKey {
  switch (action) {
    case "pause":
      return "downloads.action.pause.named";
    case "resume":
      return "downloads.action.resume.named";
    case "retry":
      return "downloads.action.retry.named";
    default:
      return "downloads.action.cancel.named";
  }
}

/** Returns the name of a download as the list shows it: "owner/name, Q4_K_M". */
export function nameOf(t: Translate, job: HubDownload): string {
  return t("downloads.name", {
    repo: job.repo,
    choice: job.kind === HubChoiceCheckpoint ? t("discover.choice.checkpoint") : job.label,
  });
}

/** Returns the key of the name of a state. */
export function stateKey(state: HubDownloadState): StringKey {
  switch (state) {
    case HubDownloadQueued:
      return "downloads.state.queued";
    case HubDownloadRunning:
      return "downloads.state.running";
    case HubDownloadPaused:
      return "downloads.state.paused";
    case HubDownloadDone:
      return "downloads.state.done";
    case HubDownloadFailed:
      return "downloads.state.failed";
    default:
      return "downloads.state.cancelled";
  }
}

/** Returns the tone of the badge of a state. The text carries the meaning. */
export function stateTone(state: HubDownloadState): Tone {
  switch (state) {
    case HubDownloadRunning:
      return "info";
    case HubDownloadDone:
      return "good";
    case HubDownloadFailed:
      return "failure";
    case HubDownloadPaused:
      return "caution";
    default:
      return "neutral";
  }
}

/** Returns the progress of a download: "1 GB of 4 GB (25%)". */
export function progressText(t: Translate, job: HubDownload): string {
  const done = sizeText(t, job.done_bytes);
  const total = sizeText(t, job.total_bytes);
  if (done === null || total === null) {
    return t("reading.none");
  }
  const fraction = job.total_bytes > 0 ? job.done_bytes / job.total_bytes : 1;
  return t("downloads.progress", { done, total, percent: formatPercent(fraction) });
}

/** Returns the speed of a download that runs: "10 MB/s". Empty while it does not run or has no speed yet. */
export function speedText(t: Translate, job: HubDownload): string {
  if (job.state !== HubDownloadRunning || !(job.bytes_per_second > 0)) {
    return "";
  }
  const size = sizeText(t, job.bytes_per_second);
  return size === null ? "" : t("downloads.speed", { size });
}

/** Returns the time left of a download that runs, from its speed. Empty when it cannot be known. */
export function timeLeftText(t: Translate, job: HubDownload): string {
  if (job.state !== HubDownloadRunning || !(job.bytes_per_second > 0)) {
    return "";
  }
  const seconds = Math.max(0, job.total_bytes - job.done_bytes) / job.bytes_per_second;
  if (!Number.isFinite(seconds)) {
    return "";
  }
  if (seconds < 60) {
    return t("downloads.left.underMinute");
  }
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) {
    return t("downloads.left.minutes", { minutes: formatAmount(minutes) });
  }
  return t("downloads.left.hours", { hours: formatAmount(Math.floor(minutes / 60)), minutes: formatAmount(minutes % 60) });
}
