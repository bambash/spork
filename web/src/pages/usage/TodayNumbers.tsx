import type { UseQueryResult } from "@tanstack/react-query";
import type { ReactNode } from "react";

import { useT, type Translate } from "../../strings";
import { Card } from "../../ui/Card";
import { Command } from "../../ui/Command";
import { formatAmount, formatPercent } from "../../ui/format";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import { Spinner } from "../../ui/Spinner";
import { formatClockTime } from "../serve/fleet";
import { messageOf } from "../serve/messages";
import { cacheShare, HISTORY_ON_COMMAND, totalsOf } from "./usageData";
import { ReplySpeed } from "./ReplySpeed";
import { formatCompact, historyOff, replySpeed, uncountedOf, type TodayUsage } from "./usageDays";
import styles from "./TodayNumbers.module.css";

/** A count with its words: "No errors", "1 error", "3 errors". */
function errorsText(t: Translate, count: number): string {
  if (count === 0) {
    return t("home.today.errors.none");
  }
  return count === 1 ? t("home.today.errors.one") : t("home.today.errors.other", { count: formatAmount(count) });
}

/**
 * A share of cache hits. A share above 0 that rounds to 0% shows as under 1%,
 * never as 0%. No share at all is None.
 */
function cacheText(t: Translate, share: number | null): string {
  if (share === null) {
    return t("usage.cell.none");
  }
  return share > 0 && share < 0.01 ? t("home.today.cacheUnder") : formatPercent(share);
}

/**
 * A figure of a million or more: the short form for the eye, and the whole
 * number for a screen reader. A smaller figure is the whole number.
 */
function Figure({ value }: { readonly value: number }) {
  if (value < 1_000_000) {
    return <>{formatAmount(value)}</>;
  }
  return (
    <>
      <span aria-hidden="true">{formatCompact(value)}</span>
      <span className="visually-hidden">{formatAmount(value)}</span>
    </>
  );
}

/** The note under the reply speed: how many streamed replies the speed is made of. */
function speedNote(t: Translate, replies: number): string {
  return replies === 1 ? t("home.today.speedNoteOne") : t("home.today.speedNote", { count: formatAmount(replies) });
}

/**
 * The four numbers of today: the requests, the output tokens, the cache hits
 * and the reply speed, each with a note. The day starts at local midnight. A
 * share of cache hits with no cached token is None, never 0%. A speed with no
 * streamed reply that has a time is None. A measured zero is a number.
 */
function Tiles({ today }: { readonly today: TodayUsage }) {
  const t = useT();
  const totals = totalsOf(today.answer.hours);
  // No prompt token, or no cached token, is no share: the engines gave no hit to count.
  const share = totals.cached > 0 ? cacheShare(totals.cached, totals.prompt) : null;
  const speed = replySpeed(today.answer.hours);
  const uncounted = uncountedOf(today.answer.hours);
  return (
    <>
      <Card>
        <div className={styles.strip}>
          <dl className={styles.tiles}>
            <div className={styles.tile}>
              <dt>{t("home.today.requests")}</dt>
              <dd className={styles.figure}>
                <Figure value={totals.requests} />
              </dd>
              <dd className={styles.note}>{errorsText(t, totals.errors)}</dd>
            </div>
            <div className={styles.tile}>
              <dt>{t("home.today.output")}</dt>
              <dd className={styles.figure}>
                <Figure value={totals.output} />
              </dd>
              <dd className={styles.note}>{t("home.today.prompt", { count: formatAmount(totals.prompt) })}</dd>
            </div>
            <div className={styles.tile}>
              <dt>{t("home.today.cache")}</dt>
              <dd className={styles.figure}>{cacheText(t, share)}</dd>
              <dd className={styles.note}>{share === null ? t("home.today.cacheNone") : t("home.today.cacheNote")}</dd>
            </div>
            <div className={styles.tile}>
              <dt>{t("home.today.speed")}</dt>
              <dd className={styles.figure}>
                <ReplySpeed speed={speed?.speed ?? null} />
              </dd>
              <dd className={styles.note}>{speed === null ? t("home.today.speedNone") : speedNote(t, speed.replies)}</dd>
            </div>
          </dl>
        </div>
      </Card>
      {uncounted > 0 ? (
        <p className={styles.hint}>
          {uncounted === 1 ? t("home.today.uncountedOne") : t("home.today.uncountedOther", { count: formatAmount(uncounted) })}
        </p>
      ) : null}
    </>
  );
}

/**
 * The numbers of today on Home. The history can be off, or the daemon can
 * lack the service. Then the part shows a notice and no number. While the
 * first read is on its way, it shows a spinner.
 */
export function TodayNumbers({ today }: { readonly today: UseQueryResult<TodayUsage> }) {
  const t = useT();
  const off = historyOff(today);
  const notAvailable = off && today.data === undefined;
  let body: ReactNode;
  if (notAvailable) {
    body = (
      <Notice kind="info" title={t("usage.notAvailable.title")}>
        {t("usage.notAvailable.body")}
      </Notice>
    );
  } else if (today.data === undefined && today.isError) {
    body = (
      <Notice kind="failure" title={t("usage.failed")}>
        {messageOf(t, today.error)}
      </Notice>
    );
  } else if (today.data === undefined) {
    body = (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("usage.reading")}
      </p>
    );
  } else if (off) {
    body = (
      <Notice kind="info" title={t("usage.history.off.title")}>
        <p>{t("home.today.off")}</p>
        <Command command={HISTORY_ON_COMMAND} label={t("usage.history.off.command")} />
        <p>
          <Link href="/usage">{t("home.usage.log")}</Link>
        </p>
      </Notice>
    );
  } else {
    body = <Tiles today={today.data} />;
  }
  // The heading shows the true start of the read, so it always agrees with the numbers under it.
  const start = today.data && !off ? formatClockTime(new Date(today.data.from).toISOString()) : null;
  const since = start !== null ? t("home.today.since", { time: start }) : undefined;
  return (
    <Section title={t("home.today.title")} aside={since}>
      {body}
    </Section>
  );
}
