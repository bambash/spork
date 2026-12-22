// The conversation of the chat page, as a plain object outside React. It
// streams the replies, keeps the exchanges, and saves the conversation to the
// daemon. React reads it through useSyncExternalStore. It outlives the
// component, so a reply that ends after the person leaves the page is saved.

import type { ApiClient } from "../../api/client";
import { ApiError } from "../../api/errors";
import {
  CodeChatHistoryOff,
  CodeChatNotFound,
  CodeChatRevisionStale,
  CodeChatStoreFull,
  CodeChatTooLarge,
  type Conversation,
  type ConversationCreateRequest,
  type ConversationSaveRequest,
  type ConversationSettings,
  type ChatPromptProgress,
  type ConversationSummary,
  type Instance,
} from "../../api/types.gen";
import { NO_SETTINGS, sameSettings } from "./chatSettings";
import { chatRequest, streamChat, type ChatOutcome } from "./chatStream";
import { historyOf, type Exchange } from "./exchange";
import type { FrameScheduler } from "./replyReader";
import { exchangesOf, isConversationId, messagesOf, titleOf } from "./stored";

// A write that gets no answer must end, or the next one never starts.
const WRITE_WAIT_MS = 30_000;
// A load of a stored conversation ends too, or the page never leaves a reload.
const LOAD_WAIT_MS = 30_000;

/** Why the page does not save, and what the person can do about it. */
export type SaveTrouble =
  /** Another window changed the conversation, so this page writes nothing until it loads it again. */
  | { readonly kind: "changed"; readonly error: unknown }
  /** Another window deleted the conversation. */
  | { readonly kind: "deleted" | "full" | "tooLarge" | "off" }
  /** The save failed for another reason, or got no answer. */
  | { readonly kind: "failed"; readonly error: unknown };

/** The state of the load of a stored conversation. */
export type LoadState =
  | { readonly kind: "ready" | "loading" | "notFound" }
  | { readonly kind: "failed"; readonly error: unknown };

/** What the page shows of the conversation. */
export interface ChatSessionState {
  /** The ID that the daemon gave, or null before the first save. */
  readonly id: string | null;
  readonly title: string;
  /** The name of the model that the last message went to, or an empty string. Every save stores it. */
  readonly model: string;
  /** The settings of the conversation. A message counts them from the time it is sent. */
  readonly settings: ConversationSettings;
  readonly exchanges: readonly Exchange[];
  readonly streaming: boolean;
  /** How much of the prompt the engine has read, as it reported it. Null when it says nothing, and from the first word on. */
  readonly reading: ChatPromptProgress | null;
  readonly load: LoadState;
  /** True while the page loads the stored conversation again. A message sent now would be lost, so none is taken. */
  readonly reloading: boolean;
  /** True while a write runs: a save, a rename, or the first save of a new conversation. */
  readonly writing: boolean;
  readonly trouble: SaveTrouble | null;
}

/** The model that gets a message. */
export type ChatTarget = Pick<Instance, "served_name" | "model_name" | "reports_prompt_progress" | "thinking_switch">;

/** The options of a session. */
export interface ChatSessionOptions {
  readonly client: ApiClient;
  /** The clock in milliseconds, for the speed. */
  readonly now: () => number;
  /** Runs the update of a streamed reply on a frame. */
  readonly frame: FrameScheduler;
  /** The ID in the address, or null for a new conversation. */
  readonly id: string | null;
  /** The title when the first message has no text that a title can hold. */
  readonly untitled: string;
}

/** Maps a refused save to the trouble that the page shows. */
export function troubleOf(error: unknown): SaveTrouble {
  if (error instanceof ApiError) {
    switch (error.code) {
      case CodeChatRevisionStale:
        return { kind: "changed", error: null };
      case CodeChatNotFound:
        return { kind: "deleted" };
      case CodeChatStoreFull:
        return { kind: "full" };
      case CodeChatTooLarge:
      case "body_too_large":
        return { kind: "tooLarge" };
      case CodeChatHistoryOff:
        return { kind: "off" };
    }
  }
  return { kind: "failed", error };
}

// The text that a reply received and that has not yet reached the state.
interface Buffered {
  readonly id: number;
  text: string;
  thinking: string;
}

function isNotFound(error: unknown): boolean {
  return error instanceof ApiError && error.code === CodeChatNotFound;
}

