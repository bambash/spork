// A stand-in for the daemon in tests: the routes that the workbench uses
// today, with sessions, login codes, the session proof, the event stream,
// the fleet (models, instances and the unload rules), the vitals, the chat
// route, the doctor, the usage, the bench, the Hub and the catalog. It answers as internal/api does,
// and it can act as a daemon that is gone or as another program on the port.
// The fleet and the chat answer with the fake engine: their values are invented.

import { accessKey, base64url, fromBase64url, sessionDigest, sessionId, sessionKey, signProof } from "../api/proof";
import {
  EngineInstallRunning,
  InstanceQueued,
  ModelKindDraft,
  RecipesMax,
  InstanceStopWhileParameter,
  ContextSourceModel,
  FactSourceDefault,
  FactSourceDetected,
  FactSourceNone,
  FactSourceOwner,
  NotifyChangeRaised,
  ProposalNoRule,
  ProposalProposed,
  SettingSourceDefaultContext,
  SettingSourceSaved,
  TopicFleetInstance,
  TopicFleetPolicy,
  TopicNotification,
  TopicVitals,
  UsageFromParameter,
  UsageToParameter,
  type BenchReport,
  type BenchRun,
  type BenchSample,
  type BenchSummary,
  type Catalog,
  type ChatChunk,
  type Engine,
  type EngineInstall,
  type EngineReleases,
  type FitAnswer,
  type FitListResponse,
  type FleetPolicy,
  type EngineFolders,
  type GatewaySettings,
  type HubCard,
  type HubDownload,
  type HubRepo,
  type HubRepoSummary,
  type Instance,
  type LibraryNotes,
  type LibraryStorage,
  type Meta,
  type Model,
  type ModelDeleteDownload,
  type ModelDeleteModel,
  type ModelDeletePreview,
  type ModelDeleteResult,
  type ModelFacts,
  type ModelFactsRequest,
  type ModelFolders,
  type ModelSettingsResponse,
  type NotificationEntry,
  type SetupState,
  type UsageHour,
  type UsageRequest,
  type Vitals,
} from "../api/types.gen";
import type { ControlSettings, DoctorFinding, DoctorFix, DoctorReport, UpdateSettings } from "../api/types.gen";
import type { Integration, IntegrationList, IntegrationTestResult } from "../api/types.gen";
import type { MachineProfile } from "../api/types.gen";
import type { GatewayKeyList, PrepOverview } from "../api/types.gen";
import {
  EngineRepoAccepted,
  EngineRepoNotAccepted,
  EngineRepoVerified,
  EngineReleaseBlockedNotAccepted,
  type EngineRepository,
} from "../api/types.gen";
import { markSecret } from "./fetchLog";

/** The repository settings of the three engines, as a daemon with no setting saved answers them. The channels are those of Windows on Arm, where Spork installs all three. Invented values. */
export function fakeEngineRepositories(): Record<string, EngineRepository> {
  const entry = (engine: string, name: string, trust: string, hasChannel: boolean): EngineRepository => ({
    channels: [],
    engine,
    saved: "",
    default: name,
    effective: name,
    url: "",
    trust,
    has_channel: hasChannel,
    problem: "",
    can_change: true,
  });
  return {
    basalt: entry("basalt", "example/basalt", EngineRepoVerified, true),
    llamacpp: entry("llamacpp", "example/llama.cpp", EngineRepoNotAccepted, true),
    vllm: entry("vllm", "example/vllm", EngineRepoNotAccepted, true),
  };
}

/** One integration of the fake daemon. Invented values. */
export function fakeIntegration(overrides: Partial<Integration> = {}): Integration {
  return {
    id: "claude-code",
    title: "Claude Code",
    state: "ready",
    reason: "",
    file: { path: "/home/example/.claude/settings.json", exists: true, format: "json" },
    docs_url: "https://code.claude.com/docs/en/env-vars",
    docs_checked: "2026-12-19",
    snippet: '{\n  "env": {\n    "ANTHROPIC_AUTH_TOKEN": "<your Spork API key>"\n  }\n}\n',
    key_in_file: true,
    key_variable: "",
    launch_command: "",
    key_name: "",
    backup: "",
    applied_at: null,
    ...overrides,
  };
}

/** The diff that a preview of the fake daemon shows. The key is masked. */
export const FAKE_DIFF =
  '--- /home/example/.claude/settings.json\n+++ /home/example/.claude/settings.json\n@@ -1,3 +1,4 @@\n {\n   "theme": "dark",\n+  "env": { "ANTHROPIC_AUTH_TOKEN": "spork_********" }\n }\n';

/** The list of the fake integrations: Claude Code, and a tool that is not installed. Invented values. */
export function fakeIntegrationList(): IntegrationList {
  return {
    integrations: [
      fakeIntegration(),
      fakeIntegration({
        id: "example-tool",
        title: "Example Tool",
        state: "not_found",
        reason: "Spork did not find Example Tool on this machine. Install it, or copy the settings below by hand.",
        key_in_file: false,
        key_variable: "SPORK_API_KEY",
      }),
    ],
    gateway_url: "http://127.0.0.1:7775",
    read_only: false,
  };
}

/** The gateway settings of the fake daemon: it listens on the loopback address. Invented values. */
export function fakeGatewaySettings(overrides: Partial<GatewaySettings> = {}): GatewaySettings {
  return {
    host: "127.0.0.1", port: 7777, lan: false, bound_addr: "127.0.0.1:7777",
    client_urls: ["http://127.0.0.1:7777/v1"], on_demand_engines: [], on_demand_choices: [],
    ...overrides,
  };
}

/** One notification of the fake daemon: a load that failed. Invented values. */
export function fakeNotification(overrides: Partial<NotificationEntry> = {}): NotificationEntry {
  return {
    id: "n-1a2b3c4d",
    kind: "load_failed",
    severity: "problem",
    params: { model_name: "Mirepoix 9B", class: "out_of_memory" },
    created_at: "2026-01-01T00:00:00Z",
    read: false,
    target: "serve",
    action: "",
    ...overrides,
  };
}

/** The host that the fake daemon proves for, as the Host header of a build would be. */
export const FAKE_HOST = "127.0.0.1:7776";

/** Invented fingerprints in the form that Spork shows: upper-case pairs joined by colons. */
const fakeFingerprint = Array(32).fill("AA").join(":");
const fakeAuthorityFingerprint = Array(32).fill("BB").join(":");

/** The meta of the fake daemon. Invented values. */
export const fakeMeta: Meta = {
  version: "0.9.0",
  commit: "",
  demo: true,
  control_port: 7776,
  gateway_port: 7777,
  home: "/home/sample/.spork",
  features: ["daemon", "events"],
  network_urls: [],
  certificate_fingerprint: fakeAuthorityFingerprint,
  spork_update: null,
};

/** How the fake daemon behaves. A test changes it at any time. */
export type FakeMode =
  /** It answers as Spork. */
  | "spork"
  /** Nothing listens: every request fails without an answer. */
  | "down"
  /** Another program answers the ping with a proof that does not fit. */
  | "impostor"
  /** Another program answers with a page that is not JSON. */
  | "html"
  /** Spork answers over HTTPS only: every request over plain HTTP from another machine gets https_required. */
  | "plainHttp";

