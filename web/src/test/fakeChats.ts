// The conversation store of the fake daemon, in front of its other routes. It
// answers the routes of /api/v1/chats and /api/v1/settings/chat with the
// codes and the statuses of the daemon, and publishes the chats topic after
// each change. Every other route goes on to the fake daemon.

import type { Fetch } from "../api/client";
import type {
  ChatSettings,
  Conversation,
  ConversationCreateRequest,
  ConversationList,
  ConversationSaveRequest,
  ConversationSummary,
} from "../api/types.gen";
import type { FakeDaemon } from "./fakeDaemon";

const STAMP = "2026-01-01T00:00:00Z";

/** One request that reached the store. The body is parsed, or undefined. */
export interface ChatRequestRecord {
  readonly method: string;
  readonly path: string;
  readonly body: unknown;
}

/** A refusal that the next write gets. */
export interface WriteRefusal {
  readonly status: number;
  readonly code: string;
  readonly message: string;
}

function json(status: number, value: unknown): Response {
  return new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
}

function error(status: number, code: string, message: string, detail: Record<string, unknown> = {}): Response {
  return json(status, { error: { code, message, detail } });
}

function parse(body: BodyInit | null | undefined): unknown {
  if (typeof body !== "string") {
    return undefined;
  }
  try {
    return JSON.parse(body) as unknown;
  } catch {
    return undefined;
  }
}

function summaryOf(conversation: Conversation): ConversationSummary {
  return {
    id: conversation.id,
    title: conversation.title,
    model: conversation.model,
    created_at: conversation.created_at,
    updated_at: conversation.updated_at,
    revision: conversation.revision,
  };
}

/** The conversation store of the fake daemon. */
export class FakeChats {
  /** Whether the daemon keeps conversations: the setting chat.keep_history. */
  keep = true;
  /** The stored conversations, by ID. */
  readonly conversations = new Map<string, Conversation>();
  /** Every request to these routes, in order. */
  readonly requests: ChatRequestRecord[] = [];
  /** The writes get this refusal, until the test sets it back to null. Null for none. */
  refuseWrite: WriteRefusal | null = null;
  /** How many writes the refusal takes. The rest of the writes go through. */
  refuseWriteTimes = Number.POSITIVE_INFINITY;
  /** The next write waits for this promise, and the hold is cleared after that write. */
  writeHold: Promise<void> | null = null;
  /** The next read of one conversation waits for this promise, and the hold is cleared after that read. */
  readHold: Promise<void> | null = null;
  /** The fetch function: these routes here, every other route in the fake daemon. */
  readonly fetch: Fetch;
  readonly #daemon: FakeDaemon;
  #counter = 0;

  /** Adds the "chats" feature to the daemon, so the page asks for the store. */
  constructor(daemon: FakeDaemon) {
    this.#daemon = daemon;
    daemon.meta = { ...daemon.meta, features: [...daemon.meta.features, "chats"] };
    this.fetch = (input, init) => this.#route(input, init);
  }

  /** Adds a stored conversation with invented text. Its ID comes from a counter. */
  add(change: Partial<Conversation> = {}): Conversation {
    this.#counter += 1;
    const id = `c-${this.#counter.toString(16).padStart(16, "0")}`;
    const conversation: Conversation = {
      title: "Invented conversation",
      model: "",
      created_at: STAMP,
      updated_at: STAMP,
      revision: 1,
      settings: { instructions: "", temperature: null, max_tokens: null, thinking_off: false },
      messages: [],
      ...change,
      id,
    };
    this.conversations.set(id, conversation);
    return conversation;
  }

  /** Changes a conversation as another window would: its revision goes up, and the event follows. */
  changeElsewhere(id: string, change: Partial<Conversation>): void {
    const current = this.conversations.get(id);
    if (current === undefined) {
      throw new Error("no such conversation in the fake store");
    }
    this.conversations.set(id, { ...current, ...change, id, revision: current.revision + 1 });
    this.#publish(id);
  }

  /** Sets the setting, with its event. */
  setKeep(keep: boolean): void {
    this.keep = keep;
    this.#publish("");
  }

  /** Every request that was not a read, in order. */
  writes(): ChatRequestRecord[] {
    return this.requests.filter((request) => request.method !== "GET");
  }

