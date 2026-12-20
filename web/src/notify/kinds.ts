// The words of each kind of notification, the page it leads to, and the
// action that its card offers. The daemon sends a kind and parameters; the
// words live here, in the string table.

import type { ComponentType } from "react";

import {
  NotifyKindDownloadFailed,
  NotifyKindDownloadFinished,
  NotifyKindLoadFailed,
  type NotificationEntry,
} from "../api/types.gen";
import { routeById } from "../app/routes";
import type { StringKey, Translate } from "../strings";

/** The parameters of a notification. */
export type Params = Readonly<Record<string, string>>;

/** The words of one kind. */
export interface KindWords {
  readonly title: StringKey;
  /** The text under the title. It may depend on a parameter. */
  readonly body: (params: Params) => StringKey;
}

/** The words of every kind that this workbench knows. A kind adds one row. */
export const kindWords: Readonly<Record<string, KindWords>> = {
  [NotifyKindLoadFailed]: {
    title: "notify.loadFailed.title",
    body: (params) => (params["class"] === "out_of_memory" ? "notify.loadFailed.body.memory" : "notify.loadFailed.body"),
  },
  [NotifyKindDownloadFinished]: {
    title: "notify.downloadFinished.title",
    body: () => "notify.downloadFinished.body",
  },
  [NotifyKindDownloadFailed]: {
    title: "notify.downloadFailed.title",
    body: () => "notify.downloadFailed.body",
  },
};

/** The words of a notification. `known` is false for a kind that this workbench does not know. */
export interface EntryText {
  readonly title: string;
  readonly body: string;
  readonly known: boolean;
}

/** Returns the words of a notification. An unknown kind gets the general words and no parameter. */
export function textOf(t: Translate, entry: NotificationEntry): EntryText {
  const words = Object.hasOwn(kindWords, entry.kind) ? kindWords[entry.kind] : undefined;
  if (!words) {
    return { title: t("notify.unknown.title"), body: t("notify.unknown.body"), known: false };
  }
  return { title: t(words.title, entry.params), body: t(words.body(entry.params), entry.params), known: true };
}

/** Returns the path of the page that a notification leads to, or null. An unknown kind leads nowhere. */
export function targetPath(entry: NotificationEntry): string | null {
  if (!Object.hasOwn(kindWords, entry.kind)) {
    return null;
  }
  return routeById(entry.target)?.path ?? null;
}

/** Props of the component of an action. */
export interface ActionProps {
  readonly entry: NotificationEntry;
  /** Where the card is: a popup, or an item of the list. */
  readonly place: "popup" | "list";
  /** True keeps a popup in sight, for example while the action runs. */
  readonly onHold: (held: boolean) => void;
}

/**
 * The actions that a card can offer, by the action name that the daemon
 * sends. An action that is not here shows nothing: a newer daemon can name
 * one that this workbench does not know.
 */
export const actionViews: Readonly<Record<string, ComponentType<ActionProps>>> = {};

/** Returns the component of the action of a notification, or null. */
export function actionViewOf(entry: NotificationEntry): ComponentType<ActionProps> | null {
  if (entry.action === "" || !Object.hasOwn(actionViews, entry.action) || !Object.hasOwn(kindWords, entry.kind)) {
    return null;
  }
  return actionViews[entry.action] ?? null;
}
