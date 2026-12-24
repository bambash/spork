// The Prep section of the Models page as code: the overview, the plan, the
// start and the cancel of a job, the event stream that keeps the jobs
// current, and the pure helpers that turn the wire values into text.

import { useMutation, useQuery, useQueryClient, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";

import { useApiClient, useSessionState, useTopic } from "../../../api/provider";
import { queryKeys } from "../../../api/queries";
import { ApiError, UnexpectedAnswerError } from "../../../api/errors";
import {
  CodePrepConverterMissing,
  CodePrepJobEnded,
  CodePrepJobNotFound,
  CodePrepJobRunning,
  CodePrepModelLoaded,
  CodePrepNameReserved,
  CodePrepNoEngine,
  CodePrepNoHardLink,
  CodePrepNoModelsFolder,
  CodePrepNoSpace,
  CodePrepOutputExists,
  CodePrepRAMLow,
  CodePrepRecipeNotFound,
  CodePrepRecipeNotForSource,
  CodePrepSourceDraftHeadUnused,
  CodePrepSourceFileMissing,
  CodePrepSourceNotFound,
  CodePrepSourceNotNVFP4,
  CodePrepSourcePreprocessorInvalid,
  CodePrepSourceShapeUnsupported,
  CodePrepSourceUnreadable,
  CodePrepSourceVisionMissing,
  CodePrepSourceVisionTensor,
  CodePrepSourceVisionUnsupported,
  PrepFailureConverter,
  PrepFailureConverterDownload,
  PrepFailureConverterMissing,
  PrepFailureConverterVerify,
  PrepFailureInternal,
  PrepFailureOutputExists,
  PrepFailurePublish,
  PrepFailureVerify,
  PrepFoundGGUF,
  PrepFoundNone,
  PrepFoundOther,
  PrepJobCancelled,
  PrepJobDone,
  PrepJobFailed,
  PrepJobInterrupted,
  PrepJobRunning,
  PrepNeedNumberedShards,
  PrepNeedNVFP4ModelOptMixed,
  PrepNoticeConverterDownload,
  PrepNoticeNoDrafter,
  PrepNoticeRAMFloorUnmeasured,
  PrepNoticeRAMUnknown,
  PrepNoticeSpaceUnknown,
  PrepNoticeUnmeasuredRecipe,
  PrepPhaseConvert,
  PrepPhaseConverter,
  PrepPhasePreflight,
  PrepPhasePublish,
  PrepPhaseVerify,
  PrepTensorMissing,
  PrepTensorShape,
  PrepTensorType,
  PrepWarningSlowerPack,
  TopicPrepJob,
  TopicPrepJobFinished,
  type PrepBlocker,
  type PrepJob,
  type PrepOverview,
  type PrepPlan,
  type PrepRequest,
  type PrepRecipe,
  type PrepSource,
} from "../../../api/types.gen";
import type { StringKey, Translate } from "../../../strings";
import { messageOf } from "../../serve/Serve";
import { sizeText, wholePercent } from "../../../ui/format";

/** The key of the overview in the query cache. */
export const PREP_KEY = ["prep"];

/** Reads GET /api/v1/prep while signed in. The job events keep its jobs current. */
export function usePrep(): UseQueryResult<PrepOverview> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: PREP_KEY,
    queryFn: ({ signal }) => client.request<PrepOverview>("GET", "/prep", { signal }),
    enabled: state.kind === "signedIn",
    // No event says that another copy became the default, so each visit reads again.
    refetchOnMount: "always",
  });
}

/** POST /api/v1/prep/plan. It changes nothing: it says what a start would do and what blocks it. */
export function usePrepPlan(): UseMutationResult<PrepPlan, unknown, PrepRequest> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationKey: ["prep.plan"],
    mutationFn: (body: PrepRequest) => client.request<PrepPlan>("POST", "/prep/plan", { body }),
    onSuccess: (plan) => {
      // The default copy changed after the page read the overview.
      if (plan.blockers.some((blocker) => blocker.code === CodePrepConverterMissing)) {
        void queryClient.invalidateQueries({ queryKey: PREP_KEY });
      }
    },
  });
}

/** POST /api/v1/prep/jobs. The overview is read again when the start ends. */
export function useStartPrep(): UseMutationResult<PrepJob, unknown, PrepRequest> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: PrepRequest) => client.request<PrepJob>("POST", "/prep/jobs", { body }),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: PREP_KEY });
    },
  });
}