  #publish(id: string): void {
    this.#daemon.publish("chats", { id });
  }

  async #route(input: string, init: RequestInit): Promise<Response> {
    const url = new URL(input, "http://workbench.invalid");
    const path = url.pathname;
    if (!path.startsWith("/api/v1/chats") && path !== "/api/v1/settings/chat") {
      return this.#daemon.fetch(input, init);
    }
    const method = init.method ?? "GET";
    const bearer = /^Bearer (.+)$/.exec(new Headers(init.headers).get("Authorization") ?? "")?.[1] ?? null;
    if (bearer === null || this.#daemon.sessionOf(bearer) === null) {
      return error(401, "unauthorized", "This request has no valid sign-in.");
    }
    const body = parse(init.body);
    this.requests.push({ method, path, body });
    const id = decodeURIComponent(path.slice("/api/v1/chats/".length));

    if (path === "/api/v1/settings/chat") {
      if (method === "PUT") {
        const next = body as { keep_history?: unknown } | undefined;
        if (typeof next?.keep_history !== "boolean") {
          return error(400, "invalid_request", "The setting needs keep_history.");
        }
        this.setKeep(next.keep_history);
      }
      return json(200, this.#settings());
    }
    if (path === "/api/v1/chats") {
      if (method === "GET") {
        const list: ConversationList = {
          chats: this.keep ? [...this.conversations.values()].map(summaryOf) : [],
          keep_history: this.keep,
        };
        return json(200, list);
      }
      if (method === "DELETE") {
        this.conversations.clear();
        this.#publish("");
        return new Response(null, { status: 204 });
      }
      return this.#create(body);
    }
    if (method === "GET") {
      const hold = this.readHold;
      this.readHold = null;
      if (hold !== null) {
        await hold;
      }
      const found = this.conversations.get(id);
      return found === undefined ? error(404, "chat_not_found", "No conversation has this ID.") : json(200, found);
    }
    if (method === "DELETE") {
      if (!this.conversations.delete(id)) {
        return error(404, "chat_not_found", "No conversation has this ID.");
      }
      this.#publish(id);
      return new Response(null, { status: 204 });
    }
    return this.#replace(id, body);
  }

  #settings(): ChatSettings {
    return { keep_history: this.keep, stored: this.conversations.size };
  }

  // The next write waits for the hold. The hold is used once.
  async #refusal(): Promise<Response | null> {
    const hold = this.writeHold;
    this.writeHold = null;
    if (hold !== null) {
      await hold;
    }
    if (this.refuseWrite !== null && this.refuseWriteTimes > 0) {
      this.refuseWriteTimes -= 1;
      return error(this.refuseWrite.status, this.refuseWrite.code, this.refuseWrite.message);
    }
    return this.keep ? null : error(409, "chat_history_off", "Keep conversations is off in Settings.");
  }

  async #create(body: unknown): Promise<Response> {
    const refused = await this.#refusal();
    if (refused !== null) {
      return refused;
    }
    const request = body as Partial<ConversationCreateRequest> | undefined;
    if (typeof request?.title !== "string" || /\p{Cc}/u.test(request.title)) {
      return error(400, "invalid_request", "The title has a control character.");
    }
    // A create without settings sets none, as the daemon does.
    const conversation = this.add({
      title: request.title,
      model: request.model ?? "",
      settings: request.settings ?? { instructions: "", temperature: null, max_tokens: null, thinking_off: false },
      messages: request.messages ?? [],
      created_at: STAMP,
      updated_at: STAMP,
    });
    this.#publish(conversation.id);
    return json(201, summaryOf(conversation));
  }

  async #replace(id: string, body: unknown): Promise<Response> {
    const refused = await this.#refusal();
    if (refused !== null) {
      return refused;
    }
    const current = this.conversations.get(id);
    if (current === undefined) {
      return error(404, "chat_not_found", "No conversation has this ID.");
    }
    const save = body as Partial<ConversationSaveRequest> | undefined;
    if (save?.revision !== current.revision) {
      return error(409, "chat_revision_stale", "The conversation changed. Load it again.", {
        revision: current.revision,
      });
    }
    if (typeof save.title !== "string" || /\p{Cc}/u.test(save.title)) {
      return error(400, "invalid_request", "The title has a control character.");
    }
    const next: Conversation = {
      ...current,
      title: save.title,
      model: save.model ?? "",
      // A save without settings keeps the stored ones, as the daemon does.
      settings: save.settings ?? current.settings,
      messages: save.messages ?? [],
      // A save is a change now, so the list files it under the day of the change.
      updated_at: new Date().toISOString(),
      revision: current.revision + 1,
    };
    this.conversations.set(id, next);
    this.#publish(id);
    return json(200, summaryOf(next));
  }
}
