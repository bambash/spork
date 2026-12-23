import type { ReactNode } from "react";

import type { FitAnswer, FitContext, FitLimit } from "../../api/types.gen";
import { useT, type Translate } from "../../strings";
import { Status, type StatusTone } from "../../ui/Badge";
import { Disclosure } from "../../ui/Disclosure";
import { formatAmount, sizeText } from "../../ui/format";
import { LeaderList } from "../../ui/LeaderList";
import {
  basisWord,
  isKnownLimit,
  labelWord,
  limitName,
  limitSentence,
  planWord,
  reasonSentence,
  sourceWord,
  statusWord,
  stepSentence,
  termWord,
  unavailableSentence,
} from "./fit";
import styles from "./FitPanel.module.css";

export interface FitPanelProps {
  /** The model that the panel is for. The panel shows an answer only for this model. */
  readonly model: string;
  /** The answer that the page holds, or undefined while none is known. */
  readonly answer: FitAnswer | undefined;
  /** True while a newer answer is on its way. The panel keeps the last answer and marks itself busy. */
  readonly busy: boolean;
  /**
   * True while the answer on show is for other settings than the form now has.
   * The verdict is covered by a line that says so; the box keeps its height.
   */
  readonly checking?: boolean;
}

// The tone of a label that reads as a status. The quiet labels have no tone.
const toneOf: Readonly<Record<string, StatusTone>> = {
  tight: "caution",
  will_not_fit: "failure",
};

// A number of bytes, or the words that the number is not known.
function sized(t: Translate, bytes: number | null | undefined): string {
  return sizeText(t, bytes) ?? t("serve.fit.trail.unknown");
}

// The name of a cache type pair: one name when the two are the same.
function typeName(entry: FitContext): string {
  return entry.k_type === entry.v_type ? entry.k_type : `${entry.k_type} / ${entry.v_type}`;
}

// The longest context of one cache type, in words.
function contextLine(t: Translate, entry: FitContext): string {
  return entry.tokens === null
    ? t("serve.fit.trail.largestNone", { type: typeName(entry) })
    : t("serve.fit.trail.largest", { type: typeName(entry), tokens: formatAmount(entry.tokens) });
}

// One limit of the arithmetic: its name and status, the sum with its capacity, and the parts of the sum.
function LimitTrail({ t, limit }: { readonly t: Translate; readonly limit: FitLimit }) {
  // A limit without a name shows a sentence: a status or a sum says nothing without its name.
  if (!isKnownLimit(limit.code)) {
    return <p className={styles.line}>{limitSentence(t, limit.code, limit.status)}</p>;
  }
  return (
    <div className={styles.limit}>
      <p className={styles.limitTitle}>
        {limitName(t, limit.code)}: {statusWord(t, limit.status)}
      </p>
      <p className={styles.line}>
        {t("serve.fit.trail.sum", { sum: sized(t, limit.sum_bytes), capacity: sized(t, limit.capacity_bytes) })}
      </p>
      {limit.tight_above_bytes === null ? null : (
        <p className={styles.quiet}>{t("serve.fit.trail.tightAbove", { size: sized(t, limit.tight_above_bytes) })}</p>
      )}
      {limit.terms.length === 0 ? null : (
        <LeaderList
          items={limit.terms.map((term) => ({
            label: t("serve.fit.trail.termSource", { term: termWord(t, term.code), source: sourceWord(t, term.source) }),
            value: sized(t, term.bytes),
          }))}
          unknownText={t("serve.fit.trail.unknown")}
        />
      )}
    </div>
  );
}

/**
 * The arithmetic of a verdict: each limit with its sum, the longest contexts,
 * the plan and the reasons. A null verdict shows nothing. The limits default to
 * those of the verdict; a caller may show fewer of them.
 */
export function FitTrail({
  answer,
  limits,
}: {
  readonly answer: FitAnswer;
  readonly limits?: readonly FitLimit[] | undefined;
}) {
  const t = useT();
  const verdict = answer.verdict;
  if (verdict === null) {
    return null;
  }
  const contextTokens = answer.shown?.context_tokens ?? null;
  const basis = answer.basis === null ? null : basisWord(t, answer.basis);
  return (
    <div className={styles.trail}>
      <p className={styles.quiet}>{t("serve.fit.trail.intro")}</p>
      {answer.basis === "current" && basis !== null ? <p className={styles.quiet}>{basis}</p> : null}
      <p className={styles.quiet}>
        {contextTokens === null
          ? t("serve.fit.trail.unknown")
          : t("serve.fit.trail.context", { tokens: formatAmount(contextTokens) })}
      </p>
      {(limits ?? verdict.limits).map((entry) => (
        <LimitTrail key={entry.code} t={t} limit={entry} />
      ))}
      {verdict.largest_context.map((entry) => (
        <p key={`${entry.k_type}/${entry.v_type}`} className={styles.quiet}>
          {contextLine(t, entry)}
        </p>
      ))}
      <p className={styles.quiet}>{planWord(t, verdict.engine_plan)}</p>
      {verdict.reasons.length === 0 ? null : (
        <ul className={styles.reasons}>
          {verdict.reasons.map((code) => (
            <li key={code}>{reasonSentence(t, code)}</li>
          ))}
        </ul>
      )}
    </div>
  );
}