/** POST /api/v1/prep/jobs/{id}/cancel. The overview is read again when the cancel ends. */
export function useCancelPrep(): UseMutationResult<PrepJob, unknown, string> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (jobId: string) =>
      client.request<PrepJob>("POST", `/prep/jobs/${encodeURIComponent(jobId)}/cancel`),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: PREP_KEY });
    },
  });
}

/** Returns the overview with a job put in place: a job that the list holds is replaced, and a new one comes first. */
export function withJob(overview: PrepOverview, job: PrepJob): PrepOverview {
  const known = overview.jobs.some((entry) => entry.id === job.id);
  const jobs = known
    ? overview.jobs.map((entry) => (entry.id === job.id ? job : entry))
    : [job, ...overview.jobs];
  return { ...overview, jobs };
}

/**
 * Keeps the overview current from the event stream: a job event puts the job
 * in place, and the event of a finished job reads the models and the storage
 * again, because the pack is in the library now.
 */
export function usePrepTopics(): void {
  const queryClient = useQueryClient();
  useTopic(TopicPrepJob, (event) => {
    const job = event.data as PrepJob;
    queryClient.setQueryData<PrepOverview>(PREP_KEY, (old) => (old === undefined ? old : withJob(old, job)));
  });
  useTopic(TopicPrepJobFinished, (event) => {
    const job = event.data as PrepJob;
    queryClient.setQueryData<PrepOverview>(PREP_KEY, (old) => (old === undefined ? old : withJob(old, job)));
    void queryClient.invalidateQueries({ queryKey: PREP_KEY });
    void queryClient.invalidateQueries({ queryKey: queryKeys.models });
    void queryClient.invalidateQueries({ queryKey: queryKeys.libraryStorage });
  });
}

/** Reports whether the daemon has no prep service: the route is missing, or the service is not available. */
export function isPrepMissing(error: unknown): boolean {
  if (error instanceof UnexpectedAnswerError) {
    return error.status === 404;
  }
  if (!(error instanceof ApiError)) {
    return false;
  }
  if (error.status === 503 && error.code === "not_available") {
    return true;
  }
  return error.status === 404 && !error.code.startsWith("prep_");
}

/** The key of the label of a recipe. A recipe that this workbench has no label for gets the general one. */
export function recipeKey(id: string): StringKey {
  switch (id) {
    case "gguf-deepseek41":
      return "prep.recipe.gguf-deepseek41";
    case "gguf-glm5next":
      return "prep.recipe.gguf-glm5next";
    case "checkpoint-qwen4moe":
      return "prep.recipe.checkpoint-qwen4moe";
    case "checkpoint-deepseek41":
      return "prep.recipe.checkpoint-deepseek41";
    case "checkpoint-qwen35":
      return "prep.recipe.checkpoint-qwen35";
    case "checkpoint-museglimmer":
      return "prep.recipe.checkpoint-museglimmer";
    default:
      return "prep.recipe.unknown";
  }
}

/** The text of a recipe in a list: its label, and a mark when the code does not test it on the reference machine. */
export function recipeLabel(t: Translate, id: string, recipes: readonly PrepRecipe[]): string {
  const label = t(recipeKey(id), { id });
  const recipe = recipes.find((entry) => entry.id === id);
  return recipe !== undefined && !recipe.measured ? `${label} (${t("prep.recipe.untested")})` : label;
}

/** The sources that a recipe covers. A source without a recipe is not offered. */
export function sourcesWithRecipes(overview: PrepOverview): PrepSource[] {
  return overview.sources.filter((source) => source.recipes.length > 0);
}

/** The Basalt versions that the recipes support, each one once, in the order of the daemon. */
export function recipeVersions(overview: PrepOverview): string[] {
  return [...new Set(overview.recipes.flatMap((recipe) => recipe.engine_versions))];
}

/** Reports whether the default copy of Basalt has a version that no recipe supports. */
export function versionWithoutRecipe(overview: PrepOverview): boolean {
  const { version } = overview.engine;
  const versions = recipeVersions(overview);
  return version !== "" && versions.length > 0 && !versions.includes(version);
}

/** Returns the text of a value of a blocker's detail: a string as it is, a number as digits, and "not known" for the rest. */
function detailText(t: Translate, value: unknown): string {
  if (typeof value === "string") {
    return value;
  }
  if (typeof value === "number" && Number.isFinite(value)) {
    return String(value);
  }
  return t("prep.plan.unknown");
}

