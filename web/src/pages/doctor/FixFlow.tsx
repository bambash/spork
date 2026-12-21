import { useState } from "react";

import type { DoctorFix, DoctorFixPreview, DoctorFixResult } from "../../api/types.gen";
import { useT, type StringKey } from "../../strings";
import { Button } from "../../ui/Button";
import { LeaderList } from "../../ui/LeaderList";
import { Notice } from "../../ui/Notice";
import { messageOf } from "../serve/Serve";
import { isTokenInvalid, useApplyFix, usePreviewFix, useUndoFix } from "./report";
import styles from "./Doctor.module.css";

/** What the last step of the flow ended with. The page keeps it for each finding. */
export type FixOutcome =
  | { readonly kind: "applied"; readonly result: DoctorFixResult }
  | { readonly kind: "undone"; readonly result: DoctorFixResult }
  | { readonly kind: "expired" }
  | { readonly kind: "failed"; readonly title: StringKey; readonly error: unknown };

/** The notice for the outcome of the last step. It is live: it says what just happened. */
function OutcomeNotice({ outcome }: { readonly outcome: FixOutcome }) {
  const t = useT();
  switch (outcome.kind) {
    case "applied":
      return (
        <Notice kind="success" live title={t("doctor.fix.done")}>
          {t("doctor.fix.doneBody", { previous: outcome.result.previous, value: outcome.result.value })}
        </Notice>
      );
    case "undone":
      return (
        <Notice kind="success" live title={t("doctor.fix.undone")}>
          {t("doctor.fix.undoneBody", { value: outcome.result.value })}
        </Notice>
      );
    case "expired":
      return (
        <Notice kind="caution" live title={t("doctor.fix.expired")}>
          {t("doctor.fix.expiredBody")}
        </Notice>
      );
    case "failed":
      return (
        <Notice kind="failure" live title={t(outcome.title)}>
          {messageOf(t, outcome.error)}
        </Notice>
      );
  }
}

/** Props of the fix flow. */
export interface FixFlowProps {
  /** The fix of the finding, as the last report gives it. */
  readonly fix: DoctorFix;
  /** The result of the last step, kept by the page for this finding. */
  readonly outcome: FixOutcome | null;
  /** Called when the person starts the flow: the finding then stays where it is. */
  readonly onUse: () => void;
  /** Called with the result of each step. */
  readonly onOutcome: (outcome: FixOutcome | null) => void;
}

/**
 * The fix of a finding: preview, confirm, result, undo. Apply exists only
 * while a preview is shown, and it sends the token of that preview. The
 * daemon takes a token once and for five minutes, so a refused token, and
 * every other failed apply, asks for a new preview. The token lives in this
 * component only.
 */
export function FixFlow({ fix, outcome, onUse, onOutcome }: FixFlowProps) {
  const t = useT();
  const previewFix = usePreviewFix();
  const applyFix = useApplyFix();
  const undoFix = useUndoFix();
  const [preview, setPreview] = useState<DoctorFixPreview | null>(null);
  // The last step of this flow wins over the report, which is read again
  // after the step and may arrive later.
  const applied = outcome?.kind === "applied" ? true : outcome?.kind === "undone" ? false : fix.applied;

  const startPreview = (): void => {
    onUse();
    onOutcome(null);
    previewFix.mutate(fix.id, {
      onSuccess: (answer) => setPreview(answer),
      onError: (error) => onOutcome({ kind: "failed", title: "doctor.fix.previewFailed", error }),
    });
  };

  const apply = (shown: DoctorFixPreview): void => {
    applyFix.mutate(
      { id: fix.id, token: shown.token },
      {
        onSuccess: (result) => {
          setPreview(null);
          onOutcome({ kind: "applied", result });
        },
        onError: (error) => {
          setPreview(null);
          onOutcome(isTokenInvalid(error) ? { kind: "expired" } : { kind: "failed", title: "doctor.fix.applyFailed", error });
        },
      },
    );
  };

  const undo = (): void => {
    onUse();
    onOutcome(null);
    undoFix.mutate(fix.id, {
      onSuccess: (result) => onOutcome({ kind: "undone", result }),
      onError: (error) => onOutcome({ kind: "failed", title: "doctor.fix.undoFailed", error }),
    });
  };

  return (
    <div className={styles.fix}>
      <p>{t("doctor.fix.label", { change: fix.change })}</p>
      <p className={styles.note}>
        {applied ? t("doctor.fix.isApplied") : fix.needs_admin ? t("doctor.fix.admin") : t("doctor.fix.noAdmin")}
      </p>
      {preview ? (
        <div role="group" aria-label={t("doctor.fix.previewLabel")} className={styles.preview}>
          <p>{t("doctor.fix.nothingYet")}</p>
          <LeaderList
            unknownText={t("reading.none")}
            items={[
              { label: t("doctor.fix.current"), value: preview.current },
              { label: t("doctor.fix.proposed"), value: preview.proposed },
              {
                label: t("doctor.fix.rights"),
                value: preview.fix.needs_admin ? t("doctor.fix.rightsNeeded") : t("doctor.fix.rightsNotNeeded"),
              },
            ]}
          />
          <div className={styles.actions}>
            <Button variant="primary" busy={applyFix.isPending} onClick={() => apply(preview)}>
              {t("action.applyFix")}
            </Button>
            <Button variant="quiet" disabled={applyFix.isPending} onClick={() => setPreview(null)}>
              {t("action.cancel")}
            </Button>
          </div>
        </div>
      ) : (
        <div className={styles.actions}>
          {applied ? (
            <Button busy={undoFix.isPending} onClick={undo}>
              {t("action.undo")}
            </Button>
          ) : (
            <Button busy={previewFix.isPending} onClick={startPreview}>
              {t("action.previewFix")}
            </Button>
          )}
        </div>
      )}
      {outcome ? <OutcomeNotice outcome={outcome} /> : null}
    </div>
  );
}
