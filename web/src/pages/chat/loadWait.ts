// A message that waits for its model. The page keeps one wait for the open
// conversation. The wait ends when the message is sent, when the person stops
// it, or when the page moves to another conversation. The instance list says
// how the load goes; this file only reads it.

import { InstanceFailed, InstanceReady, InstanceStopped, type Instance, type Model } from "../../api/types.gen";
import type { Translate } from "../../strings";
import { isActive, readyInstance } from "../serve/fleet";
import { replacedNoteOf, type LoadFailure, type ModelLoad } from "../serve/swap";
import { rowStateOf, type RowState } from "../models/rows";

/** A message that waits for its model. */
export interface Outgoing {
  readonly text: string;
  /** The exchange that the message replaces. */
  readonly replaces?: number;
  /** Where the text also is: the draft, the edit, or an exchange of the log. */
  readonly from: "draft" | "edit" | "exchange";
}

/** The wait of the open conversation for the model of a message. */
export interface LoadWait {
  /** The key of the conversation, as in OpenChat. */
  readonly key: number;
  readonly model: Pick<Model, "id" | "name">;
  readonly message: Outgoing;
  /** The instance to follow, as the answer gave it. Null until the answer. */
  readonly instance: Instance | null;
  /** True when this page asked for the load. Stop cancels it only while it waits behind the running model. */
  readonly started: boolean;
  /** True once the instance list held the instance. */
  readonly seen: boolean;
  /** True once the person pressed Stop. The message is then never sent. */
  readonly stopped: boolean;
  /**
   * The cancel that a Stop owes. "due": the start has answered, and the page reads the list to decide.
   * "sent": the page sent the cancel of this instance. "none": no cancel is owed, and none was sent.
   */
  readonly cancel: "none" | "due" | "sent";
}

/** What the page shows of a wait. */
export type WaitView =
  | { readonly kind: "waiting"; readonly state: RowState }
  | { readonly kind: "ready"; readonly instance: Instance }
  | { readonly kind: "refused"; readonly failure: LoadFailure }
  | { readonly kind: "failed"; readonly instance: Instance }
  | { readonly kind: "stopped"; readonly instance: Instance | null }
  /** A stop before the answer of the start: the answer has not come yet. */
  | { readonly kind: "stopping" }
  /** The load was in the list and is gone now: the daemon ended it. */
  | { readonly kind: "gone" };

/**
 * Returns what the page shows of a wait. The first rule that holds decides.
 * A missing answer of the start alone proves nothing: the list decides.
 */
export function waitView(
  wait: LoadWait,
  instances: readonly Instance[],
  load: Pick<ModelLoad, "pending" | "failed">,
): WaitView {
  if (wait.instance === null) {
    if (load.pending === null && load.failed?.model === wait.model.id) {
      return wait.stopped ? { kind: "stopped", instance: null } : { kind: "refused", failure: load.failed };
    }
    // A stop before the answer: the answer may still cancel the load. When the request is over without an
    // instance, the wait ends as stopped.
    if (wait.stopped) {
      return load.pending === null ? { kind: "stopped", instance: null } : { kind: "stopping" };
    }
    return { kind: "waiting", state: rowStateOf({ id: wait.model.id }, instances, load.pending) };
  }
  const listed = instances.find((instance) => instance.id === wait.instance?.id);
  if (listed === undefined && wait.seen) {
    // The list held this load and no longer does, so the daemon has ended it. A queued load is not kept across a restart.
    return { kind: "gone" };
  }
  // An instance that the list has not shown yet is still the one the answer gave.
  const current = listed ?? wait.instance;
  if (current.state === InstanceFailed) {
    return { kind: "failed", instance: current };
  }
  // A stop ends the wait at once. The load itself goes on in the daemon, and nothing is sent.
  if (wait.stopped || current.state === InstanceStopped) {
    return { kind: "stopped", instance: current };
  }
  if (current.state === InstanceReady) {
    return { kind: "ready", instance: current };
  }
  return { kind: "waiting", state: rowStateOf({ id: wait.model.id }, instances, load.pending) };
}

/**
 * The wait of the open page, kept outside React. The page reads it through a
 * subscription. A message goes out in the same step that ends its wait, so a
 * second call finds nothing to send.
 */
export class WaitStore {
  #wait: LoadWait | null = null;
  readonly #listeners = new Set<() => void>();

  /** Returns the wait, for a subscription. */
  readonly get = (): LoadWait | null => this.#wait;

  /** Calls the listener on each change of the wait. Returns the function that ends the call. */
  readonly subscribe = (listener: () => void): (() => void) => {
    this.#listeners.add(listener);
    return () => {
      this.#listeners.delete(listener);
    };
  };

  /** Sets the wait, or ends it with null. */
  set(wait: LoadWait | null): void {
    this.#wait = wait;
    for (const listener of [...this.#listeners]) {
      listener();
    }
  }

  /**
   * Sends the message of the wait of a conversation, once, when its instance
   * is ready and the page can take a message. A wait that was stopped, or that
   * belongs to another conversation, sends nothing.
   */
  sendReady(key: number, ready: Instance | null, takes: boolean, send: (message: Outgoing, instance: Instance) => void): void {
    const wait = this.#wait;
    if (wait === null || wait.key !== key || ready === null || wait.stopped || !takes) {
      return;
    }
    this.set(null);
    send(wait.message, ready);
  }
}

/**
 * Returns the sentence on what is loaded after a stop or a failure, or null.
 * The first rule that holds decides.
 */
export function loadedNoteOf(t: Translate, instance: Instance | null, instances: readonly Instance[]): string | null {
  if (instance !== null && instance.state === InstanceReady) {
    return t("models.load.done", { model: instance.model_name });
  }
  if (instance !== null && instance.failure !== null) {
    return instance.failure.message;
  }
  if (instance?.replaces !== undefined) {
    const note = replacedNoteOf(t, instance.replaces, instances);
    if (note !== null) {
      return note;
    }
  }
  const ready = readyInstance(instances);
  if (ready !== null) {
    return t("models.load.done", { model: ready.model_name });
  }
  return instances.some(isActive) ? null : t("serve.instance.empty");
}