/** Returns a size of a blocker's detail with its unit, or "not known" when the value is not a count of bytes. */
function detailSize(t: Translate, value: unknown): string {
  return sizeText(t, typeof value === "number" ? value : undefined) ?? t("prep.plan.unknown");
}

/** The key of the second sentence of a refusal for a source that is not NVFP4, or null for a value that this workbench does not know. */
export function foundKey(found: unknown): StringKey | null {
  switch (found) {
    case PrepFoundGGUF:
      return "prep.source.found.gguf";
    case PrepFoundNone:
      return "prep.source.found.none";
    case PrepFoundOther:
      return "prep.source.found.other";
    default:
      return null;
  }
}

/**
 * Returns the text that says why a start is refused, from the code of a
 * blocker and its detail. A code that this workbench does not know, from a
 * newer daemon, gets the general text.
 */
export function blockerText(
  t: Translate,
  blocker: Pick<PrepBlocker, "code" | "detail">,
  recipeID = "",
): string {
  const detail = blocker.detail;
  switch (blocker.code) {
    case CodePrepNoEngine:
      return t("prep.blocker.prep_no_engine");
    case CodePrepRecipeNotFound:
      return t("prep.blocker.prep_recipe_not_found");
    case CodePrepSourceNotFound:
      return t("prep.blocker.prep_source_not_found");
    case CodePrepRecipeNotForSource:
      return t("prep.blocker.prep_recipe_not_for_source");
    case CodePrepConverterMissing:
      return t("prep.blocker.prep_converter_missing", { version: detailText(t, detail["version"]) });
    case CodePrepJobRunning:
      return t("prep.blocker.prep_job_running");
    case CodePrepJobNotFound:
      return t("prep.blocker.prep_job_not_found");
    case CodePrepJobEnded:
      return t("prep.blocker.prep_job_ended");
    case CodePrepNoModelsFolder:
      return t("prep.blocker.prep_no_models_folder");
    case CodePrepOutputExists:
      return t("prep.blocker.prep_output_exists", { name: detailText(t, detail["name"]) });
    case CodePrepModelLoaded:
      return t("prep.blocker.prep_model_loaded");
    case CodePrepRAMLow:
      return t("prep.blocker.prep_ram_low", {
        available: detailSize(t, detail["available_bytes"]),
        need: detailSize(t, detail["need_bytes"]),
      });
    case CodePrepNoSpace:
      return t("prep.blocker.prep_no_space", {
        free: detailSize(t, detail["free_bytes"]),
        need: detailSize(t, detail["need_bytes"]),
      });
    case CodePrepSourceNotNVFP4: {
      const base =
        detail["need"] === PrepNeedNVFP4ModelOptMixed
          ? "prep.blocker.prep_source_not_nvfp4.modelopt"
          : "prep.blocker.prep_source_not_nvfp4.nvfp4";
      const found = foundKey(detail["found"]);
      // A value that this workbench does not know leaves out the second sentence.
      return found === null ? t(base, { found: "" }).trim() : t(base, { found: t(found) });
    }
    case CodePrepSourceShapeUnsupported:
      // The text names the size that works for the recipe. Other recipes get the general text.
      return recipeID === "checkpoint-qwen35"
        ? t("prep.blocker.prep_source_shape_unsupported.qwen35")
        : t("prep.blocker.prep_source_shape_unsupported");
    case CodePrepSourceFileMissing: {
      // The numbered shards come first. Only preprocessor_config.json gets the sentence that
      // says what the file is for. Another file keeps the short sentence.
      if (detail["need"] === PrepNeedNumberedShards) {
        return t("prep.blocker.prep_source_file_missing.shards");
      }
      const file = detailText(t, detail["file"]);
      return file === "preprocessor_config.json"
        ? t("prep.blocker.prep_source_file_missing.required", { file })
        : t("prep.blocker.prep_source_file_missing.file", { file });
    }
    case CodePrepSourceDraftHeadUnused:
      return t("prep.blocker.prep_source_draft_head_unused", { file: detailText(t, detail["file"]) });
    case CodePrepSourceVisionMissing:
      return t("prep.blocker.prep_source_vision_missing");
    case CodePrepSourceVisionUnsupported:
      return t("prep.blocker.prep_source_vision_unsupported", { key: detailText(t, detail["key"]) });
    case CodePrepSourcePreprocessorInvalid: {
      const file = detailText(t, detail["file"]);
      // An empty key says that the file is not a JSON object.
      return detail["key"] === ""
        ? t("prep.blocker.prep_source_preprocessor_invalid.json", { file })
        : t("prep.blocker.prep_source_preprocessor_invalid.key", { file, key: detailText(t, detail["key"]) });
    }
    case CodePrepSourceVisionTensor: {
      // The problem picks the sentence. A problem that this workbench does not know gets the general text.
      const tensor = detailText(t, detail["tensor"]);
      const file = detailText(t, detail["file"]);
      switch (detail["problem"]) {
        case PrepTensorMissing:
          return t("prep.blocker.prep_source_vision_tensor.missing", { tensor });
        case PrepTensorType:
          return t("prep.blocker.prep_source_vision_tensor.type", { tensor, file });
        case PrepTensorShape:
          return t("prep.blocker.prep_source_vision_tensor.shape", { tensor, file });
        default:
          return t("prep.blocker.prep_source_vision_tensor", { tensor });
      }
    }
    case CodePrepSourceUnreadable:
      return t("prep.blocker.prep_source_unreadable", { file: detailText(t, detail["file"]) });
    case CodePrepNameReserved:
      return t("prep.blocker.prep_name_reserved", { name: detailText(t, detail["name"]) });
    case CodePrepNoHardLink:
      return t("prep.blocker.prep_no_hard_link");
    default:
      return t("prep.blocker.unknown");
  }
}