function json(status: number, value: unknown): Response {
  return new Response(JSON.stringify(value), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function error(status: number, code: string, message: string, detail: Record<string, unknown> = {}): Response {
  const response = json(status, { error: { code, message, detail } });
  if (status === 401) {
    response.headers.set("WWW-Authenticate", "Bearer");
  }
  return response;
}

// The parsed JSON of a request body. A body that is not JSON reads as empty.
function parseBody(body: BodyInit | null | undefined): Record<string, unknown> {
  try {
    const value: unknown = JSON.parse(typeof body === "string" ? body : "{}");
    return typeof value === "object" && value !== null ? (value as Record<string, unknown>) : {};
  } catch {
    return {};
  }
}

// The name of a recipe, by the rule of internal/modelname.
const RECIPE_NAME = /^[a-z0-9](?:[a-z0-9.-]{0,30}[a-z0-9])?$/;

function randomText(): string {
  return base64url(globalThis.crypto.getRandomValues(new Uint8Array(32)));
}

/** The demo model of the fake daemon. Invented values. */
export const fakeModel: Model = {
  id: "demo-chat", name: "Demo Chat 1B", engine: "fake", format: "gguf",
  size_bytes: 734_003_200, context_length: 8192, vision: false, demo: true, path: "",
};

/** The context that a start gets when its settings name none: the value of the default context in effective, or 0. */
function contextDefaultOf(effective: ModelSettingsResponse["effective"]): number {
  const full = effective.find((entry) => entry.source === SettingSourceDefaultContext);
  return full !== undefined && typeof full.value === "number" ? full.value : 0;
}

/** The launch settings of the demo model: one setting of each type. Invented values. */
export const fakeModelSettings: ModelSettingsResponse = {
  model: "demo-chat", engine: "fake", engine_name: "Fake engine", context_length: 262_144, context_key: "context",
  context_default: contextDefaultOf([{ key: "context", value: 262_144, source: SettingSourceDefaultContext }]),
  saved: {}, saved_problems: [],
  effective: [{ key: "context", value: 262_144, source: SettingSourceDefaultContext }],
  proposal: { status: ProposalNoRule, reason: "", ignored: false, applies: false, values: [] },
  settings: [
    { key: "context", label: "Context", help: "The context length.", type: "int", group: "simple", unit: "tokens",
      min: 256, max: 1_048_576, choices: [], default: 8192 },
    { key: "load-time", label: "Load time", help: "How long the pretend load takes.", type: "float", group: "simple",
      unit: "s", min: 0, max: 3600, choices: [], default: 2 },
    { key: "warm-start", label: "Warm start", help: "Starts with a warm cache.", type: "bool", group: "simple",
      unit: "", min: null, max: null, choices: [], default: null },
    { key: "fail", label: "Fail", help: "The failure to inject.", type: "choice", group: "advanced", unit: "",
      min: null, max: null, choices: ["none", "load", "crash"], default: "none" },
    { key: "chat-template", label: "Chat template", help: "The name of a chat template.", type: "string",
      group: "advanced", unit: "", min: null, max: null, choices: [], default: null },
  ],
};

/** What the model list states about the demo model: the context of the model file and the default reply. Invented values. */
export const fakeModelFacts: ModelFacts = {
  model: "demo-chat", context_length: 262_144, context_source: ContextSourceModel,
  max_output_tokens: 32_768, max_output_source: FactSourceDefault, max_output_default: 32_768,
  vision: false, vision_source: FactSourceDetected, vision_detected: false,
  reasoning: null, reasoning_source: FactSourceNone, reasoning_levels: [],
  owner: { max_output_tokens: null, vision: null, reasoning: null, reasoning_levels: [] },
};

/** The facts with what the owner set, and the stated values that follow from it, as the daemon gives them. */
function factsWithOwner(facts: ModelFacts, owner: ModelFactsRequest): ModelFacts {
  let maxSource = FactSourceNone;
  if (owner.max_output_tokens !== null) {
    maxSource = FactSourceOwner;
  } else if (facts.max_output_default > 0) {
    maxSource = FactSourceDefault;
  }
  return {
    ...facts,
    owner,
    request_name: owner.alias ?? facts.model,
    max_output_tokens: owner.max_output_tokens ?? facts.max_output_default,
    max_output_source: maxSource,
    vision: owner.vision ?? facts.vision_detected,
    vision_source: owner.vision === null ? FactSourceDetected : FactSourceOwner,
    reasoning: owner.reasoning,
    reasoning_source: owner.reasoning === null ? FactSourceNone : FactSourceOwner,
    reasoning_levels: owner.reasoning_levels,
  };
}

/** The engine of the fake daemon: the fake engine with its built-in copy. Invented values. */
export const fakeEngine: Engine = {
  id: "fake", name: "Fake engine", formats: ["fake"], state: "working",
  folder: "/opt/sample/spork", program: "/opt/sample/spork/spork", version: "0.9.0", problem: "",
  installations: [],
};

/** Returns an instance of the fake daemon in the given state. Invented values. */
export function fakeInstance(overrides: Partial<Instance> = {}): Instance {
  return {
    id: "i-test0001", engine: "fake", engine_name: "Fake engine", engine_version: "", model: "demo-chat",
    model_name: "Demo Chat 1B", served_name: "demo-chat", state: "starting", progress: null,
    detail: "", port: 41001, pid: 4242, started_at: "2026-01-01T00:00:00Z", ready_at: null,
    stopped_at: null, load_seconds: null, ready_timeout_seconds: 300, context_length: 8192,
    thinking_switch: false, reports_prompt_progress: false,
    failure: null, settings: {}, setting_sources: {}, left_out: [], command_line: "", last_used_at: null,
    stop_reason: "", start_reason: "", in_flight: 0, gpu_memory_bytes: null, ram_bytes: null,
    ...overrides,
  };
}

const GIB = 2 ** 30;

/** Returns one vitals sample of the fake daemon. Invented values. */
export function fakeVitals(overrides: Partial<Vitals> = {}): Vitals {
  return {
    at: "2026-01-01T00:10:00Z",
    gpu: {
      name: "Sample GPU",
      utilization_percent: 37,
      memory_used_bytes: 12 * GIB,
      memory_total_bytes: 64 * GIB,
      temperature_celsius: 54,
      power_watts: 41.5,
    },
    memory: {
      available_bytes: 20 * GIB,
      total_bytes: 32 * GIB,
      commit_charge_bytes: 18 * GIB,
      commit_limit_bytes: 40 * GIB,
    },
    cpu_use_percent: 22,
    disks: [{ role: "home", free_bytes: 300 * GIB, total_bytes: 1024 * GIB }],
    power: { source: "ac", battery_percent: 80 },
    ...overrides,
  };
}

/** Returns one request of the request log. Invented values. */
export function fakeUsageRequest(overrides: Partial<UsageRequest> = {}): UsageRequest {
  return {
    at: "2026-01-01T00:09:00Z", model: "demo-chat", engine: "fake", api: "openai_chat", status: 200, code: "",
    prompt_tokens: 120, cached_tokens: 100, output_tokens: 26, load_wait_seconds: null,
    first_token_seconds: 0.4, total_seconds: 2.4, decode_tokens_per_second: 12.5, key_name: "", key_id: "",
    ...overrides,
  };
}

/** Returns the totals of one model in one hour. Invented values. */
export function fakeUsageHour(overrides: Partial<UsageHour> = {}): UsageHour {
  return {
    hour: "2026-01-01T00:00:00Z", model: "demo-chat", requests: 4, errors: 1, prompt_tokens: 480,
    cached_tokens: 240, output_tokens: 120, seconds: 9.6, uncounted_requests: 0, decode_requests: 2,
    decode_tokens: 98, decode_seconds: 2.45, ...overrides,
  };
}

/** A search result of the fake Hub. Invented values. */
export const fakeHubResult: HubRepoSummary = {
  id: "mapleworks/heron-7b-gguf", formats: ["gguf"], task: "text-generation", downloads: 12_345, likes: 67,
};

const fakeProjector = { path: "mmproj-F16.gguf", size_bytes: 629_145_600, sha256: "c".repeat(64), role: "projector" } as const;

/** A repo of the fake Hub: one GGUF file, a split set, and a projector. Invented values. */
export const fakeHubRepo: HubRepo = {
  id: "mapleworks/heron-7b-gguf", revision: "main", commit: "0123456789abcdef0123456789abcdef01234567",
  license: "apache-2.0", gated: false, token_present: false, task: "text-generation", downloads: 12_345, likes: 67,
  file_count: 5, skipped_files: 0,
  choices: [
    {
      id: "gguf:heron-7b-Q4_K_M.gguf", kind: "gguf", label: "Q4_K_M", quant: "Q4_K_M",
      size_bytes: 4_402_341_478 + 629_145_600, complete: true,
      files: [
        { path: "heron-7b-Q4_K_M.gguf", size_bytes: 4_402_341_478, sha256: "a".repeat(64), role: "weights" },
        fakeProjector,
      ],
    },
    {
      id: "gguf:Q8_0/heron-7b-Q8_0-00001-of-00002.gguf", kind: "gguf", label: "Q8_0", quant: "Q8_0",
      size_bytes: 2 * 3_758_096_384 + 629_145_600, complete: true,
      files: [
        { path: "Q8_0/heron-7b-Q8_0-00001-of-00002.gguf", size_bytes: 3_758_096_384, sha256: "b".repeat(64), role: "weights" },
        { path: "Q8_0/heron-7b-Q8_0-00002-of-00002.gguf", size_bytes: 3_758_096_384, sha256: "d".repeat(64), role: "weights" },
        fakeProjector,
      ],
    },
  ],
};

/** The model card of the fake Hub. Invented text. */
export const fakeHubCard: HubCard = { present: true, text: "# Heron 7B\n\nA small model for **tests**." };

/** A download of the fake Hub. Invented values. */
export function fakeDownload(overrides: Partial<HubDownload> = {}): HubDownload {
  return {
    id: "d-0a0b0c0d", repo: "mapleworks/heron-7b-gguf", revision: "main", commit: fakeHubRepo.commit,
    choice: "gguf:heron-7b-Q4_K_M.gguf", kind: "gguf", label: "Q4_K_M",
    folder: "/models/main/mapleworks--heron-7b-gguf--Q4_K_M", state: "queued",
    total_bytes: 4_402_341_478 + 629_145_600, done_bytes: 0, bytes_per_second: 0, files: [],
    failure: null, created_at: "2026-01-01T00:00:00Z", ended_at: null, ...overrides,
  };
}

/**
 * The catalog of the fake daemon: one family with a variant that has a
 * download source (the first choice of the fake Hub repo) and a range of
 * speeds, and a variant without a source, with a note and a measurement
 * without an engine version. Invented values. The speeds of the first
 * variant are not in the order of the columns, so a test sees that the page
 * orders them.
 */
export const fakeCatalog: Catalog = {
  schema_version: 1,
  version: 1,
  families: [
    {
      id: "heron-7b",
      name: "Heron 7B",
      good_at: "Short answers to plain questions.",
      good_at_provenance: { field_note: "FN-90", source: "" },
      variants: [
        {
          id: "heron-7b-q4-k-m",
          format: "gguf",
          quant: "Q4_K_M",
          engine: "llamacpp",
          engine_provenance: { field_note: "FN-91", source: "" },
          download: {
            repo: fakeHubRepo.id,
            revision: fakeHubRepo.commit,
            choice: "gguf:heron-7b-Q4_K_M.gguf",
            size_bytes: 4_402_341_478 + 629_145_600,
            provenance: { field_note: "", source: "Test bench notes" },
          },
          memory: null,
          measurements: [
            {
              device: "Testbook 14",
              engine: "llamacpp",
              engine_version: "b1234",
              memory_kind: "unified",
              provenance: { field_note: "", source: "Test bench notes" },
              speeds: [
                { workload: "prompt", tokens_per_second: 1500, tokens_per_second_high: 1800 },
                { workload: "conversation", tokens_per_second: 42.5, tokens_per_second_high: 0 },
                { workload: "structured", tokens_per_second: 80, tokens_per_second_high: 0 },
                { workload: "prose", tokens_per_second: 38, tokens_per_second_high: 0 },
              ],
            },
          ],
          note: "",
          note_provenance: null,
        },
        {
          id: "heron-7b-nvfp4",
          format: "basalt_pack",
          quant: "NVFP4",
          engine: "basalt",
          engine_provenance: { field_note: "FN-91", source: "" },
          download: null,
          memory: null,
          measurements: [
            {
              device: "Testbook 14",
              engine: "basalt",
              engine_version: "",
              memory_kind: "unified",
              provenance: { field_note: "FN-92", source: "" },
              speeds: [
                { workload: "conversation", tokens_per_second: 61, tokens_per_second_high: 0 },
                { workload: "prompt", tokens_per_second: 2400, tokens_per_second_high: 0 },
              ],
            },
          ],
          note: "Needs the newest graphics driver.",
          note_provenance: { field_note: "FN-93", source: "" },
        },
      ],
    },
  ],
};

/** Returns one event of a chat stream, as an engine sends it. */
export function chatEvent(chunk: unknown): string {
  return `data: ${JSON.stringify(chunk)}\n\n`;
}

/** Returns a report of the prompt: no text, and the counts of the engine. */
export function progressChunk(processed: number, total: number, cache = 0): ChatChunk {
  return {
    id: "chat-1",
    model: "demo-chat",
    choices: [{ index: 0, delta: { role: "assistant", content: null }, finish_reason: null }],
    usage: null,
    prompt_progress: { total, cache, processed, time_ms: 0 },
  };
}

/** Returns a chunk with new text. */
export function textChunk(text: string): ChatChunk {
  return { id: "chat-1", model: "demo-chat", choices: [{ index: 0, delta: { content: text }, finish_reason: null }], usage: null };
}

/** Returns the last chunk of a reply, then the usage chunk, then [DONE], as text. */
export function chatEnd(completionTokens: number, finish = "stop"): string {
  return (
    chatEvent({ id: "chat-1", model: "demo-chat", choices: [{ index: 0, delta: {}, finish_reason: finish }], usage: null }) +
    chatEvent({
      id: "chat-1",
      model: "demo-chat",
      choices: [],
      usage: { prompt_tokens: 5, completion_tokens: completionTokens, total_tokens: 5 + completionTokens },
    }) +
    "data: [DONE]\n\n"
  );
}

/** A chat stream that a test writes to by hand. */
export class ChatStream {
  /** 200, Content-Type text/event-stream, body = the stream. */
  readonly response: Response;
  /** True once the reader cancelled the body. */
  cancelled = false;
  #controller: ReadableStreamDefaultController<Uint8Array> | null = null;
  readonly #encoder = new TextEncoder();

  constructor() {
    const body = new ReadableStream<Uint8Array>({
      start: (controller) => {
        this.#controller = controller;
      },
      cancel: () => {
        this.cancelled = true;
      },
    });
    this.response = new Response(body, { status: 200, headers: { "Content-Type": "text/event-stream" } });
  }

  /** Enqueues the UTF-8 bytes of the text. */
  send(text: string): void {
    this.#controller?.enqueue(this.#encoder.encode(text));
  }

  /** Closes the stream. */
  end(): void {
    this.#controller?.close();
  }

  /** Errors the stream, as a broken connection does. */
  cut(): void {
    this.#controller?.error(new TypeError("network error"));
  }
}

/** The machine profile that GET /api/v1/machine sends: one disk, with the models folder on it. Invented values. */
export const fakeMachine: MachineProfile = {
  os: "windows",
  memory_kind: "unified",
  disks: [
    {
      name: "Example disk",
      free_bytes: 812_000_000_000,
      total_bytes: 1_000_000_000_000,
      folders: [{ role: "models", path: "/models/main" }],
    },
  ],
  folders_without_disk: [],
  other_gpus: [],
  other_devices: [],
  verdict: { kind: "spark", reason: "The machine reports the example profile." },
  read_at: "2026-01-01T00:00:00Z",
};

/** The fix of the fake doctor. Invented values. */
export const fakeFix: DoctorFix = {
  id: "sample.switch.on",
  change: "Turns the sample switch on.",
  needs_admin: true,
  applied: false,
};

/** A finding of the fake doctor that found nothing to change. Invented values. */
export const fakeOkFinding: DoctorFinding = {
  check: "sample.folder",
  title: "Sample folder",
  status: "ok",
  summary: "The sample folder can be written.",
  explanation: "",
  evidence: [{ label: "sample.folder", value: "/home/sample/.spork" }],
  field_note: "",
};

/** A finding of the fake doctor that needs a look and offers a fix. Invented values. */
export const fakeWarnFinding: DoctorFinding = {
  check: "sample.switch",
  title: "Sample switch",
  status: "warn",
  summary: "The sample switch is off.",
  explanation: "Models load faster with the sample switch on. The fix turns it on.",
  evidence: [{ label: "sample.switch", value: "off" }],
  field_note: "sample-switch",
  fix: fakeFix,
};

/** Returns a report of the fake doctor: grade B, one finding that is ok and one with a warning. Invented values. */
export function fakeDoctorReport(overrides: Partial<DoctorReport> = {}): DoctorReport {
  return {
    ran_at: "2026-01-01T12:00:00Z",
    grade: "B",
    grade_reason: "One finding needs a look.",
    deductions: ["sample.switch"],
    groups: [
      { id: "spork", title: "Spork itself", findings: [fakeOkFinding] },
      { id: "system", title: "This machine", findings: [fakeWarnFinding] },
    ],
    ...overrides,
  };
}

/** Returns a report of the fake doctor in which every check passed: grade A. Invented values. */
export function fakeCleanReport(): DoctorReport {
  return fakeDoctorReport({
    grade: "A",
    grade_reason: "Every check passed.",
    deductions: [],
    groups: [{ id: "spork", title: "Spork itself", findings: [fakeOkFinding] }],
  });
}

/** Returns a finished benchmark run of the fake daemon: two cases of three runs each. Invented values. */
export function fakeBenchRun(overrides: Partial<BenchRun> = {}): BenchRun {
  const sample = (ttft: number, decode: number | null, prompt: number | null): BenchSample => ({
    prompt_tokens: 40, cached_tokens: 4, output_tokens: 64, ttft_seconds: ttft,
    decode_tokens_per_second: decode, prompt_tokens_per_second: prompt,
  });
  return {
    id: "b-20260101-000000-0a0b0c0d", state: "done",
    started_at: "2026-01-01T00:00:00Z", ended_at: "2026-01-01T00:02:00Z", failure: null,
    progress: { step: 7, steps: 7, case: "", run: 3, runs: 3 },
    suite: "spork-bench-1",
    settings: { temperature: 0, runs: 3, warmup_runs: 1 },
    target: {
      instance_id: "i-test0001", model: "demo-chat", model_name: "Demo Chat 1B", served_name: "demo-chat",
      engine: "fake", engine_name: "Fake engine", engine_version: "0.0.1", context_length: 8192,
      launch_settings: { context: 8192 },
    },
    machine: {
      maker: "Example Maker", product: "Example Laptop 14", gpu: "Example GPU",
      driver_version: "600.01", gpu_memory_share_bytes: 64 * GIB,
    },
    warmup: sample(0.5, 20, 900),
    cases: [
      { id: "conversation", kind: "generation", prompt_words: 0, max_tokens: 256,
        samples: [sample(0.2, 24, 1000), sample(0.2, 25, 1000), sample(0.3, 26, 1000)],
        median: { ttft_seconds: 0.2, decode_tokens_per_second: 25, prompt_tokens_per_second: 1000 } },
      { id: "prompt-500", kind: "prompt", prompt_words: 500, max_tokens: 16,
        samples: [sample(0.6, null, 1100), sample(0.6, null, 1200), sample(0.6, null, 1300)],
        median: { ttft_seconds: 0.6, decode_tokens_per_second: null, prompt_tokens_per_second: 1200 } },
    ],
    ...overrides,
  };
}

/** Returns the line of a saved run in the list, as the daemon makes it. */
export function benchSummaryOf(run: BenchRun): BenchSummary {
  return {
    id: run.id, state: run.state, started_at: run.started_at, target: run.target, machine: run.machine,
    decode_tokens_per_second: run.cases[0]?.median.decode_tokens_per_second ?? null,
  };
}

// The states in which an instance holds the engine.
const ACTIVE_STATES = ["queued", "starting", "loading", "ready", "stopping"];

/** The fake daemon. Give its fetch to setFetchHandler or to createApi. */
export class FakeDaemon {
  mode: FakeMode = "spork";
  meta: Meta = fakeMeta;
  /** Set to answer the event stream with 503, as a daemon without the stream. */
  refuseStream = false;
  /** "off" answers every fleet route with 503 not_available, as a daemon without the fleet. */
  fleet: "on" | "off" = "on";
  /** The reads of the fleet that the fake daemon refused while the fleet is off. */
  refusedFleetReads = 0;
  /** "off" answers the chat route with 503 not_available. */
  chatService: "on" | "off" = "on";
  models: Model[] = [fakeModel];
  /** The answer of GET /api/v1/models/fit. Null answers 404, as a daemon without the route. */
  fitList: FitListResponse | null = null;
  /** The number of reads of the fit list. */
  fitReads = 0;
  /** The answer of GET /api/v1/catalog/fit. Null answers 404, as a daemon without the route. */
  catalogFit: FitListResponse | null = null;
  /** The number of reads of the catalog fit list. */
  catalogFitReads = 0;
  /** The answers of GET /api/v1/catalog/fit/{id}, by variant ID. An ID with no answer answers 404. */
  catalogFitAnswers: Record<string, FitAnswer> = {};
  /** The variant IDs whose answer was read, in order. */
  catalogFitAnswerReads: string[] = [];
  /** The launch settings that the settings route sends for every model. */
  modelSettings: ModelSettingsResponse = fakeModelSettings;
  /** "off" answers the save and the clear of the launch settings of a model with 503 not_available. */
  modelSettingsService: "on" | "off" = "on";
  /** The saves of the launch settings of a model, in order: the model and the options. */
  readonly settingsSaves: { model: string; options: Record<string, unknown> }[] = [];
  /** The models whose saved launch settings were cleared, in order. */
  readonly settingsClears: string[] = [];
  /** The saves of a recipe of a model, in order: the model, the name and the options. */
  readonly recipeSaves: { model: string; name: string; options: Record<string, unknown> }[] = [];
  /** The deletes of a recipe of a model, in order: the model and the name. */
  readonly recipeDeletes: { model: string; name: string }[] = [];
  /** Set to refuse the saves of a recipe with this error. */
  refuseRecipeSave: { status: number; code: string; message: string; detail?: Record<string, unknown> } | null = null;
  /** Set to refuse the deletes of a recipe with this error. */
  refuseRecipeDelete: { status: number; code: string; message: string; detail?: Record<string, unknown> } | null = null;
  /** Set to refuse the saves of the launch settings with this error. */
  refuseSettingsSave: { status: number; code: string; message: string; detail?: Record<string, unknown> } | null =
    null;
  /** Set to refuse the clears of the launch settings with this error. */
  refuseSettingsClear: { status: number; code: string; message: string } | null = null;
  /** Set to hold the saves and the clears of the launch settings until the promise resolves. */
  settingsGate: Promise<void> | null = null;
  /** The choices about the proposal of a model, in order: PUT /api/v1/models/{id}/settings/proposal. */
  readonly proposalChoices: { model: string; ignored: boolean }[] = [];
  /** The facts that the facts route sends for every model. */
  modelFacts: ModelFacts = fakeModelFacts;
  /** The saves of the facts of a model, in order: the model and the body. */
  readonly factsSaves: { model: string; facts: Record<string, unknown> }[] = [];
  /** The models whose facts were cleared, in order. */
  readonly factsClears: string[] = [];
  /** Set to refuse the saves of the facts with this error. */
  refuseFactsSave: { status: number; code: string; message: string; detail?: Record<string, unknown> } | null = null;
  /** The instances, newest first. */
  instances: Instance[] = [];
  /** The policy of the fleet that the policy routes send. */
  policy: FleetPolicy = { idle_unload_minutes: 0, pinned: [] };
  /** The body of every save of the policy. */
  policySaves: Record<string, unknown>[] = [];
  /** Set to refuse the saves of the policy with this error. */
  refusePolicy: { status: number; code: string; message: string; field: string } | null = null;
  /** The number of reads of the model list. A scan of the folders is a read. */
  modelReads = 0;
  /** Set to refuse every read of the model list with this error. The fleet and the other routes still answer. */
  refuseModelRead: { status: number; code: string; message: string } | null = null;
  /** The answer of the storage route. Empty by default, so the storage view shows nothing. Invented values. */
  libraryStorage: LibraryStorage = { folders: [], duplicates: [], partial: false, measured_at: "2026-01-01T00:00:00Z" };
  /** "off" answers the storage route with 503 not_available, as a daemon in demo mode. */
  storageService: "on" | "off" = "on";
  /** The number of reads of the storage route. */
  storageReads = 0;
  /** The answer of the notes route. Empty by default, so the page shows no note. Invented values. */
  libraryNotes: LibraryNotes = { unlisted: [], unlisted_count: 0, counts: {}, slow_folders: [] };
  /** "off" answers the notes route with 503 not_available, as a daemon without the service. */
  notesService: "on" | "off" = "on";
  /** The number of reads of the notes route. */
  notesReads = 0;
  /** While set, a read of the notes route waits for this promise before it answers. */
  notesHold: Promise<void> | null = null;
  /** The model folders that the folder routes send. Invented paths. */
  modelFolders: ModelFolders = { dir: "/models/main", extra_dirs: ["/models/more"] };
  /** "off" answers the folder routes with 503 not_available, as a daemon without a model library. */
  folderService: "on" | "off" = "on";
  /** Set to refuse the saves of the folders with this error. */
  refuseFolders: { status: number; code: string; message: string; field: string } | null = null;
  /** The bodies of the saves of the folders, parsed. */
  readonly folderSaves: unknown[] = [];
  /** "off" answers the delete routes with 503 not_available, as a daemon in demo mode. */
  deleteService: "on" | "off" = "on";
  /** Set to refuse the next delete preview with this error. It is cleared after one use. */
  refuseDeletePreview: { status: number; code: string; message: string; detail?: Record<string, unknown> } | null =
    null;
  /** Set to refuse the next delete with this error. It is cleared after one use. */
  refuseDelete: { status: number; code: string; message: string; detail?: Record<string, unknown> } | null = null;
  /**
   * Set to take the model out of the list when refuseDelete answers its
   * delete, as a delete that stopped part way after it removed the model file.
   */
  refuseDeleteDropsModel = false;
  /** While set, a delete (not its preview) waits for this promise before it answers. */
  deleteHold: Promise<void> | null = null;
  /** While set, a start waits for this promise before it answers. A test releases it to get the answer. */
  startHold: Promise<void> | null = null;
  /** While set, each read of the fleet waits until the test calls the function that it gets. The answer holds the list as it is then. */
  fleetHold: ((release: () => void) => void) | null = null;
  /** The number of delete previews. */
  deletePreviews = 0;
  /** The download that the next delete previews name, or null. */
  deleteDownload: ModelDeleteDownload | null = null;
  /** The other models that the delete previews name. */
  deleteOthers: ModelDeleteModel[] = [];
  /** The bodies of the deletes, parsed. */
  readonly deletes: unknown[] = [];
  /** The token of the last delete preview of each model. */
  readonly #deleteTokens = new Map<string, string>();
  /** The machine profile that the machine route sends. */
  machine: MachineProfile = fakeMachine;
  /** The engines that the engine route sends. */
  engines: Engine[] = [fakeEngine];
  /** The number of reads of the engine list. A look at the engine folders is a read. */
  engineReads = 0;
  /** "off" answers the engine route with 503 not_available. */
  engineService: "on" | "off" = "on";
  /** The engine folders that the folder routes send. Invented paths. */
  engineFolders: EngineFolders = { dirs: ["/engines/basalt"] };
  /** "off" answers the engine folder routes with 503 not_available, as a daemon in demo mode. */
  engineFolderService: "on" | "off" = "on";
  /** Set to refuse the saves of the engine folders with this error. An empty field sends no field. */
  refuseEngineFolders: { status: number; code: string; message: string; field: string } | null = null;
  /** The bodies of the saves of the engine folders, parsed. */
  readonly engineFolderSaves: unknown[] = [];
  /** "off" answers the routes of the engine copies with 503 not_available. */
  engineCopyService: "on" | "off" = "on";
  /** Set to refuse the next action on an engine copy with this error. */
  refuseCopy: { status: number; code: string; message: string } | null = null;
  /** The actions on the engine copies, in order. */
  readonly copyActions: { action: "default" | "check" | "remove"; engine: string; id: string }[] = [];
  /** While set, a check waits for this promise before it answers. */
  checkHold: Promise<void> | null = null;
  /** "off" answers the install routes with 503 not_available. */
  engineInstallService: "on" | "off" = "on";
  /** The releases that the release route sends, by engine. A check sets checked_at. */
  engineReleases: Record<string, EngineReleases> = {};
  /** The install jobs of each engine, oldest first. */
  engineInstalls: Record<string, EngineInstall[]> = {};
  /** The bodies of the install requests, parsed, and the release reads ("cache" or "refresh"). */
  readonly installRequests: unknown[] = [];
  readonly releaseReads: string[] = [];
  /** The number of GET reads of the repository route, by engine. */
  readonly repositoryReads: Record<string, number> = {};
  /** The number of GET reads of the release and install routes, by engine and kind, such as "llamacpp/releases". */
  readonly engineListReads: Record<string, number> = {};
  /** While set for an engine, a GET of its repository waits for this promise before it answers. */
  repositoryHold: Partial<Record<string, Promise<void>>> = {};
  /** Set to refuse the next install request with this error. */
  refuseInstall: { status: number; code: string; message: string } | null = null;
  /** Set to refuse the next cancel of an install with this error. The job keeps running. */
  refuseCancel: { status: number; code: string; message: string } | null = null;
  /** The repository setting of each engine that has one. GET answers it with can_change from localSessions. */
  engineRepositories: Record<string, EngineRepository> = fakeEngineRepositories();
  /** The bodies of PUT /api/v1/engines/{engine}/repository, parsed, that passed the check of the device. */
  readonly repositorySaves: unknown[] = [];
  /** Set to refuse the next save of a repository with this error. A field goes into the detail. */
  refuseRepository: { status: number; code: string; message: string; field?: string } | null = null;
  /** Set to make every read of the repository of an engine fail, as a daemon whose config file cannot be read does. */
  failRepositoryRead = false;
  /** Set to make every read of the release list of an engine fail. */
  failReleaseRead = false;
  /** Set to make a check for releases fail, as a daemon that cannot reach the publisher does. */
  failReleaseCheck = false;
  /** The lines of the engine log that the log route sends. */
  logLines: string[] = ["fake engine: listening", "fake engine: model read"];
  /** The vitals samples, oldest first. The history route sends them all, the vitals route the last. */
  vitals: Vitals[] = [];
  /** The number of reads of the history route. */
  historyReads = 0;
  /** "off" answers every usage route with 503 not_available. */
  usageService: "on" | "off" = "on";
  /** The request log, newest first. */
  usageRequests: UsageRequest[] = [];
  /** The hourly totals that the history route sends, whatever the span. */
  usageHours: UsageHour[] = [];
  /** Whether the usage history is on. */
  usageHistoryEnabled = true;
  /** The query of each read of the usage history route. */
  readonly usageHistoryQueries: URLSearchParams[] = [];
  /** The number of clears. */
  usageClears = 0;
  /**
   * When true, the history route answers only the hours from the span's
   * start (cut to the hour) up to its end, as the daemon does. Home reads
   * two spans, so its tests need it. The default answers every hour.
   */
  usageHoursInSpan = false;
  /** When set, every read of the usage history waits for it, so a test can hold an answer. */
  usageHold: Promise<void> | null = null;
  /** The answer of GET /api/v1/settings/gateway. */
  gatewaySettings: GatewaySettings = fakeGatewaySettings();
  /** The answer of DELETE /api/v1/fleet/instances/{id} when it is set: an error of that shape. */
  refuseUnload: { status: number; code: string; message: string } | null = null;
  /** The state that an unload leaves the instance in: "stopping" while the engine ends, "stopped" when it has ended. */
  unloadTo: "stopping" | "stopped" = "stopping";
  /** The state that a cancel of a queued load leaves the instance in: the real route answers "stopping" while the engine ends. */
  cancelTo: "stopping" | "stopped" | "starting" | "queued-started" = "stopping";
  /** True ends a canceled load right after the answer "stopping", as a daemon does. False keeps it stopping. */
  cancelEnds = true;
  /**
   * While set, a request to end an instance waits for this promise before it answers. A test holds a cancel
   * with it, to see the page while the cancel is out.
   */
  cancelHold: Promise<void> | null = null;
  /** While set, a read of the conversions waits for this promise before it answers. */
  prepHold: Promise<void> | null = null;
  /**
   * When set, a queued replacement answers "not started", and the unload starts at once after the answer: the
   * list then says "started", as a daemon does when the unload has begun before the page reads the list.
   */
  unloadBeginsAtOnce = false;
  /** "off" answers the gateway settings route with 503 not_available. */
  gatewaySettingsService: "on" | "off" = "on";
  /** The answer of GET /api/v1/gateway/keys. Null answers 404, as a daemon without the route. */
  gatewayKeys: GatewayKeyList | null = null;
  /** The answer of GET /api/v1/prep. Null answers 404, as a daemon without the route. */
  prep: PrepOverview | null = null;
  /** "off" answers every Hub route with 503 not_available. */
  hubService: "on" | "off" = "on";
  /** "off" answers the notification routes with 503 not_available. */
  notificationService: "on" | "off" = "on";
  /** The notifications, newest first. A test sets them. */
  notifications: NotificationEntry[] = [];
  /** The notification routes that were called, as "METHOD path". */
  readonly notificationCalls: string[] = [];
  /** The results of every search. */
  hubResults: HubRepoSummary[] = [fakeHubResult];
  /** The repo that the repo route sends, whatever the ID. */
  hubRepo: HubRepo = fakeHubRepo;
  /** The card that the card route sends. */
  hubCard: HubCard = fakeHubCard;
  /** Set to refuse every Hub request with this error. */
  refuseHub: { status: number; code: string; message: string; detail?: Record<string, unknown> } | null = null;
  /** Each Hub request: its path and its query. */
  readonly hubRequests: { readonly path: string; readonly query: URLSearchParams }[] = [];
  /** The downloads that the download routes send. An action changes the download in it. */
  hubDownloads: HubDownload[] = [];
  /** Each request to a download route: its method and path, and its body parsed. */
  readonly downloadRequests: { readonly route: string; readonly body: unknown }[] = [];
  /** Set to refuse the next download request with this error. It is cleared after one use. */
  refuseDownload: { status: number; code: string; message: string } | null = null;
  /** While set, an add of a download waits for this promise before it answers. */
  downloadHold: Promise<void> | null = null;
  /** "off" answers the catalog route with 503 not_available. */
  catalogService: "on" | "off" = "on";
  /**
   * The catalog that the catalog route sends. A page reads it only when the
   * meta lists "catalog", and fakeMeta does not, so the default changes no
   * other test.
   */
  catalog: Catalog = fakeCatalog;
  /** Set to refuse every catalog request with this error. */
  refuseCatalog: { status: number; code: string; message: string } | null = null;
  /** Set to refuse every read of the fleet with this error, as a daemon whose fleet read fails does. */
  refuseFleetRead: { status: number; code: string; message: string } | null = null;
  /** Set to refuse every read of the doctor report with this error. */
  refuseDoctorRead: { status: number; code: string; message: string } | null = null;
  /** The number of reads of the catalog. */
  catalogReads = 0;
  /** Set to refuse the next starts with this error. */
  refuseStart: { status: number; code: string; message: string; detail?: Record<string, unknown> } | null = null;
  /** The bodies of the start requests, parsed. */
  readonly starts: unknown[] = [];
  /** Set to end an unload at once: the instance answers stopped, as a daemon whose engine stopped does. */
  endStops = false;
  /** The unloads that the fake daemon received, by instance ID. */
  readonly stops: string[] = [];
  /** The IDs of the stops that were limited to a queued load. Each one is also in stops. */
  readonly cancels: string[] = [];
  /** The bodies of the chat requests, parsed. */
  readonly chats: unknown[] = [];
  /** Answers a chat request. A test replaces it. The default streams a short reply. */
  chatHandler: (body: unknown) => Response = () =>
    new Response(chatEvent(textChunk("Hello")) + chatEvent(textChunk(" there.")) + chatEnd(2), {
      status: 200, headers: { "Content-Type": "text/event-stream" } });
  /** "off" answers every doctor route with 503 not_available, as a daemon without the doctor. */
  doctor: "on" | "off" = "on";
  /** The report that GET /api/v1/doctor sends. An apply or an undo changes the fix in it. */
  doctorReport: DoctorReport = fakeDoctorReport();
  /** The number of reads of GET /api/v1/doctor, fresh or not, also while the doctor is off. */
  doctorReads = 0;
  /** The number of fresh runs: reads with fresh=true. */
  doctorRuns = 0;
  /** "off" answers every integration route with 503 not_available, as a daemon without the integrations. */
  integrationService: "on" | "off" = "on";
  /** The list that GET /api/v1/integrations sends. An apply or an undo changes the integration in it. */
  integrationList: IntegrationList = fakeIntegrationList();
  /** The token of the last preview of each integration. */
  readonly integrationTokens = new Map<string, string>();
  /** The bodies of the applies, as the daemon received them. */
  readonly integrationApplies: unknown[] = [];
  /** Set to refuse the next apply, undo or test with this error. It is cleared after one use. */
  refuseIntegration: { status: number; code: string; message: string } | null = null;
  /** The answer of a test. */
  integrationTest: IntegrationTestResult = {
    ok: true,
    model: "example-model-7b",
    status: 200,
    seconds: 0.4,
    message: "The gateway answered with the model example-model-7b.",
  };
  /** What a preview of every fix calls the current and the proposed value. Invented values. */
  fixValues: { current: string; proposed: string } = { current: "off", proposed: "on" };
  /** Set to refuse the next applies with this error, after the token is taken. */
  refuseApply: { status: number; code: string; message: string } | null = null;
  /** The bodies of the apply requests, parsed. */
  readonly fixApplies: unknown[] = [];
  /** The token of the last preview of each fix, by fix ID. An apply with it takes it. */
  readonly fixTokens = new Map<string, string>();
  /** "off" answers every bench route with 503 not_available, as a daemon without the bench. */
  bench: "on" | "off" = "on";
  /** The run that measures, or null. */
  benchRunning: BenchRun | null = null;
  /** The saved runs, newest first. */
  benchRuns: BenchRun[] = [];
  /** The number of reads of GET /api/v1/bench. */
  benchReads = 0;
  /** Set to answer every cancel with 409 bench_not_running, as a run that has just ended. */
  benchCancelRefused = false;
  /** The answer of POST /api/v1/bench/report. Invented values. */
  benchReport: BenchReport = {
    markdown: "## Spork device report\n\nInvented report of Example Laptop 14.\n",
    form_url: "https://github.com/bambash/spork/issues/new?template=device.yml&device=Example+Laptop+14",
    form_complete: true,
  };
  /** The bodies of POST /api/v1/bench/report, in order. */
  benchReportBodies: unknown[] = [];
  /** Set to answer the report with 409 bench_not_done. */
  benchReportRefused = false;
  /** The host for which the daemon proves. */
  host = FAKE_HOST;
  /** The workbench password, or null for none. A test sets it. */
  password: string | null = null;
  /** Makes the password sign-in answer too_many_tries. */
  tooManyTries = false;
  /** The retry_after detail of too_many_tries. 42 by default; undefined leaves the detail out. A test sets it. */
  retryAfter: unknown = 42;
  /** The passwords that the sign-in route got, so a test can see where a password went. */
  readonly passwordTries: string[] = [];
  /** False plays a workbench that signed in from another device: the protected routes refuse it. */
  localSessions = true;
  /** Makes the protected routes refuse with local_session_required while the settings still say the caller may change them. */
  refuseLocalSession = false;
  /** Makes the password sign-in answer busy, as a daemon that checks another password. */
  passwordBusy = false;
  /** Holds the answer of the password sign-in until this promise resolves. A test sets it. */
  passwordGate: Promise<void> | null = null;
  /** The saved workbench address. Invented values. */
  control: ControlSettings = {
    host: "127.0.0.1",
    port: 7776,
    lan: false,
    bound_addr: "127.0.0.1:7776",
    workbench_urls: ["http://127.0.0.1:7776/"],
    certificate: {
      fingerprint: fakeFingerprint,
      authority_fingerprint: fakeAuthorityFingerprint,
      authority_pem: "",
      not_after: "2031-03-04T05:06:07Z",
      addresses: ["192.168.1.20"],
    },
    password_set: false,
    can_change: true,
    addresses: [],
  };
  /** The bodies of PUT /api/v1/settings/control. */
  readonly controlPuts: unknown[] = [];
  /** The answer of GET /api/v1/settings/updates. PUT sets check. */
  updateSettings: UpdateSettings = { check: true, checked_at: null, check_failed: false };
  /** The bodies of PUT /api/v1/settings/updates. */
  readonly updatePuts: unknown[] = [];
  /** A refusal that GET /api/v1/settings/control gives, or null. */
  refuseControlRead: { status: number; code: string; message: string } | null = null;
  /** A refusal that PUT /api/v1/settings/control gives, or null. */
  refuseControl: { status: number; code: string; message: string; field: string } | null = null;
  /** The answer of GET /api/v1/setup. PUT /api/v1/setup replaces it, as internal/api/setup.go does. */
  setupState: SetupState = { dismissed: false, finished: false, replied: false, skipped: [], updated_at: null };
  /** The bodies of PUT /api/v1/setup, parsed. */
  readonly setupSaves: unknown[] = [];
  /** A refusal that GET /api/v1/setup gives, or null. */
  refuseSetupRead: { status: number; code: string; message: string } | null = null;
  /** A refusal that PUT /api/v1/setup gives, or null. The state then stays as it was. */
  refuseSetupSave: { status: number; code: string; message: string } | null = null;
  /** The tokens of the sessions that the daemon knows. */
  readonly sessions = new Set<string>();
  /** The run challenge of this run of the daemon. A restart makes a new one. */
  run: string = randomText();
  readonly #codes = new Set<string>();
  readonly #streams = new Set<ReadableStreamDefaultController<Uint8Array>>();
  readonly #encoder = new TextEncoder();

  /**
   * Restarts the daemon: the open streams end, and the run changes. The
   * sessions stay, as they do after a restart of Spork, so the old
   * credentials stop working.
   */
  restart(): void {
    this.closeStreams();
    this.run = randomText();
  }

  /**
   * Returns the token of the session that a credential names for this run,
   * or null. A credential is the public ID of a session, a dot, and the
   * access signature of the run and the host, as the daemon checks it.
   */
  sessionOf(credential: string): string | null {
    const dot = credential.indexOf(".");
    if (dot < 0) {
      return null;
    }
    const id = credential.slice(0, dot);
    const signature = credential.slice(dot + 1);
    for (const token of this.sessions) {
      const digest = sessionDigest(token);
      if (sessionId(digest) !== id) {
        continue;
      }
      if (signature === signProof(accessKey(digest), this.run, this.host)) {
        markSecret(credential);
        return token;
      }
    }
    return null;
  }

  /** Makes the credential of a session for this run, as the workbench makes it. */
  credentialOf(token: string): string {
    const digest = sessionDigest(token);
    return `${sessionId(digest)}.${signProof(accessKey(digest), this.run, this.host)}`;
  }

  /** Makes a login code, as `spork open` would. */
  newCode(): string {
    const code = randomText();
    markSecret(code);
    this.#codes.add(code);
    return code;
  }

  /** Makes a session, as a sign-in in another browser would, and returns its token. */
  newSession(): string {
    const token = randomText();
    markSecret(token);
    this.sessions.add(token);
    return token;
  }

  /** Changes an instance and publishes its event, as the fleet does. */
  updateInstance(id: string, change: Partial<Instance>): Instance {
    const index = this.instances.findIndex((instance) => instance.id === id);
    const old = this.instances[index];
    if (!old) {
      throw new Error(`The fake daemon has no instance ${id}.`);
    }
    const updated: Instance = { ...old, ...change };
    this.instances[index] = updated;
    this.publish(TopicFleetInstance, updated);
    return updated;
  }

  /** Removes an instance from the list, as a daemon that lost it does, and publishes a fleet event. */
  forgetInstance(id: string): void {
    const index = this.instances.findIndex((instance) => instance.id === id);
    const [gone] = this.instances.splice(index, 1);
    if (!gone) {
      throw new Error(`The fake daemon has no instance ${id}.`);
    }
    this.publish(TopicFleetInstance, gone);
  }

  /** Adds a vitals sample and publishes its event, as the sampler does. */
  addVitals(sample: Vitals): void {
    this.vitals.push(sample);
    this.publish(TopicVitals, sample);
  }

  /** Adds a notification and publishes its event, as the daemon does for a new one. */
  raiseNotification(entry: NotificationEntry): void {
    this.notifications = [entry, ...this.notifications.filter((note) => note.id !== entry.id)];
    this.publish(TopicNotification, { change: NotifyChangeRaised, id: entry.id, entry });
  }

  /** Ends every open preview token, as five minutes or a use would. */
  expireFixTokens(): void {
    this.fixTokens.clear();
  }

  /** Writes raw text to every open stream. */
  write(text: string): void {
    const bytes = this.#encoder.encode(text);
    for (const stream of this.#streams) {
      stream.enqueue(bytes);
    }
  }

  /** Sends one event to every open stream. */
  publish(topic: string, data: unknown): void {
    this.write(`event: ${topic}\ndata: ${JSON.stringify({ topic, time: "2026-01-01T00:00:00Z", data })}\n\n`);
  }

  /** Ends every open stream, as a daemon that stops. */
  closeStreams(): void {
    for (const stream of this.#streams) {
      stream.close();
    }
    this.#streams.clear();
  }

  /** The number of open streams. */
  get openStreams(): number {
    return this.#streams.size;
  }

  /** The fetch function of the fake daemon. */
  readonly fetch = async (input: string, init: RequestInit): Promise<Response> => {
    // An answer never comes in the same turn as the request.
    await Promise.resolve();
    if (init.signal?.aborted) {
      throw new DOMException("aborted", "AbortError");
    }
    if (this.mode === "down") {
      throw new TypeError("Failed to fetch");
    }
    if (this.mode === "plainHttp") {
      return error(403, "https_required", "This address answers over HTTPS only. Open it at its https address.");
    }
    if (this.mode === "html") {
      return new Response("<!doctype html><title>Another program</title>", {
        status: 200,
        headers: { "Content-Type": "text/html" },
      });
    }
    const url = new URL(input, "http://workbench.invalid");
    const route = `${init.method ?? "GET"} ${url.pathname}`;
    const headers = new Headers(init.headers);
    const bearer = /^Bearer (.+)$/.exec(headers.get("Authorization") ?? "")?.[1] ?? null;

    switch (route) {
      case "GET /api/v1/ping":
        return this.#ping(url.searchParams);
      case "POST /api/v1/auth/session": {
        const body = JSON.parse(typeof init.body === "string" ? init.body : "{}") as { code?: string };
        if (!body.code || !this.#codes.delete(body.code)) {
          return error(401, "invalid_login_code", "This login code does not work.");
        }
        const token = this.newSession();
        return json(200, { token, expires_at: "2026-04-01T00:00:00Z" });
      }
      case "POST /api/v1/auth/password": {
        const parsed = parseBody(init.body);
        const tried = typeof parsed["password"] === "string" ? parsed["password"] : "";
        this.passwordTries.push(tried);
        if (this.passwordGate) {
          await this.passwordGate;
        }
        if (this.passwordBusy) {
          return error(503, "busy", "Spork is checking another password. Try again in a moment.");
        }
        if (this.tooManyTries) {
          return error(429, "too_many_tries", "Too many wrong passwords in the last minute. Try again in 42 seconds.", {
            ...(this.retryAfter === undefined ? {} : { retry_after: this.retryAfter }),
          });
        }
        if (this.password === null || tried !== this.password) {
          return error(401, "password_refused", "This password does not work.");
        }
        return json(200, { token: this.newSession(), expires_at: "2026-04-01T00:00:00Z" });
      }
    }
    const session = bearer === null ? null : this.sessionOf(bearer);
    if (session === null) {
      return error(401, "unauthorized", "This request has no valid sign-in.");
    }
    switch (route) {
      case "POST /api/v1/auth/logout":
        this.sessions.delete(session);
        return new Response(null, { status: 204 });
      case "GET /api/v1/meta":
        return json(200, this.meta);
      case "GET /api/v1/settings/control":
        if (this.refuseControlRead) {
          const { status, code, message } = this.refuseControlRead;
          return error(status, code, message);
        }
        return json(200, this.#controlNow());
      case "PUT /api/v1/settings/control":
        return this.#saveControl(init.body);
      case "GET /api/v1/settings/updates":
        return json(200, this.updateSettings);
      case "PUT /api/v1/settings/updates": {
        const parsed = parseBody(init.body);
        this.updatePuts.push(parsed);
        this.updateSettings = { ...this.updateSettings, check: parsed["check"] === true };
        return json(200, this.updateSettings);
      }
      case "PUT /api/v1/auth/password":
        return this.#setPassword(init.body);
      case "DELETE /api/v1/auth/password":
        return this.#clearPassword();
      case "GET /api/v1/events":
        if (this.refuseStream) {
          return error(503, "not_available", "This Spork runs without the service that this route needs: events.");
        }
        return this.#events(init.signal ?? undefined);
      case "GET /api/v1/models":
        this.modelReads += 1;
        if (this.refuseModelRead !== null) {
          const { status, code, message } = this.refuseModelRead;
          return error(status, code, message);
        }
        return this.#fleet(() => json(200, { models: this.models }));
      case "GET /api/v1/models/fit":
        this.fitReads += 1;
        return this.fitList === null
          ? error(404, "not_found", "The admin API has no such route.")
          : json(200, this.fitList);
      case "GET /api/v1/catalog/fit":
        this.catalogFitReads += 1;
        return this.catalogFit === null
          ? error(404, "not_found", "The admin API has no such route.")
          : json(200, this.catalogFit);
      case "GET /api/v1/settings/models":
        return this.#folders(() => json(200, this.modelFolders));
      case "PUT /api/v1/settings/models":
        return this.#folders(() => this.#saveFolders(init.body));
      case "GET /api/v1/library/storage":
        return this.#service(this.storageService, "model_storage", () => {
          this.storageReads += 1;
          return json(200, this.libraryStorage);
        });
      case "GET /api/v1/library/notes":
        return this.#notes();
      case "GET /api/v1/engines":
        this.engineReads += 1;
        return this.#service(this.engineService, "engines", () => json(200, { engines: this.engines }));
      case "GET /api/v1/settings/engines":
        return this.#service(this.engineFolderService, "engine_folders", () => json(200, this.engineFolders));
      case "PUT /api/v1/settings/engines":
        return this.#service(this.engineFolderService, "engine_folders", () => this.#saveEngineFolders(init.body));
      case "GET /api/v1/fleet": {
        const hold = this.fleetHold;
        if (hold !== null) {
          await new Promise<void>((resolve) => hold(resolve));
        }
        if (this.refuseFleetRead !== null) {
          const { status, code, message } = this.refuseFleetRead;
          return error(status, code, message);
        }
        return this.#fleet(() => json(200, { instances: this.instances }));
      }
      case "GET /api/v1/fleet/policy":
        return this.#fleet(() => json(200, this.policy));
      case "PUT /api/v1/fleet/policy":
        return this.#fleet(() => this.#savePolicy(init.body));
      case "GET /api/v1/vitals":
        return json(200, { sample: this.vitals[this.vitals.length - 1] ?? null });
      case "GET /api/v1/vitals/history":
        this.historyReads += 1;
        return json(200, { samples: this.vitals });
      case "POST /api/v1/fleet/instances":
        if (this.startHold !== null) {
          await this.startHold;
        }
        return this.#fleet(() => this.#start(init.body));
      case "POST /api/v1/chat/completions":
        return this.#chat(init.body);
      case "GET /api/v1/usage/requests":
        return this.#usage(() => json(200, { requests: this.usageRequests, capacity: 500 }));
      case "GET /api/v1/usage/history":
        if (this.usageHold !== null) {
          await this.usageHold;
        }
        return this.#usage(() => {
          this.usageHistoryQueries.push(url.searchParams);
          const hours = this.usageHoursInSpan ? this.#hoursInSpan(url.searchParams) : this.usageHours;
          return json(200, { enabled: this.usageHistoryEnabled, retention_days: 400, hours, keys: [] });
        });
      case "GET /api/v1/settings/gateway":
        return this.#service(this.gatewaySettingsService, "gateway", () => json(200, this.gatewaySettings));
      case "GET /api/v1/gateway/keys":
        return this.gatewayKeys === null
          ? error(404, "not_found", "The admin API has no such route.")
          : json(200, this.gatewayKeys);
      case "GET /api/v1/prep":
        if (this.prepHold !== null) {
          await this.prepHold;
        }
        return this.prep === null
          ? error(404, "not_found", "The admin API has no such route.")
          : json(200, this.prep);
      case "POST /api/v1/usage/clear":
        return this.#usage(() => {
          this.usageClears += 1;
          this.usageRequests = [];
          this.usageHours = [];
          return new Response(null, { status: 204 });
        });
      case "GET /api/v1/hub/search":
        return this.#hub(url, () => json(200, { token_present: this.hubRepo.token_present, results: this.hubResults }));
      case "GET /api/v1/hub/repo":
        return this.#hub(url, () => json(200, this.hubRepo));
      case "GET /api/v1/hub/card":
        return this.#hub(url, () => json(200, this.hubCard));
      case "GET /api/v1/machine":
        return json(200, this.machine);
      case "GET /api/v1/catalog":
        this.catalogReads += 1;
        if (this.refuseCatalog) {
          const { status, code, message } = this.refuseCatalog;
          return error(status, code, message);
        }
        return this.#service(this.catalogService, "catalog", () => json(200, this.catalog));
      case "GET /api/v1/setup":
        if (this.refuseSetupRead) {
          const { status, code, message } = this.refuseSetupRead;
          return error(status, code, message);
        }
        return json(200, this.setupState);
      case "PUT /api/v1/setup":
        return this.#saveSetup(init.body);
    }
    const settings = /^GET \/api\/v1\/models\/([^/]+)\/settings$/.exec(route);
    if (settings) {
      const id = decodeURIComponent(settings[1] ?? "");
      return this.#fleet(() =>
        this.models.some((model) => model.id === id)
          ? json(200, { ...this.modelSettings, model: id })
          : error(404, "model_not_found", "There is no such model."),
      );
    }
    const recipeRoute = /^(PUT|DELETE) \/api\/v1\/models\/([^/]+)\/recipes\/([^/]+)$/.exec(route);
    if (recipeRoute) {
      const [, method = "", rawModel = "", rawName = ""] = recipeRoute;
      return this.#service(this.modelSettingsService, "model_settings", () =>
        this.#recipe(method, decodeURIComponent(rawModel), decodeURIComponent(rawName), init.body),
      );
    }
    const proposalRoute = /^PUT \/api\/v1\/models\/([^/]+)\/settings\/proposal$/.exec(route);
    if (proposalRoute) {
      const id = decodeURIComponent(proposalRoute[1] ?? "");
      return this.#service(this.modelSettingsService, "model_settings", () => this.#proposal(id, init.body));
    }
    const savedSettings = /^(PUT|DELETE) \/api\/v1\/models\/([^/]+)\/settings$/.exec(route);
    if (savedSettings) {
      const [, method = "", raw = ""] = savedSettings;
      if (this.settingsGate) {
        await this.settingsGate;
      }
      return this.#service(this.modelSettingsService, "model_settings", () =>
        this.#saveSettings(method, decodeURIComponent(raw), init.body),
      );
    }
    const catalogAnswer = /^GET \/api\/v1\/catalog\/fit\/([^/]+)$/.exec(route);
    if (catalogAnswer) {
      const id = decodeURIComponent(catalogAnswer[1] ?? "");
      this.catalogFitAnswerReads.push(id);
      const answer: FitAnswer | undefined = this.catalogFitAnswers[id];
      return answer === undefined ? error(404, "not_found", "The admin API has no such route.") : json(200, answer);
    }
    const factsRoute = /^(GET|PUT|DELETE) \/api\/v1\/models\/([^/]+)\/facts$/.exec(route);
    if (factsRoute) {
      const [, method = "", raw = ""] = factsRoute;
      return this.#service(this.modelSettingsService, "model_settings", () =>
        this.#facts(method, decodeURIComponent(raw), init.body),
      );
    }
    const instance = /^(GET|DELETE) \/api\/v1\/fleet\/instances\/([^/]+)(\/log)?$/.exec(route);
    if (instance) {
      const [, method = "", id = "", log] = instance;
      if (method === "DELETE" && this.cancelHold !== null) {
        await this.cancelHold;
      }
      const onlyQueued = url.searchParams.get(InstanceStopWhileParameter) === InstanceQueued;
      return this.#fleet(() => this.#instance(method, id, log !== undefined, onlyQueued));
    }
    if (url.pathname === "/api/v1/doctor" || url.pathname.startsWith("/api/v1/doctor/")) {
      return this.#doctor(route, url.searchParams, init.body);
    }
    if (url.pathname === "/api/v1/bench" || url.pathname.startsWith("/api/v1/bench/")) {
      return this.#bench(route, init.body);
    }
    if (url.pathname === "/api/v1/integrations" || url.pathname.startsWith("/api/v1/integrations/")) {
      return this.#integrations(route, init.body);
    }
    const deleting = /^POST \/api\/v1\/library\/([^/]+)\/delete(\/preview)?$/.exec(route);
    if (deleting) {
      const id = decodeURIComponent(deleting[1] ?? "");
      const isPreview = deleting[2] !== undefined;
      if (!isPreview && this.deleteHold !== null) {
        await this.deleteHold;
      }
      return this.#service(this.deleteService, "model_delete", () => this.#deleteModel(id, isPreview, init.body));
    }
    if (url.pathname === "/api/v1/hub/downloads" || url.pathname.startsWith("/api/v1/hub/downloads/")) {
      return this.#downloads(route, init.body);
    }
    const engineRepository = /^(GET|PUT) \/api\/v1\/engines\/([^/]+)\/repository$/.exec(route);
    if (engineRepository) {
      const [, method = "", rawEngine = ""] = engineRepository;
      const hold = this.repositoryHold[decodeURIComponent(rawEngine)];
      if (method === "GET" && hold !== undefined) {
        await hold;
      }
      return this.#service(this.engineInstallService, "engine_install", () =>
        this.#engineRepository(method, decodeURIComponent(rawEngine), init.body),
      );
    }
    const engineInstall = /^(GET|POST|DELETE) \/api\/v1\/engines\/([^/]+)\/(releases|installs)(?:\/([^/]+))?$/.exec(route);
    if (engineInstall) {
      const [, method = "", rawEngine = "", kind = "", job] = engineInstall;
      if (method === "GET") {
        const key = `${decodeURIComponent(rawEngine)}/${kind}`;
        this.engineListReads[key] = (this.engineListReads[key] ?? 0) + 1;
      }
      return this.#service(this.engineInstallService, "engine_install", () =>
        this.#engineInstall(method, decodeURIComponent(rawEngine), kind, job, url.searchParams, init.body),
      );
    }
    const engineDefault = /^POST \/api\/v1\/engines\/([^/]+)\/default$/.exec(route);
    if (engineDefault) {
      const engineId = decodeURIComponent(engineDefault[1] ?? "");
      const id = parseBody(init.body)["id"];
      return this.#service(this.engineCopyService, "engine_copies", () =>
        this.#engineCopy("default", engineId, typeof id === "string" ? id : ""),
      );
    }
    const engineCopy = /^(POST|DELETE) \/api\/v1\/engines\/([^/]+)\/installations\/([^/]+)(\/check)?$/.exec(route);
    if (engineCopy) {
      const [, method = "", engineId = "", copyId = "", check] = engineCopy;
      const action = method === "POST" && check !== undefined ? "check" : method === "DELETE" && check === undefined ? "remove" : null;
      if (action === null) {
        return error(405, "method_not_allowed", `This route does not take the method ${method}.`);
      }
      if (action === "check" && this.checkHold !== null) {
        await this.checkHold;
      }
      return this.#service(this.engineCopyService, "engine_copies", () =>
        this.#engineCopy(action, decodeURIComponent(engineId), decodeURIComponent(copyId)),
      );
    }
    if (url.pathname === "/api/v1/notifications" || url.pathname.startsWith("/api/v1/notifications/")) {
      return this.#service(this.notificationService, "notifications", () => this.#notifications(route));
    }
    return error(404, "not_found", "The admin API has no such route.");
  };

  // The delete routes, as internal/api/library.go answers them. The preview
  // lists the path of the model. A delete with the token of the last preview
  // takes the model out of the list.
  #deleteModel(id: string, isPreview: boolean, body: BodyInit | null | undefined): Response {
    const model = this.models.find((entry) => entry.id === id);
    if (!model) {
      return error(404, "model_not_found", `Spork knows no model with the ID ${id}.`);
    }
    if (isPreview) {
      this.deletePreviews += 1;
      const refused = this.refuseDeletePreview;
      if (refused !== null) {
        this.refuseDeletePreview = null;
        return error(refused.status, refused.code, refused.message, refused.detail);
      }
      const token = randomText();
      this.#deleteTokens.set(id, token);
      const preview: ModelDeletePreview = {
        model: id,
        name: model.name,
        root: this.modelFolders.dir,
        paths: [{ path: model.path, folder: false, size_bytes: model.size_bytes }],
        total_bytes: model.size_bytes,
        download: this.deleteDownload,
        other_models: this.deleteOthers,
        token,
      };
      return json(200, preview);
    }
    const parsed = parseBody(body);
    this.deletes.push(parsed);
    const refused = this.refuseDelete;
    if (refused !== null) {
      this.refuseDelete = null;
      if (this.refuseDeleteDropsModel) {
        this.models = this.models.filter((entry) => entry.id !== id);
      }
      return error(refused.status, refused.code, refused.message, refused.detail);
    }
    if (parsed["token"] !== this.#deleteTokens.get(id)) {
      return error(
        409,
        "model_delete_stale",
        "The files of this model changed since the preview, or the token belongs to another preview. Spork deleted nothing. Preview the delete again.",
      );
    }
    this.#deleteTokens.delete(id);
    this.models = this.models.filter((entry) => entry.id !== id);
    const result: ModelDeleteResult = { model: id, deleted: [model.path], freed_bytes: model.size_bytes };
    return json(200, result);
  }

  // The integration routes, as internal/api/integrations.go answers them.
  #integrations(route: string, body: BodyInit | null | undefined): Response {
    if (this.integrationService === "off") {
      return error(503, "not_available", "This Spork runs without the service that this route needs: integrations.", {
        feature: "integrations",
      });
    }
    if (route === "GET /api/v1/integrations") {
      return json(200, this.integrationList);
    }
    const match = /^POST \/api\/v1\/integrations\/([^/]+)\/(preview|apply|undo|test)$/.exec(route);
    if (!match) {
      return error(404, "not_found", "The admin API has no such route.");
    }
    const id = decodeURIComponent(match[1] ?? "");
    const integration = this.integrationList.integrations.find((item) => item.id === id);
    if (!integration) {
      return error(404, "integration_not_found", `Spork has no integration with the ID ${id}.`);
    }
    const step = match[2];
    if (step === "preview") {
      const token = randomText();
      this.integrationTokens.set(id, token);
      return json(200, {
        integration,
        diff: FAKE_DIFF,
        notes: ["Spork keeps a copy of the file beside it before the change."],
        token,
        expires_at: "2026-01-01T12:05:00Z",
      });
    }
    if (step === "apply") {
      const parsed = parseBody(body);
      this.integrationApplies.push(parsed);
      const token = this.integrationTokens.get(id);
      if (token === undefined || parsed.token !== token) {
        return error(
          400,
          "integration_token_invalid",
          "The token does not belong to the last preview of this integration. Preview the change again, then apply it with the new token.",
        );
      }
      this.integrationTokens.delete(id);
      const refused = this.#takeRefusal();
      if (refused) {
        return refused;
      }
      const applied = this.#setIntegration(id, {
        state: "applied",
        key_name: "Claude Code",
        backup: `${integration.file.path}.spork-backup-20260101T120000Z`,
        applied_at: "2026-01-01T12:00:00Z",
      });
      return json(200, { integration: applied, notes: [] });
    }
    if (step === "undo") {
      const refused = this.#takeRefusal();
      if (refused) {
        return refused;
      }
      if (integration.state !== "applied" && integration.state !== "changed") {
        return error(409, "integration_not_applied", `Spork has not set up ${integration.title}, so there is nothing to undo.`);
      }
      const undone = this.#setIntegration(id, { state: "ready", key_name: "", backup: "", applied_at: null });
      return json(200, { integration: undone, notes: [] });
    }
    return this.#takeRefusal() ?? json(200, this.integrationTest);
  }

  // The error that the next integration call answers with, if one is set. It is used once.
  #takeRefusal(): Response | null {
    if (this.refuseIntegration === null) {
      return null;
    }
    const { status, code, message } = this.refuseIntegration;
    this.refuseIntegration = null;
    return error(status, code, message);
  }

  // Changes one integration of the list, and returns it.
  #setIntegration(id: string, change: Partial<Integration>): Integration {
    let changed: Integration | undefined;
    this.integrationList = {
      ...this.integrationList,
      integrations: this.integrationList.integrations.map((item) => {
        if (item.id !== id) {
          return item;
        }
        changed = { ...item, ...change };
        return changed;
      }),
    };
    return changed ?? fakeIntegration();
  }

  // The doctor routes, as internal/api/doctor.go answers them. A fix is any
  // fix that a finding of the report offers. A wrong token leaves the right
  // one open; the right one works once.
  #doctor(route: string, query: URLSearchParams, body: BodyInit | null | undefined): Response {
    if (route === "GET /api/v1/doctor") {
      this.doctorReads += 1;
      if (this.refuseDoctorRead !== null) {
        const { status, code, message } = this.refuseDoctorRead;
        return error(status, code, message);
      }
    }
    if (this.doctor === "off") {
      return error(503, "not_available", "This Spork runs without the service that this route needs: doctor.", {
        feature: "doctor",
      });
    }
    if (route === "GET /api/v1/doctor") {
      if (query.get("fresh") === "true") {
        this.doctorRuns += 1;
      }
      return json(200, this.doctorReport);
    }
    const match = /^POST \/api\/v1\/doctor\/fixes\/([^/]+)\/(preview|apply|undo)$/.exec(route);
    if (!match) {
      return error(404, "not_found", "The admin API has no such route.");
    }
    const id = decodeURIComponent(match[1] ?? "");
    const fix = this.doctorReport.groups
      .flatMap((group) => group.findings)
      .find((finding) => finding.fix?.id === id)?.fix;
    if (!fix) {
      return error(404, "fix_not_found", `The doctor has no fix ${id}.`);
    }
    const { current, proposed } = this.fixValues;
    if (match[2] === "preview") {
      const token = randomText();
      this.fixTokens.set(id, token);
      return json(200, { fix, current, proposed, token, expires_at: "2026-01-01T12:05:00Z" });
    }
    if (match[2] === "apply") {
      const parsed = parseBody(body);
      this.fixApplies.push(parsed);
      const token = this.fixTokens.get(id);
      if (token === undefined || parsed.token !== token) {
        return error(
          400,
          "fix_token_invalid",
          "The token does not belong to the last preview of this fix. Preview the fix again, then apply it with the new token.",
        );
      }
      this.fixTokens.delete(id);
      if (this.refuseApply) {
        const { status, code, message } = this.refuseApply;
        return error(status, code, message);
      }
      return json(200, { fix: this.#setApplied(fix, true), previous: current, value: proposed });
    }
    if (!fix.applied) {
      return error(409, "fix_not_applied", `The fix ${id} is not applied, so there is nothing to undo.`);
    }
    return json(200, { fix: this.#setApplied(fix, false), previous: proposed, value: current });
  }

  // Marks a fix of the report as applied or not, and returns the changed fix.
  #setApplied(fix: DoctorFix, applied: boolean): DoctorFix {
    const changed: DoctorFix = { ...fix, applied };
    this.doctorReport = {
      ...this.doctorReport,
      groups: this.doctorReport.groups.map((group) => ({
        ...group,
        findings: group.findings.map((finding) =>
          finding.fix?.id === fix.id ? { ...finding, fix: changed } : finding,
        ),
      })),
    };
    return changed;
  }

  // A route of the fleet answers 503 when this daemon has no fleet.
  #fleet(answer: () => Response): Response {
    if (this.fleet === "off") {
      this.refusedFleetReads += 1;
      return error(503, "not_available", "This Spork runs without the service that this route needs: fleet.", {
        feature: "fleet",
      });
    }
    return answer();
  }

  // The hours from the span's start, cut to the hour, up to its end, as the daemon answers them.
  #hoursInSpan(params: URLSearchParams): UsageHour[] {
    const hourMs = 3_600_000;
    const from = Date.parse(params.get(UsageFromParameter) ?? "");
    const to = Date.parse(params.get(UsageToParameter) ?? "");
    return this.usageHours.filter((hour) => {
      const at = Date.parse(hour.hour);
      return (Number.isNaN(from) || at >= Math.floor(from / hourMs) * hourMs) && (Number.isNaN(to) || at < to);
    });
  }

  // A route of the usage answers 503 when this daemon has no usage recorder.
  #usage(answer: () => Response): Response {
    if (this.usageService === "off") {
      return error(503, "not_available", "This Spork runs without the service that this route needs: usage.", {
        feature: "usage",
      });
    }
    return answer();
  }

  // The download routes, as internal/api/hub.go answers them. A page asks
  // them only when the meta names "downloads".
  /** The notes route: it waits while notesHold is set, then answers as the service is set. */
  async #notes(): Promise<Response> {
    if (this.notesHold !== null) {
      await this.notesHold;
    }
    return this.#service(this.notesService, "model_notes", () => {
      this.notesReads += 1;
      return json(200, this.libraryNotes);
    });
  }

  async #downloads(route: string, body: BodyInit | null | undefined): Promise<Response> {
    const parsed: unknown = typeof body === "string" ? JSON.parse(body) : null;
    this.downloadRequests.push({ route, body: parsed });
    if (this.refuseDownload) {
      const { status, code, message } = this.refuseDownload;
      this.refuseDownload = null;
      return error(status, code, message);
    }
    if (route === "GET /api/v1/hub/downloads") {
      return json(200, { downloads: this.hubDownloads });
    }
    if (route === "POST /api/v1/hub/downloads") {
      // The request is recorded before the hold, so a test sees it while it waits.
      if (this.downloadHold !== null) {
        await this.downloadHold;
      }
      const request = parsed as { repo: string; revision: string; choice: string };
      const choice = this.hubRepo.choices.find((item) => item.id === request.choice);
      const job = fakeDownload({
        id: `d-${String(this.hubDownloads.length + 1).padStart(8, "0")}`,
        repo: request.repo, commit: request.revision, choice: request.choice,
        kind: choice?.kind ?? "gguf", label: choice?.label ?? "", total_bytes: choice?.size_bytes ?? 0,
      });
      this.hubDownloads = [...this.hubDownloads, job];
      return json(202, job);
    }
    const match = /^POST \/api\/v1\/hub\/downloads\/([^/]+)\/(pause|resume|retry|cancel)$/.exec(route);
    const id = decodeURIComponent(match?.[1] ?? "");
    const job = this.hubDownloads.find((item) => item.id === id);
    if (!match || !job) {
      return error(404, "hub_download_not_found", "Spork has no download with this ID.");
    }
    const states = { pause: "paused", resume: "queued", retry: "queued", cancel: "cancelled" } as const;
    const changed: HubDownload = { ...job, state: states[match[2] as keyof typeof states] };
    this.hubDownloads = this.hubDownloads.map((item) => (item.id === job.id ? changed : item));
    return json(200, changed);
  }

  // A route of the Hub records the request, then answers 503 when this
  // daemon has no Hub client, or with the refusal that a test set.
  #hub(url: URL, answer: () => Response): Response {
    this.hubRequests.push({ path: url.pathname, query: url.searchParams });
    if (this.hubService === "off") {
      return error(503, "not_available", "This Spork runs without the service that this route needs: hub.", {
        feature: "hub",
      });
    }
    if (this.refuseHub) {
      const { status, code, message, detail } = this.refuseHub;
      return error(status, code, message, detail ?? {});
    }
    return answer();
  }

  // A route of the model folders answers 503 when this daemon has no model library.
  #folders(answer: () => Response): Response {
    if (this.folderService === "off") {
      return error(503, "not_available", "This Spork runs without the service that this route needs: model_folders.", {
        feature: "model_folders",
      });
    }
    return answer();
  }

  #saveFolders(body: BodyInit | null | undefined): Response {
    const parsed = parseBody(body);
    this.folderSaves.push(parsed);
    if (this.refuseFolders) {
      const { status, code, message, field } = this.refuseFolders;
      return error(status, code, message, { field });
    }
    const extra = Array.isArray(parsed["extra_dirs"]) ? parsed["extra_dirs"] : [];
    this.modelFolders = {
      dir: typeof parsed["dir"] === "string" ? parsed["dir"] : "",
      extra_dirs: extra.filter((dir): dir is string => typeof dir === "string"),
    };
    return json(200, this.modelFolders);
  }

  // PUT /api/v1/setup, as internal/api/setup.go answers it: the body
  // replaces the whole state, and the skipped steps come back in step order.
  #saveSetup(body: BodyInit | null | undefined): Response {
    const parsed = parseBody(body);
    this.setupSaves.push(parsed);
    if (this.refuseSetupSave) {
      const { status, code, message } = this.refuseSetupSave;
      return error(status, code, message);
    }
    const order = ["engine", "folder", "model", "load", "reply", "connect"];
    const named = Array.isArray(parsed["skipped"]) ? parsed["skipped"] : [];
    this.setupState = {
      dismissed: parsed["dismissed"] === true,
      finished: parsed["finished"] === true,
      replied: parsed["replied"] === true,
      skipped: order.filter((step) => named.includes(step)),
      updated_at: "2026-01-01T00:00:00Z",
    };
    return json(200, this.setupState);
  }

  // The bench routes, as internal/api/bench.go answers them. A start makes
  // a run in progress at its first step; a cancel ends it and saves it.
  #bench(route: string, body: RequestInit["body"]): Response {
    if (route === "GET /api/v1/bench") {
      this.benchReads += 1;
    }
    if (this.bench === "off") {
      return error(503, "not_available", "This Spork runs without the service that this route needs: bench.", {
        feature: "bench",
      });
    }
    // The report route comes before the run routes: its ID would read as "report".
    if (route === "POST /api/v1/bench/report") {
      this.benchReportBodies.push(JSON.parse(typeof body === "string" ? body : "{}"));
      if (this.benchReportRefused) {
        return error(409, "bench_not_done", "The benchmark b-20260101-000000-0a0b0c0d did not finish, so a device report cannot hold it. Pick a finished benchmark.");
      }
      return json(200, this.benchReport);
    }
    if (route === "GET /api/v1/bench") {
      return json(200, { running: this.benchRunning, results: this.benchRuns.map(benchSummaryOf), keep: 200 });
    }
    if (route === "POST /api/v1/bench") {
      if (this.benchRunning) {
        return error(409, "bench_busy", "A benchmark runs already. Wait until it ends, or cancel it, and start again.");
      }
      if (!this.instances.some((instance) => instance.state === "ready")) {
        return error(409, "no_model_loaded", "No model is loaded, so there is nothing to measure.");
      }
      this.benchRunning = fakeBenchRun({
        id: "b-20260101-000500-0a0b0c0f", state: "running", ended_at: null, warmup: null,
        progress: { step: 1, steps: 7, case: "conversation", run: 0, runs: 3 },
        cases: fakeBenchRun().cases.map((item) => ({
          ...item, samples: [], median: { ttft_seconds: null, decode_tokens_per_second: null, prompt_tokens_per_second: null },
        })),
      });
      return json(202, this.benchRunning);
    }
    const match = /^(GET|POST) \/api\/v1\/bench\/([^/]+)(\/cancel)?$/.exec(route);
    if (!match || (match[1] === "GET") === Boolean(match[3])) {
      return error(404, "not_found", "The admin API has no such route.");
    }
    const id = decodeURIComponent(match[2] ?? "");
    if (match[3]) {
      if (this.benchCancelRefused) {
        return error(409, "bench_not_running", "This benchmark has ended, so it cannot be cancelled.");
      }
      if (this.benchRunning?.id !== id) {
        return this.benchRuns.some((run) => run.id === id)
          ? error(409, "bench_not_running", "This benchmark has ended, so it cannot be cancelled.")
          : error(404, "bench_not_found", "No benchmark has this ID.");
      }
      const ended: BenchRun = {
        ...this.benchRunning, state: "cancelled", ended_at: "2026-01-01T00:05:10Z",
        failure: { code: "cancelled", message: "The benchmark was cancelled." },
      };
      this.benchRunning = null;
      this.benchRuns.unshift(ended);
      return json(200, ended);
    }
    if (this.benchRunning?.id === id) {
      return json(200, this.benchRunning);
    }
    const run = this.benchRuns.find((item) => item.id === id);
    return run ? json(200, run) : error(404, "bench_not_found", "No benchmark has this ID.");
  }

  // The notification routes, as internal/api/notifications.go answers them.
  #notifications(route: string): Response {
    this.notificationCalls.push(route);
    const list = (): Response =>
      json(200, { notifications: this.notifications, unread: this.notifications.filter((note) => !note.read).length });
    if (route === "GET /api/v1/notifications") {
      return list();
    }
    if (route === "POST /api/v1/notifications/read") {
      this.notifications = this.notifications.map((note) => ({ ...note, read: true }));
      return list();
    }
    if (route === "DELETE /api/v1/notifications") {
      this.notifications = [];
      return list();
    }
    const one = /^(POST|DELETE) \/api\/v1\/notifications\/([^/]+)(\/read)?$/.exec(route);
    if (one) {
      const [, method = "", raw = "", read] = one;
      const id = decodeURIComponent(raw);
      if (!this.notifications.some((note) => note.id === id)) {
        return error(404, "notification_not_found", "Spork has no notification with this ID. It may have been dismissed.");
      }
      if (method === "POST" && read !== undefined) {
        this.notifications = this.notifications.map((note) => (note.id === id ? { ...note, read: true } : note));
        return list();
      }
      if (method === "DELETE" && read === undefined) {
        this.notifications = this.notifications.filter((note) => note.id !== id);
        return list();
      }
    }
    return error(405, "method_not_allowed", "This route does not take this method.");
  }

  // A route answers 503 when this daemon runs without its service.
  #service(state: "on" | "off", feature: string, answer: () => Response): Response {
    if (state === "off") {
      return error(503, "not_available", `This Spork runs without the service that this route needs: ${feature}.`, {
        feature,
      });
    }
    return answer();
  }

  #saveEngineFolders(body: BodyInit | null | undefined): Response {
    const parsed = parseBody(body);
    this.engineFolderSaves.push(parsed);
    if (this.refuseEngineFolders) {
      const { status, code, message, field } = this.refuseEngineFolders;
      return error(status, code, message, field === "" ? {} : { field });
    }
    const dirs = Array.isArray(parsed["dirs"]) ? parsed["dirs"] : [];
    this.engineFolders = { dirs: dirs.filter((dir): dir is string => typeof dir === "string") };
    return json(200, this.engineFolders);
  }

  // The routes of the engine copies, as internal/api/engines.go answers them.
  // A default moves the mark, a check gives the copy with a new time, and a
  // removal takes the copy out of its engine and its folder out of the
  // engine folders.
  #engineCopy(action: "default" | "check" | "remove", engineId: string, copyId: string): Response {
    this.copyActions.push({ action, engine: engineId, id: copyId });
    const refused = this.refuseCopy;
    if (refused !== null) {
      this.refuseCopy = null;
      return error(refused.status, refused.code, refused.message);
    }
    const target = this.engines.find((entry) => entry.id === engineId);
    const copy = target?.installations.find((entry) => entry.id === copyId);
    if (copy === undefined) {
      return error(404, "engine_copy_not_found", `Spork knows no copy ${copyId} of the engine ${engineId}.`);
    }
    switch (action) {
      case "default":
        this.engines = this.engines.map((entry) =>
          entry.id !== engineId
            ? entry
            : { ...entry, installations: entry.installations.map((other) => ({ ...other, default: other.id === copyId })) },
        );
        return new Response(null, { status: 204 });
      case "check":
        return json(200, { ...copy, checked_at: "2026-01-01T00:10:00Z" });
      case "remove":
        this.engines = this.engines.map((entry) =>
          entry.id !== engineId
            ? entry
            : { ...entry, installations: entry.installations.filter((other) => other.id !== copyId) },
        );
        this.engineFolders = { dirs: this.engineFolders.dirs.filter((dir) => dir !== copy.folder) };
        return new Response(null, { status: 204 });
    }
  }

  // The install routes, as internal/api/engine_installs.go answers them. A
  // start adds a running job with every step waiting; a test moves it on
  // with updateInstall. A cancel ends the job at once.
  #engineInstall(
    method: string,
    engineId: string,
    kind: string,
    job: string | undefined,
    params: URLSearchParams,
    body: BodyInit | null | undefined,
  ): Response {
    // Only Basalt has a channel here, unless a test saves the releases of another engine.
    if (engineId !== "basalt" && this.engineReleases[engineId] === undefined) {
      return error(404, "engine_channel_not_found", `Spork cannot install the engine ${engineId}.`);
    }
    if (kind === "releases" && method === "GET" && job === undefined) {
      const refresh = params.get("refresh") === "true";
      if (this.failReleaseRead) {
        return error(500, "engine_releases_unreadable", "Invented: the release list cannot be read.");
      }
      if (refresh && this.failReleaseCheck) {
        return error(503, "release_check_offline", "Invented: Spork cannot reach the publisher.");
      }
      this.releaseReads.push(refresh ? "refresh" : "cache");
      const saved = this.engineReleases[engineId] ?? {
        channel: "",
        engine: engineId, platform: "windows-arm64", checked_at: null, check_error: "",
        default_version: "", repository: "example/basalt", trust: "verified", default_comparable: true,
        latest: "", can_install: true,
        install: { advanced: false, needs_confirm: false, download_bytes: 0, disk_bytes: 0, minutes: 0, hosts: [], unpinned_packages: false },
        releases: [],
      };
      const answer = refresh ? { ...saved, checked_at: "2026-01-01T00:00:00Z" } : saved;
      this.engineReleases[engineId] = answer;
      return json(200, answer);
    }
    const jobs = this.engineInstalls[engineId] ?? [];
    if (kind === "installs" && method === "GET" && job === undefined) {
      return json(200, { installs: jobs });
    }
    if (kind === "installs" && method === "POST" && job === undefined) {
      const parsed = parseBody(body);
      this.installRequests.push(parsed);
      if (this.refuseInstall !== null) {
        const refused = this.refuseInstall;
        this.refuseInstall = null;
        return error(refused.status, refused.code, refused.message);
      }
      const runningJob = jobs.find((entry) => entry.state === EngineInstallRunning);
      if (runningJob !== undefined) {
        return error(409, "engine_install_running", "An install of this engine runs. Wait for it or cancel it.", {
          job: runningJob.id,
        });
      }
      const version = typeof parsed["version"] === "string" ? parsed["version"] : "";
      const makeDefault = parsed["make_default"] === true;
      const steps = ["release", "preflight", "download", "unpack", "libraries", "uv", "place", "environment", "doctor", "register"];
      if (makeDefault) {
        steps.push("make_default");
      }
      const started: EngineInstall = {
        id: `j-${String(jobs.length + 1).padStart(12, "0")}`, engine: engineId, version, make_default: makeDefault,
        state: "running", steps: steps.map((name) => ({ name, state: "waiting", done_bytes: 0, total_bytes: 0, note: "" })),
        log_tail: [], warnings: [], failed_step: "", code: "", message: "", detail: "", copy_id: "", folder: "",
        previous_default_version: "", made_default: false, default_error: "", running_on_previous: false,
        started_at: "2026-01-01T00:00:00Z", ended_at: null,
      };
      this.engineInstalls[engineId] = [...jobs, started];
      this.publish("engine.install", started);
      return json(202, started);
    }
    if (kind === "installs" && method === "DELETE" && job !== undefined) {
      const target = jobs.find((entry) => entry.id === decodeURIComponent(job));
      if (target === undefined) {
        return error(404, "engine_install_not_found", "This daemon has no such install.");
      }
      if (target.state !== EngineInstallRunning) {
        return error(409, "engine_install_ended", "This install has ended, so it cannot be cancelled.");
      }
      if (this.refuseCancel !== null) {
        const refused = this.refuseCancel;
        this.refuseCancel = null;
        return error(refused.status, refused.code, refused.message);
      }
      const cancelled: EngineInstall = {
        ...target, state: "cancelled", code: "cancelled", failed_step: "download",
        message: "The install was cancelled. Spork removed what it had written.", ended_at: "2026-01-01T00:05:00Z",
      };
      this.engineInstalls[engineId] = jobs.map((entry) => (entry.id === target.id ? cancelled : entry));
      this.publish("engine.install.finished", cancelled);
      return json(200, cancelled);
    }
    return error(405, "method_not_allowed", `This route does not take the method ${method}.`);
  }

  // The repository route, as internal/api/engine_repository.go answers it. A
  // save of another device is refused first. An empty text or the default
  // name follows the default. Only the default repository of Basalt is
  // verified; another repository is accepted only when the save asks for it.
  #engineRepository(method: string, engineId: string, body: BodyInit | null | undefined): Response {
    const saved = this.engineRepositories[engineId];
    if (saved === undefined) {
      return error(404, "engine_channel_not_found", `Spork follows no repository for the engine ${engineId}.`);
    }
    if (method === "GET") {
      this.repositoryReads[engineId] = (this.repositoryReads[engineId] ?? 0) + 1;
      if (this.failRepositoryRead) {
        return error(500, "engine_repository_unreadable", "Invented: the config file cannot be read.");
      }
      return json(200, { ...saved, can_change: this.localSessions });
    }
    const refused = this.#refuseRemote();
    if (refused) {
      return refused;
    }
    const parsed = parseBody(body);
    this.repositorySaves.push(parsed);
    if (this.refuseRepository !== null) {
      const { status, code, message, field } = this.refuseRepository;
      this.refuseRepository = null;
      return error(status, code, message, field === undefined ? {} : { field });
    }
    const rawRepo = parsed["repo"];
    const text = typeof rawRepo === "string" ? rawRepo.trim() : "";
    const accept = parsed["accept"] === true;
    const isDefault = text === "" || text.toLowerCase() === saved.default.toLowerCase();
    const verified = isDefault && engineId === "basalt";
    const next: EngineRepository = {
      ...saved,
      saved: isDefault ? "" : text,
      effective: isDefault ? saved.default : text,
      problem: "",
      trust: verified ? EngineRepoVerified : accept ? EngineRepoAccepted : EngineRepoNotAccepted,
    };
    this.engineRepositories[engineId] = next;
    // An acceptance lets the releases of the repository install, as the next read of the daemon shows.
    const releases = this.engineReleases[engineId];
    if (accept && releases !== undefined) {
      this.engineReleases[engineId] = {
        ...releases,
        releases: releases.releases.map((release) =>
          release.blocked === EngineReleaseBlockedNotAccepted ? { ...release, blocked: "", installable: true } : release,
        ),
      };
    }
    return json(200, { ...next, can_change: true });
  }

  /** Changes the last install job of an engine and publishes its event, as a job does. */
  updateInstall(engineId: string, change: Partial<EngineInstall>, finished = false): void {
    const jobs = this.engineInstalls[engineId] ?? [];
    const last = jobs[jobs.length - 1];
    if (last === undefined) {
      return;
    }
    const updated = { ...last, ...change };
    this.engineInstalls[engineId] = [...jobs.slice(0, -1), updated];
    this.publish(finished ? "engine.install.finished" : "engine.install", updated);
  }

  // Reads (GET), saves (PUT) or clears (DELETE) the facts that the owner set
  // for a model, and answers the facts after that, as the daemon does.
  #facts(method: string, id: string, body: BodyInit | null | undefined): Response {
    if (!this.models.some((model) => model.id === id)) {
      return error(404, "model_not_found", "There is no such model.");
    }
    if (method === "PUT") {
      const parsed = parseBody(body);
      this.factsSaves.push({ model: id, facts: parsed });
      if (this.refuseFactsSave) {
        const { status, code, message, detail = {} } = this.refuseFactsSave;
        return error(status, code, message, detail);
      }
      const maxOutput = parsed["max_output_tokens"];
      const vision = parsed["vision"];
      const reasoning = parsed["reasoning"];
      const levels = parsed["reasoning_levels"];
      // An absent alias clears the short name, as the daemon does.
      const alias = parsed["alias"];
      this.modelFacts = factsWithOwner(this.modelFacts, {
        ...(typeof alias === "string" ? { alias } : {}),
        max_output_tokens: typeof maxOutput === "number" ? maxOutput : null,
        vision: typeof vision === "boolean" ? vision : null,
        reasoning: typeof reasoning === "boolean" ? reasoning : null,
        reasoning_levels: Array.isArray(levels) ? levels.filter((level): level is string => typeof level === "string") : [],
      });
    } else if (method === "DELETE") {
      this.factsClears.push(id);
      this.modelFacts = factsWithOwner(this.modelFacts, {
        max_output_tokens: null,
        vision: null,
        reasoning: null,
        reasoning_levels: [],
      });
    }
    return json(200, { ...this.modelFacts, model: id });
  }

  // Saves (PUT) or clears (DELETE) the launch settings of a model, and
  // answers the settings of the model after that, as the daemon does.
  #saveSettings(method: string, id: string, body: BodyInit | null | undefined): Response {
    if (!this.models.some((model) => model.id === id)) {
      return error(404, "model_not_found", "There is no such model.");
    }
    let saved: Record<string, string | number | boolean> = {};
    if (method === "PUT") {
      const parsed = parseBody(body);
      const options =
        typeof parsed.options === "object" && parsed.options !== null
          ? (parsed.options as Record<string, string | number | boolean>)
          : {};
      this.settingsSaves.push({ model: id, options });
      if (this.refuseSettingsSave) {
        const { status, code, message, detail = {} } = this.refuseSettingsSave;
        return error(status, code, message, detail);
      }
      saved = options;
    } else {
      if (this.refuseSettingsClear) {
        const { status, code, message } = this.refuseSettingsClear;
        return error(status, code, message);
      }
      this.settingsClears.push(id);
    }
    const kept = this.modelSettings.effective.filter(
      (entry) => entry.source === SettingSourceDefaultContext && !(entry.key in saved),
    );
    this.modelSettings = {
      ...this.modelSettings,
      saved,
      saved_problems: [],
      effective: [
        ...Object.entries(saved).map(([key, value]) => ({ key, value, source: SettingSourceSaved })),
        ...kept,
      ],
    };
    return json(200, { ...this.modelSettings, model: id });
  }

  // Saves (PUT) or deletes (DELETE) a recipe of a model, and answers the
  // settings of the model after that. The refusals have the statuses, the codes
  // and the messages of the daemon.
  #recipe(method: string, id: string, name: string, body: BodyInit | null | undefined): Response {
    const model = this.models.find((entry) => entry.id === id);
    if (model === undefined) {
      return error(404, "model_not_found", "There is no such model.");
    }
    const recipes = this.modelSettings.recipes ?? [];
    const others = recipes.filter((recipe) => recipe.name !== name);
    if (method === "PUT") {
      const parsed = parseBody(body);
      const options =
        typeof parsed.options === "object" && parsed.options !== null
          ? (parsed.options as Record<string, string | number | boolean>)
          : {};
      this.recipeSaves.push({ model: id, name, options });
      if (this.refuseRecipeSave) {
        const { status, code, message, detail = {} } = this.refuseRecipeSave;
        return error(status, code, message, detail);
      }
      if (!RECIPE_NAME.test(name)) {
        return error(
          400,
          "recipe_invalid",
          "The name of a recipe must have 1 to 32 lower case letters, digits, dots or dashes, and must start and end with a letter or a digit.",
          { field: "name" },
        );
      }
      if (model.kind === ModelKindDraft) {
        return error(
          409,
          "model_is_draft",
          "This model is a draft model for speculative decoding. It runs only beside another model, so Spork does not load it alone.",
          { model: id },
        );
      }
      if (Object.keys(options).length === 0) {
        return error(400, "recipe_invalid", "A recipe needs at least one launch setting.", { field: "options" });
      }
      // others is as long as recipes only when the name is new.
      if (others.length === recipes.length && recipes.length >= RecipesMax) {
        return error(400, "recipe_invalid", `A model has ${String(RecipesMax)} recipes at most. Delete one first.`, { field: "name" });
      }
      this.modelSettings = {
        ...this.modelSettings,
        recipes: [...others, { name, options }].sort((a, b) => a.name.localeCompare(b.name)),
      };
    } else {
      this.recipeDeletes.push({ model: id, name });
      if (this.refuseRecipeDelete) {
        const { status, code, message, detail = {} } = this.refuseRecipeDelete;
        return error(status, code, message, detail);
      }
      if (others.length === recipes.length) {
        return error(404, "recipe_not_found", "The model has no recipe with this name.", { model: id, recipe: name });
      }
      this.modelSettings = { ...this.modelSettings, recipes: others };
    }
    return json(200, { ...this.modelSettings, model: id });
  }

  // Records the choice of the owner about the proposal of a model, and
  // answers the settings of the model after that, as the daemon does.
  #proposal(id: string, body: BodyInit | null | undefined): Response {
    if (!this.models.some((model) => model.id === id)) {
      return error(404, "model_not_found", "There is no such model.");
    }
    const ignored = parseBody(body).ignored === true;
    this.proposalChoices.push({ model: id, ignored });
    const { proposal, saved } = this.modelSettings;
    this.modelSettings = {
      ...this.modelSettings,
      proposal: {
        ...proposal,
        ignored,
        applies: !ignored && proposal.status === ProposalProposed && Object.keys(saved).length === 0,
      },
    };
    return json(200, { ...this.modelSettings, model: id });
  }

  #start(body: BodyInit | null | undefined): Response {
    const parsed = parseBody(body);
    this.starts.push(parsed);
    if (this.refuseStart) {
      const { status, code, message, detail = {} } = this.refuseStart;
      return error(status, code, message, detail);
    }
    if (typeof parsed["replace"] === "string" && this.instances.some((instance) => ACTIVE_STATES.includes(instance.state))) {
      return this.#queueReplacement(parsed);
    }
    const busy = this.instances.find((instance) => ACTIVE_STATES.includes(instance.state));
    if (busy) {
      return error(409, "busy", "Another instance is running. Spork runs one instance at a time.", {
        instance: busy.id,
      });
    }
    const model = this.models.find((entry) => entry.id === parsed.model);
    if (!model) {
      return error(404, "model_not_found", "There is no such model.");
    }
    const instance = fakeInstance({
      id: `i-test${String(this.starts.length).padStart(4, "0")}`,
      model: model.id,
      model_name: model.name,
      served_name: model.id,
      state: "starting",
      settings: typeof parsed.options === "object" && parsed.options !== null ? (parsed.options as Instance["settings"]) : {},
      ...(typeof parsed["recipe"] === "string" ? { recipe: parsed["recipe"] } : {}),
    });
    this.instances.unshift(instance);
    this.publish(TopicFleetInstance, instance);
    return json(202, instance);
  }

  // Answers a start that replaces the loaded instance, as internal/fleet does: the new instance waits in
  // the state queued, with the replaced instance named. Nothing is unloaded here: a test changes the
  // states with updateInstance.
  #queueReplacement(parsed: Record<string, unknown>): Response {
    const old = this.instances.find((instance) => ACTIVE_STATES.includes(instance.state));
    if (!old || old.id !== parsed["replace"] || old.state !== "ready") {
      return error(409, "busy", "Another instance is running. Spork runs one instance at a time.", {
        instance: old?.id ?? "",
      });
    }
    if (this.policy.pinned.includes(old.model) && parsed["replace_pinned"] !== true) {
      return error(409, "model_pinned", "The loaded model is pinned, so Spork does not replace it unless you confirm it. Nothing was unloaded.", {
        instance: old.id,
        model: old.model,
      });
    }
    const model = this.models.find((entry) => entry.id === parsed["model"]);
    if (!model) {
      return error(404, "model_not_found", "There is no such model.");
    }
    const instance = fakeInstance({
      id: `i-queued${String(this.starts.length).padStart(4, "0")}`,
      model: model.id,
      model_name: model.name,
      served_name: model.id,
      state: "queued",
      port: 0,
      pid: 0,
      replaces: { instance: old.id, model: old.model, model_name: old.model_name, unload: "not_started" },
      settings: typeof parsed["options"] === "object" && parsed["options"] !== null ? (parsed["options"] as Instance["settings"]) : {},
    });
    if (this.unloadBeginsAtOnce) {
      // The unload has begun before the page reads the list: the answer says "not started", the list says "started".
      this.instances.unshift({
        ...instance,
        replaces: { instance: old.id, model: old.model, model_name: old.model_name, unload: "started" },
      });
      this.updateInstance(old.id, { state: "stopping" });
      return json(202, instance);
    }
    this.instances.unshift(instance);
    this.publish(TopicFleetInstance, instance);
    return json(202, instance);
  }

  #instance(method: string, id: string, log: boolean, onlyQueued: boolean): Response {
    const index = this.instances.findIndex((instance) => instance.id === id);
    const instance = this.instances[index];
    if (!instance) {
      return error(404, "instance_not_found", "There is no such instance.");
    }
    if (log) {
      return json(200, { lines: this.logLines });
    }
    if (method === "DELETE") {
      this.stops.push(id);
      if (onlyQueued) {
        this.cancels.push(id);
      }
      if (this.refuseUnload) {
        const { status, code, message } = this.refuseUnload;
        return error(status, code, message);
      }
      // The stop limited to a queued load leaves every other state as it is, and a queued load whose unload
      // has started, as the daemon does.
      const unloading = instance.replaces?.unload !== undefined && instance.replaces.unload !== "not_started";
      if (onlyQueued && (instance.state !== "queued" || unloading)) {
        return json(200, instance);
      }
      // A cancel of a queued load: the load ends, and the replaced model is not unloaded.
      if (instance.state === "queued") {
        // The answer of a daemon whose unload has begun: nothing is canceled, and the load stays queued.
        if (this.cancelTo === "queued-started") {
          const replaces = instance.replaces;
          return json(200, replaces === undefined ? instance : { ...instance, replaces: { ...replaces, unload: "started" } });
        }
        if (this.cancelTo === "stopping") {
          const answer = json(202, this.updateInstance(id, { state: "stopping" }));
          if (this.cancelEnds) {
            setTimeout(() => this.updateInstance(id, { state: "stopped", stopped_at: "2026-01-01T00:10:00Z", stop_reason: "user" }), 0);
          }
          return answer;
        }
        return json(202, this.updateInstance(id, { state: this.cancelTo, stopped_at: "2026-01-01T00:10:00Z" }));
      }
      if (["starting", "loading", "ready"].includes(instance.state)) {
        if (this.endStops) {
          return json(202, this.updateInstance(id, { state: "stopped", stopped_at: "2026-01-01T00:10:00Z", stop_reason: "swap" }));
        }
        return json(202, this.updateInstance(id, { state: this.unloadTo }));
      }
      return json(200, instance);
    }
    return json(200, instance);
  }

  // Saves the policy, as internal/fleet does: the pinned models sorted, each once.
  #savePolicy(body: BodyInit | null | undefined): Response {
    const parsed = parseBody(body);
    this.policySaves.push(parsed);
    if (this.refusePolicy) {
      const { status, code, message, field } = this.refusePolicy;
      return error(status, code, message, { field });
    }
    const minutes = typeof parsed["idle_unload_minutes"] === "number" ? parsed["idle_unload_minutes"] : 0;
    const listed = Array.isArray(parsed["pinned"]) ? parsed["pinned"] : [];
    const pinned = listed.filter((id): id is string => typeof id === "string");
    this.policy = { idle_unload_minutes: minutes, pinned: [...new Set(pinned)].sort() };
    this.publish(TopicFleetPolicy, this.policy);
    return json(200, this.policy);
  }

  #chat(body: BodyInit | null | undefined): Response {
    if (this.chatService === "off") {
      return error(503, "not_available", "This Spork runs without the service that this route needs: chat.", {
        feature: "chat",
      });
    }
    const parsed = parseBody(body);
    this.chats.push(parsed);
    return this.chatHandler(parsed);
  }

  #ping(query: URLSearchParams): Response {
    const challenge = query.get("challenge");
    const answer: Record<string, string | boolean> = { app: "spork" };
    if (this.password !== null) {
      answer["password_sign_in"] = true;
    }
    if (challenge !== null) {
      if (!fromBase64url(challenge, 32)) {
        return error(400, "invalid_request", "The challenge parameter must hold 32 random bytes.");
      }
      answer["proof"] = "not-checked-by-the-workbench";
      const id = query.get("session");
      for (const token of this.sessions) {
        const digest = sessionDigest(token);
        if (sessionId(digest) !== id) {
          continue;
        }
        // Another program cannot make the proof. It sends one for another host.
        const host = this.mode === "impostor" ? "127.0.0.1:1" : this.host;
        answer["session_proof"] = signProof(sessionKey(digest), challenge, host);
        answer["run"] = this.run;
      }
    }
    return json(200, answer);
  }

  #controlNow(): ControlSettings {
    return { ...this.control, password_set: this.password !== null, can_change: this.localSessions };
  }

  // The refusal of a protected route for a workbench of another device, or null.
  #refuseRemote(): Response | null {
    return this.localSessions && !this.refuseLocalSession
      ? null
      : error(
          403,
          "local_session_required",
          "Only a workbench that was signed in on the machine that runs Spork can change this. Sign in there, or use the command line there.",
        );
  }

  #saveControl(body: BodyInit | null | undefined): Response {
    const refused = this.#refuseRemote();
    if (refused) {
      return refused;
    }
    const parsed = parseBody(body);
    this.controlPuts.push(parsed);
    if (this.refuseControl) {
      const { status, code, message, field } = this.refuseControl;
      return error(status, code, message, { field });
    }
    const host = typeof parsed["host"] === "string" ? parsed["host"] : "";
    const port = typeof parsed["port"] === "number" ? parsed["port"] : 0;
    // As the daemon does, an absent list keeps the saved one.
    const addresses = Array.isArray(parsed["addresses"]) ? parsed["addresses"].map(String) : this.control.addresses;
    this.control = { ...this.control, host, port, lan: host !== "127.0.0.1", addresses };
    return json(200, this.#controlNow());
  }

  #setPassword(body: BodyInit | null | undefined): Response {
    const refused = this.#refuseRemote();
    if (refused) {
      return refused;
    }
    const parsed = parseBody(body);
    const next = typeof parsed["password"] === "string" ? parsed["password"] : "";
    if ([...next].length < 12) {
      return error(400, "password_invalid", "The password has fewer than 12 characters. Use at least 12.", {
        field: "password",
      });
    }
    this.password = next;
    return new Response(null, { status: 204 });
  }

  #clearPassword(): Response {
    const refused = this.#refuseRemote();
    if (refused) {
      return refused;
    }
    this.password = null;
    return new Response(null, { status: 204 });
  }

  #events(signal: AbortSignal | undefined): Response {
    let mine: ReadableStreamDefaultController<Uint8Array> | null = null;
    const body = new ReadableStream<Uint8Array>({
      start: (controller) => {
        mine = controller;
        this.#streams.add(controller);
        controller.enqueue(
          this.#encoder.encode(
            `event: hello\ndata: ${JSON.stringify({ topic: "hello", time: "2026-01-01T00:00:00Z", data: { version: this.meta.version } })}\n\n`,
          ),
        );
      },
      cancel: () => {
        if (mine) {
          this.#streams.delete(mine);
        }
      },
    });
    signal?.addEventListener("abort", () => {
      if (mine && this.#streams.delete(mine)) {
        mine.error(new DOMException("aborted", "AbortError"));
      }
    });
    return new Response(body, { status: 200, headers: { "Content-Type": "text/event-stream" } });
  }
}
