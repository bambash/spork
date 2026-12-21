import { useState } from "react";

import {
  IntegrationApplied,
  type Integration,
  type IntegrationPreview,
  type IntegrationResult,
  type IntegrationTestResult,
} from "../../api/types.gen";
import { useT, type StringKey } from "../../strings";
import { Status } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { Command } from "../../ui/Command";
import { LeaderList } from "../../ui/LeaderList";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { messageOf } from "../serve/Serve";
import {
  canPreview,
  canUndo,
  diffLines,
  hasChange,
  isTokenInvalid,
  stateView,
  useApplyIntegration,
  usePreviewIntegration,
  useTestIntegration,
  useUndoIntegration,
} from "./integrationData";
import styles from "./Integrations.module.css";

/** What the last step of the card ended with. */
type Outcome =
  | { readonly kind: "applied"; readonly result: IntegrationResult }
  | { readonly kind: "undone"; readonly result: IntegrationResult }
  | { readonly kind: "tested"; readonly result: IntegrationTestResult }
  | { readonly kind: "expired" }
  | { readonly kind: "failed"; readonly title: StringKey; readonly error: unknown };

/** The notice for the outcome of the last step. It is live. */
function OutcomeNotice({ outcome }: { readonly outcome: Outcome }) {
  const t = useT();
  switch (outcome.kind) {
    case "applied":
    case "undone":
      return (
        <Notice kind="success" live title={t(outcome.kind === "applied" ? "integrations.applied" : "integrations.undone")}>
          {outcome.result.notes.join(" ")}
        </Notice>
      );
    case "tested":
      return (
        <Notice kind={outcome.result.ok ? "success" : "failure"} live
          title={t(outcome.result.ok ? "integrations.test.ok" : "integrations.test.bad")}>
          {outcome.result.message}
        </Notice>
      );
    case "expired":
      return (
        <Notice kind="caution" live title={t("integrations.expired")}>
          {t("integrations.expiredBody")}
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

/** The diff of a preview as text. Each line keeps its sign. */
function DiffView({ diff }: { readonly diff: string }) {
  const t = useT();
  const lines = diffLines(diff);
  if (!hasChange(lines)) {
    return <p>{t("integrations.preview.noChange")}</p>;
  }
  return (
    <pre className={styles.diff} aria-label={t("integrations.preview.diff")}>
      {lines.map((line, index) => (
        <span key={index} className={styles[line.kind]}>
          {line.text}
          {"\n"}
        </span>
      ))}
    </pre>
  );
}

/** Props of the card. */
export interface IntegrationCardProps {
  readonly integration: Integration;
  /** Demo mode: no Apply, Undo or Test. */
  readonly readOnly: boolean;
}

/**
 * One tool: its state in words, its file, Preview with the diff, Apply,
 * Undo, Test, and the settings to copy by hand. Apply exists only while a
 * preview is shown and sends the token of that preview.
 */
export function IntegrationCard({ integration, readOnly }: IntegrationCardProps) {
  const t = useT();
  const previewStep = usePreviewIntegration();
  const applyStep = useApplyIntegration();
  const undoStep = useUndoIntegration();
  const testStep = useTestIntegration();
  const [shown, setShown] = useState<IntegrationPreview | null>(null);
  const [outcome, setOutcome] = useState<Outcome | null>(null);
  const { id, title, state } = integration;
  const view = stateView(state);

  const preview = (): void => {
    setOutcome(null);
    previewStep.mutate(id, {
      onSuccess: setShown,
      onError: (error) => setOutcome({ kind: "failed", title: "integrations.previewFailed", error }),
    });
  };
  const apply = (token: string): void => {
    applyStep.mutate(
      { id, token },
      {
        onSuccess: (result) => {
          setShown(null);
          setOutcome({ kind: "applied", result });
        },
        onError: (error) => {
          setShown(null);
          setOutcome(isTokenInvalid(error) ? { kind: "expired" } : { kind: "failed", title: "integrations.applyFailed", error });
        },
      },
    );
  };
  const undo = (): void => {
    setOutcome(null);
    undoStep.mutate(id, {
      onSuccess: (result) => setOutcome({ kind: "undone", result }),
      onError: (error) => setOutcome({ kind: "failed", title: "integrations.undoFailed", error }),
    });
  };
  const test = (): void => {
    setOutcome(null);
    testStep.mutate(id, {
      onSuccess: (result) => setOutcome({ kind: "tested", result }),
      onError: (error) => setOutcome({ kind: "failed", title: "integrations.testFailed", error }),
    });
  };

  const facts = [
    {
      label: t("integrations.file"),
      value: integration.file.exists ? integration.file.path : t("integrations.file.missing", { path: integration.file.path }),
    },
    ...(integration.key_name ? [{ label: t("integrations.key"), value: integration.key_name }] : []),
    ...(integration.backup ? [{ label: t("integrations.backup"), value: integration.backup }] : []),
  ];

  return (
    <Card title={title} aside={<Status tone={view.tone}>{t(view.text)}</Status>}>
      <div className={styles.card}>
        {integration.reason ? <p>{integration.reason}</p> : null}
        <LeaderList unknownText={t("reading.none")} items={facts} />
        <p className={styles.quiet}>
          <Link href={integration.docs_url} external>
            {t("integrations.docs", { date: integration.docs_checked })}
          </Link>
        </p>
        {shown ? (
          <div role="group" aria-label={t("integrations.preview.label", { title })} className={styles.preview}>
            <p>{t("integrations.preview.nothingYet")}</p>
            <DiffView diff={shown.diff} />
            {shown.notes.length > 0 ? (
              <ul className={styles.notes}>
                {shown.notes.map((note) => (
                  <li key={note}>{note}</li>
                ))}
              </ul>
            ) : null}
            <div className={styles.actions}>
              {readOnly ? null : (
                <Button variant="primary" busy={applyStep.isPending} onClick={() => apply(shown.token)}>
                  {t("action.apply")}
                </Button>
              )}
              <Button variant="quiet" disabled={applyStep.isPending} onClick={() => setShown(null)}>
                {t("action.cancel")}
              </Button>
            </div>
          </div>
        ) : (
          <div className={styles.actions}>
            {canPreview(state) ? (
              <Button busy={previewStep.isPending} onClick={preview}>
                {t("action.preview")}
              </Button>
            ) : null}
            {!readOnly && state === IntegrationApplied ? (
              <Button busy={testStep.isPending} onClick={test}>
                {t("action.test")}
              </Button>
            ) : null}
            {!readOnly && canUndo(state) ? (
              <Button busy={undoStep.isPending} onClick={undo}>
                {t("action.undo")}
              </Button>
            ) : null}
          </div>
        )}
        {outcome ? <OutcomeNotice outcome={outcome} /> : null}
        {integration.snippet ? (
          <>
            <Command
              className={integration.snippet.includes("\n") ? styles.snippet : undefined}
              command={integration.snippet}
              label={t("integrations.snippet.label", { title })}
            />
            <p className={styles.quiet}>
              {integration.key_in_file ? t("integrations.snippet.hintKey") : t("integrations.snippet.hint")}
            </p>
          </>
        ) : null}
        {integration.key_variable ? <p>{t("integrations.keyVariable", { name: integration.key_variable })}</p> : null}
        {integration.launch_command ? (
          <Command command={integration.launch_command} label={t("integrations.launch.label", { title })} />
        ) : null}
      </div>
    </Card>
  );
}