/** The text of a refused request: the blocker text for a code of prep, and the message of the error for the rest. */
export function refusalText(t: Translate, error: unknown, recipeID = ""): string {
  if (error instanceof ApiError && error.code.startsWith("prep_")) {
    return blockerText(t, { code: error.code, detail: error.detail }, recipeID);
  }
  return messageOf(t, error);
}

/** The key of the title of a notice of a plan, or null for a notice this workbench does not show. */
export function noticeKey(code: string): StringKey | null {
  switch (code) {
    case PrepNoticeNoDrafter:
      return "prep.notice.noDrafter";
    case PrepNoticeUnmeasuredRecipe:
      return "prep.notice.unmeasured";
    case PrepNoticeConverterDownload:
      return "prep.notice.converterDownload";
    case PrepNoticeRAMUnknown:
      return "prep.notice.ramUnknown";
    case PrepNoticeRAMFloorUnmeasured:
      return "prep.notice.ramFloorUnmeasured";
    case PrepNoticeSpaceUnknown:
      return "prep.notice.spaceUnknown";
    default:
      return null;
  }
}

/**
 * The key of the text of a failed job, by its code. A converter failure with a
 * line gets the text that points at the line. A code that this workbench does
 * not know gets the general text.
 */
export function failureKey(code: string, message = ""): StringKey {
  switch (code) {
    case PrepFailureConverter:
      return message !== "" ? "prep.job.failure.converter_failed.reason" : "prep.job.failure.converter_failed";
    case PrepFailureVerify:
      return "prep.job.failure.verify_failed";
    case PrepFailureConverterDownload:
      return "prep.job.failure.converter_download_failed";
    case PrepFailureConverterVerify:
      return "prep.job.failure.converter_verify_failed";
    case PrepFailureConverterMissing:
      return "prep.job.failure.converter_missing";
    case PrepFailurePublish:
      return "prep.job.failure.publish_failed";
    case PrepFailureOutputExists:
      return "prep.job.failure.output_exists";
    case CodePrepModelLoaded:
      return "prep.job.failure.model_loaded";
    case PrepFailureInternal:
      return "prep.job.failure.internal_error";
    default:
      return "prep.job.failure.unknown";
  }
}

/** The key of the label of a phase, or null for a phase that this workbench does not know. */
export function phaseKey(phase: string): StringKey | null {
  switch (phase) {
    case PrepPhasePreflight:
      return "prep.job.phase.preflight";
    case PrepPhaseConverter:
      return "prep.job.phase.converter";
    case PrepPhaseConvert:
      return "prep.job.phase.convert";
    case PrepPhaseVerify:
      return "prep.job.phase.verify";
    case PrepPhasePublish:
      return "prep.job.phase.publish";
    default:
      return null;
  }
}

/** The phases in the order that a job runs them. */
export const PHASES: readonly string[] = [
  PrepPhasePreflight,
  PrepPhaseConverter,
  PrepPhaseConvert,
  PrepPhaseVerify,
  PrepPhasePublish,
];

/** The key of the word for the state of a job in the history. */
export function stateKey(state: string): StringKey {
  switch (state) {
    case PrepJobRunning:
      return "prep.state.running";
    case PrepJobDone:
      return "prep.state.done";
    case PrepJobCancelled:
      return "prep.state.cancelled";
    case PrepJobInterrupted:
      return "prep.state.interrupted";
    case PrepJobFailed:
      return "prep.state.failed";
    default:
      return "prep.state.unknown";
  }
}

