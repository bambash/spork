import {
  AdviceActionDoctor,
  AdviceActionEngines,
  AdviceActionModels,
  AdviceActionReport,
  type FailureAdvice,
  type Instance,
} from "../../api/types.gen";
import { ApiError } from "../../api/errors";

/** The advice of a failed instance, or null when the record holds none. */
export function adviceOf(instance: Instance): FailureAdvice | null {
  return instance.failure?.advice ?? null;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/**
 * Reports whether a value has the shape of the advice of the daemon. The
 * page reads advice from a refusal, which is data from the wire, so a value
 * of another shape gives no advice.
 */
export function isAdvice(value: unknown): value is FailureAdvice {
  if (!isRecord(value)) {
    return false;
  }
  const texts = ["code", "cause", "next_step", "action", "field_note", "setting"];
  if (!texts.every((key) => typeof value[key] === "string")) {
    return false;
  }
  if (typeof value.certain !== "boolean") {
    return false;
  }
  const lines = value.harmless_lines;
  if (!Array.isArray(lines) || !lines.every((line) => typeof line === "number")) {
    return false;
  }
  return value.report_url === undefined || typeof value.report_url === "string";
}

/**
 * The advice that a refused load carries in its error detail, or null when
 * the error holds none, or holds one that is malformed.
 */
export function refusalAdvice(error: unknown): FailureAdvice | null {
  if (!(error instanceof ApiError)) {
    return null;
  }
  const advice: unknown = error.detail.advice;
  return isAdvice(advice) ? advice : null;
}

/** Reports whether a value is an absolute address that uses the secure scheme. */
function isSecureAddress(value: string): boolean {
  try {
    return new URL(value).protocol === "https:";
  } catch {
    return false;
  }
}

/**
 * The address of an action that opens a page of the workbench or the bug
 * form, or null. The report address comes from the daemon, and only an
 * https address is used.
 */
export function actionHref(action: string, reportUrl?: string): string | null {
  switch (action) {
    case AdviceActionDoctor:
      return "/doctor";
    case AdviceActionEngines:
      return "/models/engines";
    case AdviceActionModels:
      return "/models";
    case AdviceActionReport:
      return reportUrl !== undefined && isSecureAddress(reportUrl) ? reportUrl : null;
    default:
      return null;
  }
}
