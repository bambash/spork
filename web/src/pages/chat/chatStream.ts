// The streamed reply of the chat route. It sends one request, reads the
// server-sent events of the answer, and says how the reply ended. It holds
// the text of the reply for the caller only: nothing is stored here.

import type { ApiClient } from "../../api/client";
import { ApiError, isAbort, UnexpectedAnswerError } from "../../api/errors";
import { SseParser } from "../../api/sse";
import {
  ChatStreamDone,
  ReasoningLevelNone,
  type ChatMessage,
  type ChatPromptProgress,
  type ChatRequest,
  type ConversationSettings,
} from "../../api/types.gen";

/** How a reply ended. */
export type ChatOutcome =
  /** The stream ended with [DONE]. speed is in tokens per second, or null when it cannot be known. */
  | { readonly kind: "done"; readonly finishReason: string | null; readonly speed: number | null }
  /** The user stopped it. */
  | { readonly kind: "stopped" }
  /** The stream ended or broke before [DONE]. */
  | { readonly kind: "cut" }
  /** The request was refused, or the engine sent an error. */
  | { readonly kind: "failed"; readonly error: unknown };

/** What one chunk says, read with care: the data comes from an engine. */
export interface ChunkReading {
  readonly content: string | null;
  /**
   * The new part of the thinking. Engines put it in delta.reasoning_content
   * or in delta.reasoning. When a chunk has both, reasoning_content wins, so
   * the same text never counts twice.
   */
  readonly reasoning: string | null;
  readonly finishReason: string | null;
  readonly completionTokens: number | null;
  readonly fault: { readonly message: string; readonly code: string } | null;
  /** How much of the prompt the engine has read, or null when the chunk does not say. */
  readonly progress: ChatPromptProgress | null;
}

// Reads one count of a report: a finite number that is not negative.
function countOf(value: unknown): number | null {
  return typeof value === "number" && Number.isFinite(value) && value >= 0 ? value : null;
}

/**
 * Reads the report of the prompt. It returns null when a field is missing or
 * is not a count, when the total is 0, or when a count is above the total.
 * Such a report cannot be right, so the page keeps the waiting line.
 */
export function progressOf(value: unknown): ChatPromptProgress | null {
  const total = countOf(fieldOf(value, "total"));
  const cache = countOf(fieldOf(value, "cache"));
  const processed = countOf(fieldOf(value, "processed"));
  const timeMS = countOf(fieldOf(value, "time_ms"));
  if (total === null || total === 0 || cache === null || processed === null || timeMS === null) {
    return null;
  }
  if (cache > total || processed > total) {
    return null;
  }
  return { total, cache, processed, time_ms: timeMS };
}

// Reads one key of a value that is not yet known to be an object.
function fieldOf(value: unknown, key: string): unknown {
  if (typeof value !== "object" || value === null || !(key in value)) {
    return undefined;
  }
  return Reflect.get(value, key);
}

/** Reads one parsed chunk. Any field of the wrong type counts as missing. */
export function readChunk(value: unknown): ChunkReading {
  const empty: ChunkReading = {
    content: null,
    reasoning: null,
    finishReason: null,
    completionTokens: null,
    fault: null,
    progress: null,
  };
  if (typeof value !== "object" || value === null) {
    return empty;
  }
  const error = fieldOf(value, "error");
  const message = fieldOf(error, "message");
  if (typeof message === "string") {
    const code = fieldOf(error, "code");
    return { ...empty, fault: { message, code: typeof code === "string" ? code : "" } };
  }
  const choices = fieldOf(value, "choices");
  const choice: unknown = Array.isArray(choices) ? choices[0] : undefined;
  const delta = fieldOf(choice, "delta");
  const content = fieldOf(delta, "content");
  const reasoningContent = fieldOf(delta, "reasoning_content");
  const reasoning = fieldOf(delta, "reasoning");
  const finish = fieldOf(choice, "finish_reason");
  const usage = fieldOf(value, "usage");
  const tokens = fieldOf(usage, "completion_tokens");
  return {
    content: typeof content === "string" ? content : null,
    reasoning:
      typeof reasoningContent === "string" && reasoningContent !== ""
        ? reasoningContent
        : typeof reasoning === "string"
          ? reasoning
          : null,
    finishReason: typeof finish === "string" ? finish : null,
    completionTokens: typeof tokens === "number" && Number.isFinite(tokens) && tokens >= 0 ? tokens : null,
    fault: null,
    progress: progressOf(fieldOf(value, "prompt_progress")),
  };
}

/**
 * The speed of generation: the tokens after the first, over the time from
 * the first to the last chunk with thinking or text. The token count is the
 * engine's completion_tokens, which counts the thinking too. Null when the
 * engine gives no count, or when the reply is too short to measure.
 */
export function speedOf(tokens: number | null, first: number | null, last: number | null): number | null {
  if (tokens === null || tokens < 2 || first === null || last === null || last <= first) {
    return null;
  }
  return (tokens - 1) / ((last - first) / 1000);
}

/**
 * Builds the request for the instance with this served name. A setting that
 * has no value is left out, so the model chooses it. A temperature of 0 is sent.
 * The effort "none" is sent only when thinking is off and the instance takes
 * it. With thinking on, the request has no thinking field, as before.
 */