/**
 * Returns the percent of a job that is done, from 0 to 100. A job without a
 * total shows 0. A job that runs shows at most 99, so it never reads as
 * finished before it is. A done job shows 100.
 */
export function progressPercent(job: PrepJob): number {
  if (job.state === PrepJobDone) {
    return 100;
  }
  if (job.state !== PrepJobRunning || !(job.total_bytes > 0)) {
    return 0;
  }
  return Math.min(99, wholePercent(job.done_bytes / job.total_bytes));
}

/**
 * Returns a time in words: "About 1 min", "About 1 h 2 min". It rounds up to
 * whole minutes, so a job that needs a moment still shows one minute. It
 * returns null for a time that cannot be right.
 */
export function durationText(t: Translate, seconds: number | null): string | null {
  if (seconds === null || !Number.isFinite(seconds) || seconds < 0) {
    return null;
  }
  const minutes = Math.max(1, Math.ceil(seconds / 60));
  if (minutes < 60) {
    return t("prep.duration.minutes", { minutes });
  }
  return t("prep.duration.hours", { hours: Math.floor(minutes / 60), minutes: minutes % 60 });
}

/** Joins a command line for the reader: an argument with a space gets quotes. Nothing here is run. */
export function commandText(argv: readonly string[]): string {
  return argv.map((arg) => (/\s/.test(arg) ? `"${arg}"` : arg)).join(" ");
}

/**
 * Returns the bytes done that a running job shows. The total is an estimate,
 * so the done bytes never show more than the total.
 */
export function shownDoneBytes(job: PrepJob): number {
  return job.total_bytes > 0 ? Math.min(job.done_bytes, job.total_bytes) : job.done_bytes;
}

/** The earliest start that the clock trusts: a zero time from the daemon is before it. */
const EARLIEST_START = Date.UTC(2000, 0, 1);

/**
 * Returns the time since a job started as m:ss, or h:mm:ss from one hour on.
 * It returns null for a start time that cannot be read, and for one before the
 * year 2000, such as a zero time from the daemon. A moment before the start
 * shows 0:00.
 */
export function elapsedText(startedAt: string, now: number): string | null {
  const started = Date.parse(startedAt);
  if (!Number.isFinite(started) || started < EARLIEST_START) {
    return null;
  }
  const total = Math.max(0, Math.floor((now - started) / 1000));
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const seconds = String(total % 60).padStart(2, "0");
  if (hours > 0) {
    return `${hours}:${String(minutes).padStart(2, "0")}:${seconds}`;
  }
  return `${minutes}:${seconds}`;
}

/** Returns the job that runs now, or null. */
export function runningJob(jobs: readonly PrepJob[]): PrepJob | null {
  return jobs.find((job) => job.state === PrepJobRunning) ?? null;
}

/** Returns the job that ended last, or null. The list comes newest first. */
export function lastEndedJob(jobs: readonly PrepJob[]): PrepJob | null {
  return jobs.find((job) => job.state !== PrepJobRunning) ?? null;
}

/** Returns the pack size of a job for the history, or null while it is not known. */
export function jobSizeText(t: Translate, job: PrepJob): string | null {
  return job.pack_bytes > 0 ? sizeText(t, job.pack_bytes) : null;
}

/** The warnings of a job that this workbench shows, as keys. A warning that it does not know gets the general text. */
export function warningKeys(warnings: readonly string[]): StringKey[] {
  return warnings.map((warning) =>
    warning === PrepWarningSlowerPack ? "prep.notice.noDrafter" : "prep.job.warning.unknown",
  );
}

/**
 * Reports whether a job ended at or after a moment, such as the time the page
 * opened. A result that ended before the page opened is shown without an
 * announcement; one that ended while the page was open is announced.
 */
export function endedAfter(job: PrepJob, moment: number): boolean {
  if (job.ended_at === null) {
    return false;
  }
  const time = Date.parse(job.ended_at);
  return Number.isFinite(time) && time >= moment;
}

/** The text of the phase that a running job is in, or the title when the phase is not known. */
export function currentPhaseText(t: Translate, job: PrepJob): string {
  const key = phaseKey(job.phase);
  return key === null ? t("prep.job.title", { source: job.source_title }) : t("prep.job.current", { phase: t(key) });
}
