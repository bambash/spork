import type { UseQueryResult } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";

import { useT } from "../../strings";
import { EmptyState } from "../../ui/EmptyState";
import { formatAmount } from "../../ui/format";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import { Segmented } from "../../ui/Segmented";
import { Spinner } from "../../ui/Spinner";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import { messageOf } from "../serve/messages";
import { byModel, totalsOf } from "./usageData";
import { DayBars } from "./DayBars";
import { ReplySpeed } from "./ReplySpeed";
import {
  dayStarts,
  historyOff,
  outputByDay,
  replySpeed,
  useUsagePast,
  type TodayUsage,
  type UsageRange,
} from "./usageDays";
import styles from "./UsageHistory.module.css";

/** Half a day in milliseconds: a time at noon is on the local day that the start belongs to. */
const HALF_DAY_MS = 12 * 3_600_000;

/**
 * The output tokens of each day of a range, as bars, and the tokens by model
 * over the same days. Today comes from the timer; the past comes once for
 * each range. The range is not stored: each visit starts at 7 days.
 */
export function UsageHistory({ today }: { readonly today: UseQueryResult<TodayUsage> }) {
  const t = useT();
  const [range, setRange] = useState<UsageRange>("7");
  const todayStart = today.data?.from ?? null;
  const past = useUsagePast(range, todayStart);

  // With the history off, or with no service, Home shows no usage at all.
  if (historyOff(today)) {
    return null;
  }

  const control = (
    <Segmented<UsageRange>
      label={t("home.usage.range")}
      options={[
        { value: "7", label: t("usage.span.week") },
        { value: "30", label: t("usage.span.month") },
        { value: "90", label: t("home.usage.range90") },
      ]}
      value={range}
      onChange={setRange}
    />
  );

  let body: ReactNode;
  if (today.data === undefined || past.data === undefined) {
    if (past.isError || today.isError) {
      body = (
        <Notice kind="failure" title={t("usage.failed")}>
          {messageOf(t, past.isError ? past.error : today.error)}
        </Notice>
      );
    } else {
      body = (
        <p className={styles.quiet}>
          <Spinner size={16} /> {t("usage.reading")}
        </p>
      );
    }
  } else {
    const hours = [...past.data.hours, ...today.data.answer.hours];
    const totals = totalsOf(hours);
    if (totals.requests + totals.prompt + totals.output === 0) {
      body = <EmptyState title={t("usage.empty.title")}>{t("usage.empty.hint")}</EmptyState>;
    } else {
      // The starts follow the day of today, as the daemon cuts it: local midnight, cut to its hour.
      const starts = dayStarts(new Date(today.data.from + HALF_DAY_MS), Number(range));
      body = (
        <>
          <DayBars days={outputByDay(hours, starts)} />
          <Table caption={t("home.usage.models")}>
              <THead>
                <TR>
                  <TH>{t("usage.col.model")}</TH>
                  <TH numeric>{t("usage.col.requests")}</TH>
                  <TH numeric>{t("usage.col.prompt")}</TH>
                  <TH numeric>{t("usage.col.output")}</TH>
                  <TH numeric>{t("usage.col.replySpeed")}</TH>
                </TR>
              </THead>
              <TBody>
                {byModel(hours).map((row) => (
                  <TR key={row.model}>
                    <TH scope="row">{row.model}</TH>
                    <TD numeric>{formatAmount(row.requests)}</TD>
                    <TD numeric>{formatAmount(row.prompt)}</TD>
                    <TD numeric>{formatAmount(row.output)}</TD>
                    <TD numeric>
                      <ReplySpeed speed={replySpeed(hours.filter((hour) => hour.model === row.model))?.speed ?? null} />
                    </TD>
                  </TR>
                ))}
              </TBody>
          </Table>
        </>
      );
    }
  }

  return (
    <Section title={t("home.usage.title")}>
      {control}
      {body}
      <p>
        <Link href="/usage">{t("home.usage.log")}</Link>
      </p>
    </Section>
  );
}
