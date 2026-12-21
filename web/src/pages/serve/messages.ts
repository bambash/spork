import {
  ApiError,
  NoAnswerError,
  NotSignedInError,
  UnexpectedAnswerError,
} from "../../api/errors";
import type { Translate } from "../../strings";

/**
 * The text of an error for a person. The message of these errors is a fixed
 * text of the workbench, or a text of the daemon for people. Any other error
 * shows the generic text.
 */
export function messageOf(t: Translate, error: unknown): string {
  if (
    error instanceof ApiError ||
    error instanceof NoAnswerError ||
    error instanceof UnexpectedAnswerError ||
    error instanceof NotSignedInError
  ) {
    return error.message;
  }
  return t("request.unknownError");
}
