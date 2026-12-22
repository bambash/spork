import { ApiError } from "../../api/errors";
import {
  CodeBusy,
  FailureStopFailed,
  InstanceLoading,
  InstanceQueued,
  InstanceStarting,
  InstanceStopped,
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

/**
 * The title and the text of a refused load: the reason of the daemon. A refusal leaves the loaded model as it was.
 * The instances name the other load when the daemon refuses for it.
 */
export function failureText(
  t: Translate,
  failed: LoadFailure,
  instances: readonly Instance[] = [],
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
    if (other !== undefined && other.state === InstanceStopped && other.failure?.code === FailureStopFailed) {
      return { title: t("serve.stopFailed.title"), body: t("models.load.unloadFirst", { model: other.model_name }) };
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
