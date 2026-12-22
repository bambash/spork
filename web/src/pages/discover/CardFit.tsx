import { useState, type ReactNode } from "react";

import type { CatalogVariant, FitAnswer, FitListResponse } from "../../api/types.gen";
import { useT } from "../../strings";
import { Status } from "../../ui/Badge";
import { Disclosure } from "../../ui/Disclosure";
import { Notice } from "../../ui/Notice";
import { FitTrail } from "../serve/FitPanel";
import { labelWord } from "../serve/fit";
import { messageOf } from "../serve/messages";
import { catalogFitReason, useCatalogFitAnswer } from "./catalogFit";
import styles from "./Discover.module.css";

/** What the cards know about the fit of the memory. */
export interface CatalogFitState {
  /** The list of labels. While a read runs, it is the list of the earlier key. Undefined before the first answer. */
  readonly list: FitListResponse | undefined;
  /** The section waits for the list: the engines or the fleet are not read yet, or the list is read for the first time. */
  readonly checking: boolean;
  /** A read of the list or of the engines is under way. The label reads Checking… meanwhile. */
  readonly reading: boolean;
  /** The key of the instances that are active. A change asks for new numbers. */
  readonly loaded: string;
  /** The read of the list failed. The section stays and says that the fit is not known. */
  readonly failed: boolean;
  /** When the list was read, in milliseconds. Numbers from before it belong to an earlier list. */
  readonly readAt: number;
}

/**
 * The label of a card, in the words of the Models page. A label the page does not
 * know, or none, reads as not known. All label words share one size and weight;
 * the icon of a status carries the difference.
 */
export function FitWord({ label }: { readonly label: string | null }) {
  const t = useT();
  const word = labelWord(t, label ?? "");
  switch (label) {
    case "tight":
      return (
        <Status tone="caution" className={styles.fitWord}>
          {word}
        </Status>
      );
    case "will_not_fit":
      return (
        <Status tone="failure" className={styles.fitWord}>
          {word}
        </Status>
      );
    default:
      return <span className={styles.fitWord}>{word}</span>;
  }
}

/**
 * The memory fit of one catalog variant: a closed section whose button shows the
 * label of the current list. One press opens the numbers, which are read then.
 * The label never comes from the numbers. While a read runs, an open section
 * keeps the numbers from before the read, so its height stays and new numbers
 * never show beside Checking…. The section shows nothing when the page does not
 * check the fit, when the variant has no download source, when the route is
 * missing, or when a truncated list has no entry for the variant. After a failed
 * read the section stays and reads as not known.
 */
export function CardFit({
  variant,
  fit,
  forModel,
}: {
  readonly variant: CatalogVariant;
  readonly fit: CatalogFitState | null;
  /** Ends the name of the button: the model of the card. */
  readonly forModel: string;
}) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const list = fit?.list;
  const entry = list?.models.find((item) => item.model === variant.id);
  const label = entry?.label ?? null;
  const reason = entry?.unavailable ?? null;
  const answer = useCatalogFitAnswer(variant.id, open && label !== null, fit?.loaded ?? "");
  // The numbers that the section keeps during a read. The state is set in the render, as Disclosure does.
  const [held, setHeld] = useState<FitAnswer | undefined>(undefined);
  // When the list was read that the open section last showed with its numbers at rest.
  const [together, setTogether] = useState(0);
  const readAt = fit?.readAt ?? 0;
  const reading = fit?.reading ?? false;
  const answerData: FitAnswer | undefined = answer.data?.model === variant.id ? answer.data : undefined;
  const current = answerData !== undefined && (!answer.isPlaceholderData || answer.isFetching);
  const settled = label !== null && !answer.isError && current ? answerData : undefined;
  // While the list is read, the section keeps the numbers from before the read, so new numbers never show beside Checking….
  if (!reading && held !== settled) {
    setHeld(settled);
  }
  if (open && !reading && settled !== undefined && !answer.isFetching && together !== readAt) {
    setTogether(readAt);
  }
  const shown = reading ? held : settled;
  // The numbers on screen are older than the list, and never stood beside it: the label waits for the new ones.
  // A second open reads the numbers again, and keeps a label that already stood beside them.
  const renewing =
    shown !== undefined && answer.isFetching && answer.dataUpdatedAt < readAt && together !== readAt;

  if (fit === null || variant.download === null) {
    return null;
  }
  if (list === undefined && !fit.checking && !fit.failed) {
    return null;
  }
  if (list?.truncated === true && entry === undefined) {
    return null;
  }

  const status: ReactNode =
    reading || renewing ? (
      <span className={styles.fitWord}>{t("serve.fit.checking")}</span>
    ) : (
      <FitWord label={label} />
    );

  // The check covers memory only. The disk limit of a download would read as room, so a passing disk limit is left out.
  const limits = shown?.verdict?.limits.filter((item) => item.code !== "disk" || item.status !== "pass");

  let body: ReactNode;
  if (list === undefined) {
    body = <p className={styles.quiet}>{t(fit.failed ? "catalog.fit.listFailed" : "setup.model.fit.checking")}</p>;
  } else if (label === null) {
    body = <p className={styles.quiet}>{reason === null ? t("catalog.fit.noFacts") : catalogFitReason(t, reason)}</p>;
  } else {
    body = (
      <>
        <p className={styles.quiet}>{t("catalog.fit.basis")}</p>
        {shown?.basis === "before_load" ? <p className={styles.quiet}>{t("serve.fit.basis.before_load")}</p> : null}
        {shown === undefined ? null : <FitTrail answer={shown} limits={limits} />}
        {answer.isError && !reading ? (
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
    <Disclosure
      label={t("catalog.fit.title")}
      status={status}
      nameSuffix={forModel}
      open={open}
      onOpenChange={setOpen}
      lazy
    >
      <div className={styles.fitBody}>{body}</div>
    </Disclosure>
  );
}