export function chatRequest(
  model: string,
  messages: readonly ChatMessage[],
  settings: ConversationSettings,
  progress = false,
  thinkingSwitch = false,
): ChatRequest {
  return {
    model,
    messages: [...messages],
    stream: true,
    stream_options: { include_usage: true },
    ...(settings.temperature === null ? {} : { temperature: settings.temperature }),
    ...(settings.max_tokens === null ? {} : { max_tokens: settings.max_tokens }),
    // Sent only when the instance takes the field, so no other engine gets it.
    ...(progress ? { return_progress: true } : {}),
    ...(settings.thinking_off && thinkingSwitch ? { reasoning_effort: ReasoningLevelNone } : {}),
  };
}

const THINK_OPEN = "<think>";
const THINK_CLOSE = "</think>";

/** A reply split into the thinking and the text of the reply. */
export interface ReplyParts {
  readonly thinking: string;
  readonly reply: string;
}

/**
 * Splits a reply whose text starts with a <think> block into the thinking and
 * the reply. Some engines send the thinking of a model in the text itself.
 * While the block is open, all the text so far is thinking. A text that can
 * still become the opening tag counts as neither, so the tag never shows.
 */
export function splitThinking(text: string): ReplyParts {
  const start = text.trimStart();
  if (start.length < THINK_OPEN.length) {
    return start !== "" && THINK_OPEN.startsWith(start) ? { thinking: "", reply: "" } : { thinking: "", reply: text };
  }
  if (!start.startsWith(THINK_OPEN)) {
    return { thinking: "", reply: text };
  }
  const body = start.slice(THINK_OPEN.length);
  const end = body.indexOf(THINK_CLOSE);
  if (end === -1) {
    return { thinking: body.trim(), reply: "" };
  }
  return { thinking: body.slice(0, end).trim(), reply: body.slice(end + THINK_CLOSE.length).trimStart() };
}

/** Options of one streamed reply. */
export interface StreamChatOptions {
  readonly client: ApiClient;
  readonly request: ChatRequest;
  readonly signal: AbortSignal;
  /** Called with each new piece of the reply. */
  readonly onText: (text: string) => void;
  /** Called with each new piece of the thinking, when the engine sends it in its own field. */
  readonly onThinking?: (text: string) => void;
  /** Called with each report of the prompt, until the first text or thinking. */
  readonly onProgress?: (progress: ChatPromptProgress) => void;
  /** The clock in milliseconds. Tests give their own. */
  readonly now: () => number;
}

/** Sends the request and reads the streamed reply. It never throws. */
export async function streamChat(options: StreamChatOptions): Promise<ChatOutcome> {
  const { client, request, signal, onText, onThinking, onProgress, now } = options;
  let response: Response;
  try {
    response = await client.stream("chatCompletions", { body: request, signal });
  } catch (error) {
    return signal.aborted || isAbort(error) ? { kind: "stopped" } : { kind: "failed", error };
  }
  const body = response.body;
  if (!body) {
    return { kind: "cut" };
  }
  const reader = body.getReader();
  // The body is cancelled on abort, so the connection closes at once.
  const cancel = (): void => void reader.cancel().catch(() => {});
  signal.addEventListener("abort", cancel);
  if (signal.aborted) {
    cancel();
  }

  let done = false;
  let fault: unknown = null;
  let finish: string | null = null;
  let tokens: number | null = null;
  let first: number | null = null;
  let last: number | null = null;
  const parser = new SseParser((event) => {
    if (done || fault !== null) {
      return;
    }
    if (event.data === ChatStreamDone) {
      done = true;
      return;
    }
    let value: unknown;
    try {
      value = JSON.parse(event.data);
    } catch {
      fault = new UnexpectedAnswerError(200);
      return;
    }
    const reading = readChunk(value);
    if (reading.fault) {
      fault = new ApiError(200, reading.fault.code, reading.fault.message, {});
      return;
    }
    if (reading.progress !== null && first === null) {
      onProgress?.(reading.progress);
    }
    // The clock starts at the first token of either kind: the engine's count
    // of completion tokens holds the thinking too.
    if (reading.reasoning !== null && reading.reasoning !== "") {
      const at = now();
      first ??= at;
      last = at;
      onThinking?.(reading.reasoning);
    }
    if (reading.content !== null && reading.content !== "") {
      const at = now();
      first ??= at;
      last = at;
      onText(reading.content);
    }
    if (reading.finishReason !== null) {
      finish = reading.finishReason;
    }
    if (reading.completionTokens !== null) {
      tokens = reading.completionTokens;
    }
  });

  try {
    while (!done && fault === null) {
      const { value, done: ended } = await reader.read();
      if (ended) {
        break;
      }
      parser.push(value);
    }
  } catch {
    // A broken connection, or a line too long for the parser.
    return signal.aborted ? { kind: "stopped" } : { kind: "cut" };
  } finally {
    signal.removeEventListener("abort", cancel);
    if (done || fault !== null) {
      // The rest of the body is not needed.
      cancel();
    }
  }

  if (signal.aborted) {
    return { kind: "stopped" };
  }
  if (fault !== null) {
    return { kind: "failed", error: fault };
  }
  if (!done) {
    return { kind: "cut" };
  }
  return { kind: "done", finishReason: finish, speed: speedOf(tokens, first, last) };
}