/** One conversation: its exchanges, the reply that streams, and its saves. */
export class ChatSession {
  readonly #client: ApiClient;
  readonly #now: () => number;
  readonly #frame: FrameScheduler;
  readonly #untitled: string;
  readonly #listeners = new Set<() => void>();
  #state: ChatSessionState;
  #keep = false;
  // The revision that the daemon last gave. A save names it.
  #revision = 0;
  #nextId = 0;
  #controller: AbortController | null = null;
  #buffered: Buffered | null = null;
  // The newest report of the prompt, which the next frame shows until the first text.
  #progress: ChatPromptProgress | null = null;
  #cancelFrame: (() => void) | null = null;
  #running: Promise<void> = Promise.resolve();
  #loading = false;
  // The saves that are wanted, and the one that is written. One write runs at a time.
  #wanted = 0;
  #written = 0;
  #writing: Promise<void> | null = null;
  #discarded = false;

  constructor(options: ChatSessionOptions) {
    this.#client = options.client;
    this.#now = options.now;
    this.#frame = options.frame;
    this.#untitled = options.untitled;
    const { id } = options;
    let load: LoadState = { kind: "ready" };
    if (id !== null) {
      load = isConversationId(id) ? { kind: "loading" } : { kind: "notFound" };
    }
    this.#state = {
      id,
      title: "",
      model: "",
      settings: NO_SETTINGS,
      exchanges: [],
      streaming: false,
      reading: null,
      load,
      reloading: false,
      writing: false,
      trouble: null,
    };
  }

  /** The state, for useSyncExternalStore. */
  readonly getState = (): ChatSessionState => this.#state;

  /** Adds a listener of the state. Returns the removal. */
  readonly subscribe = (listener: () => void): (() => void) => {
    this.#listeners.add(listener);
    return () => {
      this.#listeners.delete(listener);
    };
  };

  /** Tells the session whether the daemon keeps conversations. It writes nothing until this is true. */
  setKeep(keep: boolean): void {
    this.#keep = keep;
    const { trouble } = this.#state;
    if (!keep && trouble !== null && trouble.kind !== "changed" && trouble.kind !== "deleted") {
      this.#set({ trouble: null });
    }
    this.#pump();
  }

  /**
   * Sets the settings of the conversation. A stored conversation saves them at
   * once. Before its first message there is no stored conversation, so the
   * first save holds them. Nothing changes while the conversation loads, or
   * while it reloads, and the same values save nothing.
   */
  setSettings(settings: ConversationSettings): void {
    if (this.#state.load.kind !== "ready" || this.#state.reloading || sameSettings(this.#state.settings, settings)) {
      return;
    }
    this.#set({ settings });
    // A write that runs may be the first POST, which has no ID yet. The save counts the change for the write
    // after it, so the newest values are sent once that write ends.
    if (this.#state.id !== null || this.#writing !== null) {
      this.#save();
    }
  }

  /** Sends a message and streams its reply. A message that replaces an exchange takes its place. */
  send(prompt: string, target: ChatTarget, replaces?: number): Promise<void> {
    const text = prompt.trim();
    if (text === "" || this.#state.streaming || this.#state.reloading || this.#state.load.kind !== "ready") {
      return Promise.resolve();
    }
    this.#running = this.#reply(text, target, replaces);
    return this.#running;
  }

  async #reply(text: string, target: ChatTarget, replaces: number | undefined): Promise<void> {
    const kept = this.#state.exchanges.filter((exchange) => exchange.id !== replaces);
    // The settings of the message are the ones in force when it is sent.
    const { settings } = this.#state;
    const messages = historyOf(kept, text, settings.instructions);
    const id = this.#nextId;
    this.#nextId += 1;
    const controller = new AbortController();
    this.#controller = controller;
    // A title that the page made follows its message, so an edit of the only message makes it again.
    // A title that the person gave stays.
    const replaced = this.#state.exchanges.find((exchange) => exchange.id === replaces);
    const automatic =
      this.#state.title === "" ||
      (kept.length === 0 && replaced !== undefined && this.#state.title === titleOf(replaced.prompt, this.#untitled));
    const title = automatic ? titleOf(text, this.#untitled) : this.#state.title;
    this.#set({
      title,
      model: target.model_name,
      exchanges: [
        ...kept,
        { id, prompt: text, modelName: target.model_name, thinking: "", text: "", outcome: "streaming" },
      ],
      streaming: true,
    });
    // The first message makes the conversation at once, beside the request.
    if (this.#state.id === null) {
      this.#save();
    }
    const outcome: ChatOutcome = await streamChat({
      client: this.#client,
      request: chatRequest(target.served_name, messages, settings, target.reports_prompt_progress, target.thinking_switch),
      signal: controller.signal,
      now: this.#now,
      onText: (piece) => this.#receive(id, "text", piece),
      onThinking: (piece) => this.#receive(id, "thinking", piece),
      onProgress: (progress) => {
        this.#progress = progress;
        this.#schedule();
      },
    });
    // Every outcome shows the whole text, so no frame is needed for the last of it.
    this.#flush();
    this.#controller = null;
    this.#update(id, (exchange) => ({ ...exchange, outcome }));
    this.#progress = null;
    this.#set({ streaming: false, reading: null });
    this.#save();
  }

  // The text joins its exchange on the next frame, or at once when the reply ends.
  #receive(id: number, kind: "text" | "thinking", piece: string): void {
    const pending = this.#buffered ?? { id, text: "", thinking: "" };
    this.#buffered = pending;
    pending[kind] += piece;
    this.#schedule();
  }

  #schedule(): void {
    this.#cancelFrame ??= this.#frame(() => {
      this.#cancelFrame = null;
      this.#flush();
    });
  }

  // Moves the buffered text into its exchange, and cancels the frame that was to do it. With no text
  // buffered, the newest report of the prompt is what the page shows.
  #flush(): void {
    const next = this.#buffered;
    this.#buffered = null;
    this.#cancelFrame?.();
    this.#cancelFrame = null;
    if (next === null) {
      this.#set({ reading: this.#progress });
      return;
    }
    // The first word ends the reading, so no report is shown after it.
    this.#progress = null;
    this.#update(next.id, (exchange) => ({
      ...exchange,
      text: exchange.text + next.text,
      thinking: exchange.thinking + next.thinking,
    }));
    this.#set({ reading: null });
  }

  #update(id: number, change: (exchange: Exchange) => Exchange): void {
    this.#set({ exchanges: this.#state.exchanges.map((exchange) => (exchange.id === id ? change(exchange) : exchange)) });
  }

  #set(change: Partial<ChatSessionState>): void {
    this.#state = { ...this.#state, ...change };
    for (const listener of [...this.#listeners]) {
      listener();
    }
  }

  /** Stops the reply that runs. The reply then ends as stopped, and it is saved. */
  stop(): void {
    this.#controller?.abort();
  }

  /** Stops the reply, and resolves when it is saved. The session can still be used. */
  async close(): Promise<void> {
    this.stop();
    this.#flush();
    await this.#running;
    while (this.#writing !== null) {
      await this.#writing;
    }
  }

  /** The conversation was deleted here. It is not saved again. */
  discard(): void {
    this.#discarded = true;
    this.stop();
  }

  /** Tries the refused save again. */
  saveAgain(): void {
    this.#save();
  }

  /**
   * Renames the open conversation. It waits for the write that runs, so the
   * revision it sends is the last one. It rejects, and keeps the old title,
   * when the daemon refuses the write.
   */
  async rename(title: string): Promise<void> {
    const { id, load, reloading } = this.#state;
    // The messages on the page are the conversation only when it is loaded. Otherwise a rename would empty it.
    if (id === null || load.kind !== "ready" || reloading || !this.#keep || this.#discarded) {
      throw new Error("the conversation is not ready to rename");
    }
    while (this.#writing !== null) {
      await this.#writing;
    }
    const write = this.#putTitle(id, title);
    // The slot never rejects. close() awaits it, and a refused rename must not stop the page from loading.
    this.#writing = write.then(
      () => undefined,
      () => undefined,
    );
    this.#set({ writing: true });
    try {
      await write;
    } finally {
      this.#writing = null;
      this.#set({ writing: false });
      this.#pump();
    }
  }

  async #putTitle(id: string, title: string): Promise<void> {
    const { exchanges } = this.#state;
    const request = {
      revision: this.#revision,
      title,
      model: this.#state.model,
      settings: this.#state.settings,
      messages: messagesOf(exchanges),
    } satisfies ConversationSaveRequest;
    const saved = await this.#client.request<ConversationSummary>("PUT", `/chats/${encodeURIComponent(id)}`, {
      body: request,
      timeoutMs: WRITE_WAIT_MS,
    });
    this.#revision = saved.revision;
    this.#set({ title: saved.title });
  }

  /** Saves what the page shows as a new conversation, after a delete or a change in another window. */
  keepAsNew(): void {
    const kind = this.#state.trouble?.kind;
    // A reload in flight would answer after the new conversation and mix the two copies.
    if ((kind !== "deleted" && kind !== "changed") || this.#state.reloading) {
      return;
    }
    this.#revision = 0;
    this.#set({ id: null, trouble: null });
    this.#save();
  }

  /** The list names a revision of this conversation. A newer one was saved elsewhere. */
  noticeRevision(revision: number): void {
    if (
      this.#writing === null &&
      this.#state.load.kind === "ready" &&
      this.#state.id !== null &&
      this.#state.trouble === null &&
      revision > this.#revision
    ) {
      this.#set({ trouble: { kind: "changed", error: null } });
    }
  }

  /** Loads the stored conversation of the ID. Loading again replaces the messages on the page. */
  async load(): Promise<void> {
    const { id } = this.#state;
    if (id === null || !isConversationId(id) || this.#loading) {
      return;
    }
    this.#loading = true;
    const again = this.#state.load.kind === "ready";
    if (!again) {
      this.#set({ load: { kind: "loading" } });
    } else {
      this.#set({ reloading: true });
    }
    try {
      const answer = await this.#client.request<Conversation>("GET", `/chats/${encodeURIComponent(id)}`, {
        timeoutMs: LOAD_WAIT_MS,
      });
      this.#revision = answer.revision;
      const exchanges = exchangesOf(answer, this.#nextId);
      this.#nextId += exchanges.length;
      this.#written = this.#wanted;
      this.#set({
        title: answer.title,
        model: answer.model,
        settings: answer.settings,
        exchanges,
        load: { kind: "ready" },
        trouble: null,
      });
    } catch (error) {
      if (again) {
        this.#set({ trouble: isNotFound(error) ? { kind: "deleted" } : { kind: "changed", error } });
      } else {
        this.#set({ load: isNotFound(error) ? { kind: "notFound" } : { kind: "failed", error } });
      }
    } finally {
      this.#loading = false;
      this.#set({ reloading: false });
    }
  }

  #maySave(): boolean {
    const kind = this.#state.trouble?.kind;
    return this.#keep && !this.#discarded && kind !== "changed" && kind !== "deleted";
  }

  #save(): void {
    this.#wanted += 1;
    this.#pump();
  }

  #pump(): void {
    if (this.#writing === null && this.#wanted !== this.#written && this.#maySave()) {
      this.#writing = this.#drain();
      this.#set({ writing: true });
    }
  }

  // The first write waits at least one turn, so #writing is set before the end of the loop clears it.
  async #drain(): Promise<void> {
    while (this.#wanted !== this.#written && this.#maySave()) {
      const at = this.#wanted;
      try {
        await this.#write();
        this.#written = at;
        if (this.#state.trouble !== null) {
          this.#set({ trouble: null });
        }
      } catch (error) {
        this.#set({ trouble: troubleOf(error) });
        // A change that came during the write is tried once more. The same state is not sent twice.
        if (this.#wanted === at) {
          break;
        }
      }
    }
    this.#writing = null;
    this.#set({ writing: false });
  }

  // Sends the state of the exchanges: a POST for a new conversation, a PUT with the revision otherwise.
  async #write(): Promise<void> {
    const { id, title, model, settings, exchanges } = this.#state;
    const messages = messagesOf(exchanges);
    if (id === null) {
      const request = { title, model, settings, messages } satisfies ConversationCreateRequest;
      const made = await this.#client.request<ConversationSummary>("POST", "/chats", {
        body: request,
        timeoutMs: WRITE_WAIT_MS,
      });
      this.#revision = made.revision;
      this.#set({ id: made.id });
      return;
    }
    const request = { revision: this.#revision, title, model, settings, messages } satisfies ConversationSaveRequest;
    const saved = await this.#client.request<ConversationSummary>("PUT", `/chats/${encodeURIComponent(id)}`, {
      body: request,
      timeoutMs: WRITE_WAIT_MS,
    });
    this.#revision = saved.revision;
  }
}
