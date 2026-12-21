import { useEffect, useRef, useState } from "react";

import type { BenchSummary } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Checkbox } from "../../ui/Checkbox";
import { COPIED_MS } from "../../ui/Command";
import { IconCheck, IconCopy } from "../../ui/icons";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { messageOf } from "../serve/Serve";
import { choiceLabel, REPORT_MAX_RUNS, reportChoices, useBenchReport } from "./benchData";
import styles from "./Bench.module.css";

type CopyState = "idle" | "copied" | "byHand";

/**
 * The device report of the Bench page. The owner picks the finished results,
 * reads the text, copies it, or opens the form on GitHub. Spork sends the
 * report nowhere.
 */
export function DeviceReport({ results }: { readonly results: readonly BenchSummary[] }) {
  const t = useT();
  const choices = reportChoices(results);
  const report = useBenchReport();
  const [picked, setPicked] = useState<ReadonlySet<string>>(() => new Set(choices[0] ? [choices[0].id] : []));

  // A changed tick drops the old text, so the text never stands beside other results.
  const toggle = (id: string, on: boolean): void => {
    setPicked((current) => {
      const next = new Set(current);
      if (on) {
        next.add(id);
      } else {
        next.delete(id);
      }
      return next;
    });
    report.reset();
  };

  return (
    <div className={styles.result}>
      <p>{t("bench.report.intro")}</p>
      <p className={styles.quiet}>{t("bench.report.privacy")}</p>
      {choices.length === 0 ? (
        <p className={styles.quiet}>{t("bench.report.noDone")}</p>
      ) : (
        <>
          <fieldset className={styles.choices}>
            <legend>{t("bench.report.pick")}</legend>
            {choices.map((choice) => (
              <Checkbox
                key={choice.id}
                label={choiceLabel(t, choice)}
                checked={picked.has(choice.id)}
                onChange={(e) => toggle(choice.id, e.target.checked)}
              />
            ))}
          </fieldset>
          <p className={styles.quiet}>{t("bench.report.newest", { max: REPORT_MAX_RUNS })}</p>
        </>
      )}
      <div className={styles.actions}>
        <Button
          variant="primary"
          busy={report.isPending}
          onClick={() => report.mutate(choices.filter((c) => picked.has(c.id)).map((c) => c.id))}
        >
          {t("action.makeReport")}
        </Button>
        {report.isPending ? (
          <p role="status" className={styles.quiet}>
            <Spinner size={16} /> {t("bench.report.making")}
          </p>
        ) : null}
      </div>
      {report.isError ? (
        <Notice kind="failure" live title={t("bench.report.failed")}>
          {messageOf(t, report.error)}
        </Notice>
      ) : null}
      {report.data ? (
        <>
          <ReportText markdown={report.data.markdown} />
          <div className={styles.actions}>
            <Link href={report.data.form_url} external>
              {t("action.openForm")}
            </Link>
          </div>
          <p className={styles.quiet}>{t("bench.report.formNote")}</p>
          {!report.data.form_complete ? (
            <Notice kind="info" title={t("bench.report.formShort.title")}>
              {t("bench.report.formShort.body")}
            </Notice>
          ) : null}
        </>
      ) : null}
    </div>
  );
}

/**
 * The text of a report with its copy button. Where the browser does not let
 * the page write to the clipboard, the text is selected, so the owner can
 * copy it by hand.
 */
function ReportText({ markdown }: { readonly markdown: string }) {
  const t = useT();
  const textRef = useRef<HTMLPreElement>(null);
  const [state, setState] = useState<CopyState>("idle");

  useEffect(() => {
    if (state !== "copied") {
      return;
    }
    const timer = setTimeout(() => setState("idle"), COPIED_MS);
    return () => clearTimeout(timer);
  }, [state]);

  useEffect(() => {
    if (state !== "byHand") {
      return;
    }
    const node = textRef.current;
    const selection = window.getSelection();
    if (node && selection) {
      const range = document.createRange();
      range.selectNodeContents(node);
      selection.removeAllRanges();
      selection.addRange(range);
    }
  }, [state]);

  const copy = (): void => {
    const clipboard = navigator.clipboard as Clipboard | undefined;
    if (!clipboard) {
      setState("byHand");
      return;
    }
    clipboard.writeText(markdown).then(
      () => setState("copied"),
      () => setState("byHand"),
    );
  };

  return (
    <>
      <pre ref={textRef} tabIndex={0} aria-label={t("bench.report.textLabel")} className={styles.reportText}>
        {markdown}
      </pre>
      <div className={styles.actions}>
        <Button icon={state === "copied" ? <IconCheck size={16} /> : <IconCopy size={16} />} onClick={copy}>
          {state === "copied" ? t("command.copied") : t("action.copyReport")}
        </Button>
      </div>
      {/* Read out after a click, so the user hears what happened. */}
      <p className="visually-hidden" role="status">
        {state === "copied" ? t("command.copied") : state === "byHand" ? t("command.copyByHand") : null}
      </p>
    </>
  );
}
