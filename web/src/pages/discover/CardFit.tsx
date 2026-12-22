import { useState, type ReactNode } from "react";

import type { CatalogVariant, FitListResponse } from "../../api/types.gen";
import { useT } from "../../strings";
import { Status } from "../../ui/Badge";
import { Disclosure } from "../../ui/Disclosure";
import { Notice } from "../../ui/Notice";
import { FitTrail } from "../serve/FitPanel";
import { labelWord } from "../serve/fit";
import { messageOf } from "../serve/messages";
import { catalogFitReason, useCatalogFitAnswer } from "./catalogFit";
import styles from "./Discover.module.css";

/** What the cards of the catalog know about the fit of the memory. */
export interface CatalogFitState {
  /** The list of labels, or undefined while it is not read or cannot be read. */
  readonly list: FitListResponse | undefined;
  /** The list is being read for the first time. */
  readonly checking: boolean;
  /** The key of the instances that hold an engine. A change asks for new numbers. */
  readonly loaded: string;
}

/** The label of a card, in the words of the Models page. A label the page does not know, or none, reads as not known. */
export function FitWord({ label }: { readonly label: string | null }) {
  const t = useT();
  const word = labelWord(t, label ?? "");
  switch (label) {
    case "tight":
      return <Status tone="caution">{word}</Status>;
    case "will_not_fit":
      return <Status tone="failure">{word}</Status>;
    default:
      return <span className={styles.quiet}>{word}</span>;
  }
}

/**
 * The memory fit of one catalog variant: a closed section whose button shows
 * the label. One press opens the numbers, which are read then. The section
 * shows nothing when the page has no list, when the variant has no download
 * source, or when the list does not have the variant and says it is truncated.
 * The label never changes the Download button.
 */
export function CatalogFit({ variant, fit }: { readonly variant: CatalogVariant; readonly fit: CatalogFitState | null }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const list = fit?.list;
  const entry = list?.models.find((item) => item.model === variant.id);
  const hasLabel = entry !== undefined && entry.label !== null;
  const answer = useCatalogFitAnswer(variant.id, open && hasLabel, fit?.loaded ?? "");

  if (fit === null || variant.download === null) {
    return null;
  }
  if (list === undefined && !fit.checking) {
    return null;
  }
  if (list?.truncated === true && entry === undefined) {
    return null;
  }

  // The numbers of this variant, once they are read. They decide the label while they are on show.
  const shown = answer.data?.model === variant.id ? answer.data : undefined;
  const label = shown !== undefined ? (shown.verdict?.label ?? null) : (entry?.label ?? null);
  const reason = shown !== undefined ? shown.unavailable : (entry?.unavailable ?? null);
  // The check covers memory only. The disk limit of a download would read as room, so a passing disk limit is left out.
  const limits = shown?.verdict?.limits.filter((item) => item.code !== "disk" || item.status !== "pass");

  const status: ReactNode =
    list === undefined ? <span className={styles.quiet}>{t("serve.fit.checking")}</span> : <FitWord label={label} />;

  let body: ReactNode;
  if (list === undefined) {
    body = <p className={styles.quiet}>{t("setup.model.fit.checking")}</p>;
  } else if (label === null) {
    body = <p className={styles.quiet}>{reason === null ? t("catalog.fit.noFacts") : catalogFitReason(t, reason)}</p>;
  } else {
    body = (
      <>
        <p className={styles.quiet}>{t("catalog.fit.basis")}</p>
        {shown?.basis === "before_load" ? <p className={styles.quiet}>{t("serve.fit.basis.before_load")}</p> : null}
        {shown === undefined ? null : <FitTrail answer={shown} limits={limits} />}
        {answer.isError ? (
          <Notice kind="failure" live title={t("catalog.fit.failed")}>
            {messageOf(t, answer.error)}
          </Notice>
        ) : shown === undefined ? (
          <p className={styles.quiet}>{t("serve.fit.checking")}</p>
        ) : null}
      </>
    );
  }

  return (
    <Disclosure label={t("catalog.fit.title")} status={status} open={open} onOpenChange={setOpen} lazy>
      <div className={styles.fitBody}>{body}</div>
    </Disclosure>
  );
}
