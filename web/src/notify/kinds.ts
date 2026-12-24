// The words of each kind of notification, the page it leads to, and the
// action that its card offers. The daemon sends a kind and parameters; the
// words live here, in the string table.

import type { ComponentType } from "react";

import {
  NotifyActionEngineInstall,
  NotifyActionSporkRelease,
  NotifyKindDownloadFailed,
  NotifyKindDownloadFinished,
  NotifyKindEngineUpdate,
  NotifyKindEngineUpdated,
  NotifyKindEngineFault,
  NotifyKindEngineUpdateFailed,
  NotifyKindHTTPSFailed,
  NotifyKindLoadFailed,
  NotifyKindPrepFailed,
  NotifyKindPrepFinished,
  NotifyKindPrepInterrupted,
  NotifyKindSporkUpdate,
  NotifyKindWorkbenchHTTPS,
  NotifyKindWorkbenchHTTPSReplaced,
  NotifyTargetEngines,
  NotifyTargetServe,
  PrepFailureVerify,
  type NotificationEntry,
} from "../api/types.gen";
import { routeById } from "../app/routes";
import type { StringKey, Translate } from "../strings";
import { EngineInstallAction } from "./EngineInstallAction";
import { SporkReleaseLinks } from "./SporkReleaseLinks";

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
    body: () => "notify.loadFailed.body",
  },
  [NotifyKindEngineFault]: {
    title: "notify.engineFault.title",
    body: () => "notify.engineFault.body",
  },
  [NotifyKindDownloadFinished]: {
    title: "notify.downloadFinished.title",
    body: () => "notify.downloadFinished.body",
  },
  [NotifyKindDownloadFailed]: {
    title: "notify.downloadFailed.title",
    body: () => "notify.downloadFailed.body",
  },
  [NotifyKindPrepFinished]: {
    title: "notify.prepFinished.title",
    body: () => "notify.prepFinished.body",
  },
  [NotifyKindPrepFailed]: {
    title: "notify.prepFailed.title",
    body: (params) =>
      params["code"] === PrepFailureVerify
        ? "notify.prepFailed.body.verify"
        : params["message"]
          ? "notify.prepFailed.body.message"
          : "notify.prepFailed.body",
  },
  [NotifyKindPrepInterrupted]: {
    title: "notify.prepInterrupted.title",
    body: () => "notify.prepInterrupted.body",
  },
  [NotifyKindEngineUpdate]: {
    title: "notify.engineUpdate.title",
    body: () => "notify.engineUpdate.body",
  },
  [NotifyKindEngineUpdated]: {
    title: "notify.engineUpdated.title",
    body: (params) =>
      params["running_on_previous"] === "true" ? "notify.engineUpdated.body.running" : "notify.engineUpdated.body",
  },
  [NotifyKindEngineUpdateFailed]: {
    title: "notify.engineUpdateFailed.title",
    body: (params) =>
      params["step"] === "make_default"
        ? "notify.engineUpdateFailed.body.default"
        : params["message"]
          ? "notify.engineUpdateFailed.body.message"
          : "notify.engineUpdateFailed.body",
  },
  [NotifyKindSporkUpdate]: {
    title: "notify.sporkUpdate.title",
    body: () => "notify.sporkUpdate.body",
  },
  [NotifyKindHTTPSFailed]: {
    title: "notify.httpsFailed.title",
    body: () => "notify.httpsFailed.body",
  },
  [NotifyKindWorkbenchHTTPS]: {
    title: "notify.workbenchHttps.title",
    body: () => "notify.workbenchHttps.body",
  },
  [NotifyKindWorkbenchHTTPSReplaced]: {
    title: "notify.workbenchHttpsReplaced.title",
    body: () => "notify.workbenchHttpsReplaced.body",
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
  // The Serve page is now the Models page: its target leads to the page that replaced it, with no redirect.
  const path = entry.target === NotifyTargetServe ? "/models" : routeById(entry.target)?.path;
  if (path === undefined) {
    return null;
  }
  // The Engines tab opens at the engine and the release of the notification.
  const engine = entry.params["engine"];
  if (entry.target === NotifyTargetEngines && engine) {
    const query = new URLSearchParams({ engine });
    const version = entry.params["version"];
    if (version) {
      query.set("version", version);
    }
    return `${path}?${query.toString()}`;
  }
  // The reason of a failed conversion, and the state of an interrupted one, is in the Prep section.
  // That section is closed until a person opens it.
  if (entry.kind === NotifyKindPrepFailed || entry.kind === NotifyKindPrepInterrupted) {
    return `${path}#prep`;
  }
  return path;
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
export const actionViews: Readonly<Record<string, ComponentType<ActionProps>>> = {
  [NotifyActionEngineInstall]: EngineInstallAction,
  [NotifyActionSporkRelease]: SporkReleaseLinks,
};

/** Returns the component of the action of a notification, or null. */
export function actionViewOf(entry: NotificationEntry): ComponentType<ActionProps> | null {
  if (entry.action === "" || !Object.hasOwn(actionViews, entry.action) || !Object.hasOwn(kindWords, entry.kind)) {
    return null;
  }
  return actionViews[entry.action] ?? null;
}