/**
 * The fit of the model in the open row: the label, the limit or the reason
 * that explains it, one next step, and the arithmetic in a closed disclosure.
 * A fit is advice. The panel never disables Load and never changes a setting.
 */
export function FitPanel({ model, answer, busy, checking = false }: FitPanelProps) {
  const t = useT();
  // No answer, or an answer for another model: the panel shows nothing.
  if (answer === undefined || answer.model !== model) {
    return null;
  }
  const verdict = answer.verdict;
  if (verdict === null) {
    // An answer that says why there is no verdict: one quiet line. A failed route shows nothing.
    if (answer.unavailable === null) {
      return null;
    }
    return (
      <div className={styles.panel} aria-busy={busy || undefined}>
        <p className={styles.quiet}>{unavailableSentence(t, answer.unavailable)}</p>
      </div>
    );
  }

  const shown = answer.shown;
  const label = verdict.label;
  const limit = shown?.limit ?? null;
  const limitStatus = verdict.limits.find((entry) => entry.code === limit)?.status ?? "over";
  const reason = shown?.reason ?? null;
  const nextStep = shown?.next_step ?? null;
  const nextLine: ReactNode =
    nextStep === null ? null : (
      <p className={styles.line}>
        <span className={styles.nextLabel}>{t("serve.fit.nextStep")}</span> {stepSentence(t, nextStep, shown?.tokens ?? null)}
      </p>
    );
  const basis = answer.basis === null ? null : basisWord(t, answer.basis);
  const longest = verdict.largest_context.filter((entry) => entry.tokens !== null);

  // The longest conversation that fits beside the model. The page shows it only when the
  // whole launch context does not fit, so a null value shows no line.
  const roomLine: ReactNode =
    shown?.tokens == null ? null : <p className={styles.quiet}>{t("serve.fit.line.room", { tokens: formatAmount(shown.tokens) })}</p>;

  let body: ReactNode;
  if (label === "fits") {
    body = (
      <>
        <p className={styles.quiet}>{t("serve.fit.line.fits")}</p>
        {roomLine}
      </>
    );
  } else if (label === "streams_from_disk") {
    body = (
      <>
        <p className={styles.quiet}>{t("serve.fit.line.streams", { size: sized(t, verdict.streamed_bytes) })}</p>
        {roomLine}
        {nextLine}
      </>
    );
  } else if (label === "tight" || label === "will_not_fit") {
    // The reason replaces the limit sentence when a reason is set.
    const explanation =
      reason !== null ? reasonSentence(t, reason) : limit !== null ? limitSentence(t, limit, limitStatus) : null;
    body = (
      <>
        <p className={styles.status}>
          <Status tone={toneOf[label] ?? "neutral"}>{labelWord(t, label)}</Status>
        </p>
        <p className={styles.line}>{t(label === "tight" ? "serve.fit.line.tight" : "serve.fit.line.willNotFit")}</p>
        {explanation === null ? null : <p className={styles.line}>{explanation}</p>}
        {nextLine}
        {longest.map((entry) => (
          <p key={`${entry.k_type}/${entry.v_type}`} className={styles.quiet}>
            {contextLine(t, entry)}
          </p>
        ))}
        {label === "will_not_fit" ? <p className={styles.beside}>{t("serve.fit.besideLoad")}</p> : null}
      </>
    );
  } else {
    // A label that this page does not know: the status shows its words, and the fallback explains.
    body = (
      <>
        <p className={styles.status}>
          <Status tone="neutral">{labelWord(t, label)}</Status>
        </p>
        <p className={styles.line}>{t("serve.fit.unknown.line")}</p>
        {nextLine}
      </>
    );
  }

  return (
    <div className={styles.panel} aria-busy={busy || undefined}>
      {/* While the answer is for other settings, the verdict is hidden but keeps its box. */}
      <div className={checking ? styles.covered : undefined} aria-hidden={checking || undefined}>
        {body}
        {answer.basis === "before_load" && basis !== null ? <p className={styles.quiet}>{basis}</p> : null}
        <Disclosure label={t("serve.fit.trail.title")} lazy>
          <FitTrail answer={answer} />
        </Disclosure>
      </div>
      {checking ? <p className={styles.checking}>{t("serve.fit.checking")}</p> : null}
    </div>
  );
}
