import { ApiError } from "../../api/errors";
import { CodeBusy } from "../../api/types.gen";
import type { Translate } from "../../strings";
import { refusalAdvice } from "./advice";
import { messageOf } from "./messages";

/** A load that the daemon refused because another instance runs. */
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
