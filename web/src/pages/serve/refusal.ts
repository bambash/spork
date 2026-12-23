import { ApiError } from "../../api/errors";
import {
  BusyReasonStopUnconfirmed,
  CodeBusy,
  InstanceLoading,
  InstanceQueued,
  InstanceStarting,
  type Instance,
} from "../../api/types.gen";
import type { Translate } from "../../strings";
import { refusalAdvice } from "./advice";
import { isActive } from "./fleet";
import { messageOf } from "./messages";
import type { LoadFailure } from "./swap";

/** A load that the daemon refused because another instance runs, or because the end of one is not confirmed. */
export function isBusy(error: unknown): boolean {
  return error instanceof ApiError && error.code === CodeBusy;
}

/** The text of a failed load: the advice of a refusal when it holds one, else the message of the daemon. */
export function refusalText(t: Translate, error: unknown): string {
  const advice = refusalAdvice(error);
  if (advice === null) {
    return messageOf(t, error);
  }
  return `${advice.cause} ${t("serve.failed.nextStep")} ${advice.next_step}`;
}

// The states of a load that another replacement or a model still holds. A second load waits for them.
const HOLDING_STATES: readonly string[] = [InstanceQueued, InstanceStarting, InstanceLoading];

/** The text of a load that an unconfirmed unload refuses: the model to unload, and the one to load again. */
export function unloadFirstText(t: Translate, model: string, target: string | undefined): string {
  return target === undefined
    ? t("models.load.unloadFirstNoName", { model })
    : t("models.load.unloadFirst", { model, target });
}

/**
 * The title and the text of a refused load: the reason of the daemon. A refusal leaves the loaded model as it was.
 * The instances name the other load when the daemon refuses for it. The target is the name of the model
 * that the person asked to load, when the page knows it.
 */
export function failureText(
  t: Translate,
  failed: LoadFailure,
  instances: readonly Instance[] = [],
  target?: string,
): { readonly title: string; readonly body: string } {
  // An older daemon refuses the unknown field "replace" before it reads the rest of the request.
  // It starts nothing, and the page unloads nothing: the person unloads by hand.
  const olderDaemon =
    failed.replaced &&
    failed.error instanceof ApiError &&
    failed.error.status === 400 &&
    failed.error.code === "invalid_json" &&
    failed.error.detail["field"] === "replace";
  if (olderDaemon) {
    return { title: t("serve.failed.load"), body: t("models.load.olderDaemon") };
  }
  if (isBusy(failed.error)) {
    const id = failed.error instanceof ApiError ? failed.error.detail["instance"] : undefined;
    const other = instances.find((instance) => instance.id === id);
    if (other !== undefined && HOLDING_STATES.includes(other.state)) {
      return { title: t("serve.busy.title"), body: t("models.load.busyLoading", { model: other.model_name }) };
    }
    // The daemon also answers busy while the end of an earlier engine is not confirmed. No model runs then.
    // The title names the load, not the unload: the notice of the unload already has its title.
    if (other !== undefined && other.stop_unconfirmed !== undefined) {
      return { title: t("serve.failed.load"), body: unloadFirstText(t, other.model_name, target) };
    }
    // The instance is no longer listed, and the daemon still names the stop. Its message says what to do.
    if (other === undefined && reasonOf(failed.error) === BusyReasonStopUnconfirmed) {
      return { title: t("serve.stopFailed.title"), body: messageOf(t, failed.error) };
    }
    // The named instance has ended. The list alone cannot say more, so the reason of the daemon stands.
    if (other !== undefined && !isActive(other)) {
      return { title: t("serve.failed.load"), body: messageOf(t, failed.error) };
    }
  }
  const busy = isBusy(failed.error);
  const reason = busy ? t("serve.oneAtATime") : refusalText(t, failed.error);
  const title = t(busy ? "serve.busy.title" : failed.sentOptions ? "serve.settings.loadFailed" : "serve.failed.load");
  return { title, body: reason };
}

/** The reason of a busy refusal, from the detail of the daemon. An error without one has no reason. */
function reasonOf(error: unknown): string | undefined {
  if (!(error instanceof ApiError) || !isBusy(error)) {
    return undefined;
  }
  const reason = error.detail["reason"];
  return typeof reason === "string" ? reason : undefined;
}

/**
 * Returns the instance that a refusal with the code busy names, while it still holds the engine:
 * it is active, or its end is not confirmed. Otherwise null.
 */
export function holderOf(failed: LoadFailure, instances: readonly Instance[]): Instance | null {
  if (!isBusy(failed.error)) {
    return null;
  }
  const id = failed.error instanceof ApiError ? failed.error.detail["instance"] : undefined;
  const holder = instances.find((instance) => instance.id === id);
  if (holder === undefined) {
    return null;
  }
  return isActive(holder) || holder.stop_unconfirmed !== undefined ? holder : null;
}

/**
 * Reports whether the reason of a refusal is over: the instance that it names is listed,
 * it holds no engine and its end is not unconfirmed, and either it has no failure or the refusal
 * was for an unconfirmed stop.
 */
export function refusalOver(failed: LoadFailure, instances: readonly Instance[]): boolean {
  if (!isBusy(failed.error)) {
    return false;
  }
  const id = failed.error instanceof ApiError ? failed.error.detail["instance"] : undefined;
  const other = instances.find((instance) => instance.id === id);
  if (other === undefined || isActive(other) || other.stop_unconfirmed !== undefined) {
    return false;
  }
  return other.failure === null || reasonOf(failed.error) === BusyReasonStopUnconfirmed;
}
