import { useRef, useState, type ReactNode } from "react";

import type { UsageHour, UsageRequest } from "../../api/types.gen";
import { useT, type StringKey, type Translate } from "../../strings";
import { Button } from "../../ui/Button";
import { Command } from "../../ui/Command";
import { Dialog } from "../../ui/Dialog";
import { EmptyState } from "../../ui/EmptyState";
import { formatAmount, formatPercent } from "../../ui/format";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import { Segmented } from "../../ui/Segmented";
import { Spinner } from "../../ui/Spinner";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import { isNotAvailable } from "../serve/fleet";
import { messageOf } from "../serve/messages";
import {
  apiKey,
  byModel,
  cacheShare,
  formatRequestTime,
  HISTORY_ON_COMMAND,
  shareOf,
  totalsOf,
  useClearUsage,
  useUsageHistory,
  useUsageRequests,
  type Span,
} from "./usageData";
import { replySpeed, replySpeedText } from "./usageDays";
import styles from "./Usage.module.css";

/** A count of tokens, or "None" when the reply had no usage object. */
function countText(t: Translate, value: number | null): string {
  return value === null ? t("usage.cell.none") : formatAmount(value);
}

/** A time in seconds with its unit, or "None". */
function secondsText(t: Translate, seconds: number | null): string {
  return seconds === null
    ? t("usage.cell.none")
    : t("amount.unit", { amount: formatAmount(seconds), unit: t("unit.seconds") });
}

/** A speed in tokens per second with its unit, or "None". */
function speedText(t: Translate, speed: number | null): string {
  return speed === null
    ? t("usage.cell.none")
    : t("amount.unit", { amount: formatAmount(speed), unit: t("unit.tokensPerSecond") });
}

/** The totals of the span, with the cache efficiency. */
function Totals({ hours }: { readonly hours: readonly UsageHour[] }) {
  const t = useT();
  const totals = totalsOf(hours);
  const share = cacheShare(totals.cached, totals.prompt);
  const rows: readonly (readonly [StringKey, string])[] = [
    ["usage.totals.requests", formatAmount(totals.requests)],
    ["usage.totals.errors", formatAmount(totals.errors)],
    ["usage.totals.prompt", formatAmount(totals.prompt)],
    ["usage.totals.cached", formatAmount(totals.cached)],
    ["usage.totals.output", formatAmount(totals.output)],
    ["usage.totals.cache", share === null ? t("usage.cell.none") : formatPercent(share)],
    ["usage.totals.speed", replySpeedText(t, replySpeed(hours)?.speed ?? null)],
  ];
  return (
    <>
      <dl className={styles.totals}>
        {rows.map(([key, value]) => (
          <div key={key} className={styles.total}>
            <dt>{t(key)}</dt>
            <dd>{value}</dd>
          </div>
        ))}
      </dl>
      <p className={styles.hint}>{t("usage.totals.cacheHint")}</p>
    </>
  );
}

/**
 * Tokens by model. The table is the chart: each row has its numbers and a
 * bar of its share of all tokens, drawn like print, hatched for the prompt
 * and solid for the output, so it reads in greyscale.
 */
function ByModel({ hours }: { readonly hours: readonly UsageHour[] }) {
  const t = useT();
  const rows = byModel(hours);
  const all = rows.reduce((sum, row) => sum + row.prompt + row.output, 0);
  return (
    <>
      <Table caption={t("usage.models.caption")}>
        <THead>
          <TR>
            <TH>{t("usage.col.model")}</TH>
            <TH numeric>{t("usage.col.requests")}</TH>
            <TH numeric>{t("usage.col.prompt")}</TH>
            <TH numeric>{t("usage.col.output")}</TH>
            <TH numeric>{t("usage.col.cache")}</TH>
            <TH numeric>{t("usage.col.replySpeed")}</TH>
            <TH>{t("usage.col.share")}</TH>
          </TR>
        </THead>
        <TBody>
          {rows.map((row) => {
            const cache = cacheShare(row.cached, row.prompt);
            const speed = replySpeed(hours.filter((hour) => hour.model === row.model))?.speed ?? null;
            return (
              <TR key={row.model}>
                <TH scope="row">{row.model}</TH>
                <TD numeric>{formatAmount(row.requests)}</TD>
                <TD numeric>{formatAmount(row.prompt)}</TD>
                <TD numeric>{formatAmount(row.output)}</TD>
                <TD numeric>{cache === null ? t("usage.cell.none") : formatPercent(cache)}</TD>
                <TD numeric>{replySpeedText(t, speed)}</TD>
                <TD>
                  <div className={styles.share}>
                    <div className={styles.track} aria-hidden="true">
                      <div className={styles.prompt} style={{ width: `${shareOf(row.prompt, all) * 100}%` }} />
                      <div className={styles.output} style={{ width: `${shareOf(row.output, all) * 100}%` }} />
                    </div>
                    <span className={styles.percent}>{formatPercent(shareOf(row.prompt + row.output, all))}</span>
                  </div>
                </TD>
              </TR>
            );
          })}
        </TBody>
      </Table>
      <p className={styles.hint}>{t("usage.models.legend")}</p>
    </>
  );
}

/** The request log, newest first, with the parts of the time of each request. */
function RequestLog({ requests, capacity }: { readonly requests: readonly UsageRequest[]; readonly capacity: number }) {
  const t = useT();
  return (
    <>
      <Table caption={t("usage.requests.caption", { count: capacity })}>
        <THead>
          <TR>
            <TH>{t("usage.col.time")}</TH>
            <TH>{t("usage.col.model")}</TH>
            <TH>{t("usage.col.api")}</TH>
            <TH numeric>{t("usage.col.status")}</TH>
            <TH numeric>{t("usage.col.prompt")}</TH>
            <TH numeric>{t("usage.col.cached")}</TH>
            <TH numeric>{t("usage.col.output")}</TH>
            <TH numeric>{t("usage.col.loadWait")}</TH>
            <TH numeric>{t("usage.col.firstToken")}</TH>
            <TH numeric>{t("usage.col.total")}</TH>
            <TH numeric>{t("usage.col.speed")}</TH>
            <TH>{t("usage.col.key")}</TH>
          </TR>
        </THead>
        <TBody>
          {requests.map((request, index) => (
            <TR key={`${request.at}-${index}`}>
              <TD mono>{formatRequestTime(request.at) ?? t("usage.cell.none")}</TD>
              <TD>{request.model}</TD>
              <TD>{t(apiKey(request.api))}</TD>
              <TD numeric>{request.status}</TD>
              <TD numeric>{countText(t, request.prompt_tokens)}</TD>
              <TD numeric>{countText(t, request.cached_tokens)}</TD>
              <TD numeric>{countText(t, request.output_tokens)}</TD>
              <TD numeric>{secondsText(t, request.load_wait_seconds)}</TD>
              <TD numeric>{secondsText(t, request.first_token_seconds)}</TD>
              <TD numeric>{secondsText(t, request.total_seconds)}</TD>
              <TD numeric>{speedText(t, request.decode_tokens_per_second)}</TD>
              <TD>{request.key_name || t("usage.cell.none")}</TD>
            </TR>
          ))}
        </TBody>
      </Table>
      <p className={styles.hint}>{t("usage.requests.partsHint")}</p>
      <p className={styles.hint}>{t("usage.requests.speedHint")}</p>
    </>
  );
}

/**
 * The Usage page: the totals of a span, the tokens by model, the cache
 * efficiency and the request log, read again on a timer while the page is
 * shown, and a clear with a confirm.
 */
export function Usage() {
  const t = useT();
  const [span, setSpan] = useState<Span>("today");
  const history = useUsageHistory(span);
  const requests = useUsageRequests();
  const clear = useClearUsage();
  const [asking, setAsking] = useState(false);
  const keep = useRef<HTMLButtonElement>(null);

  if ((history.isError && isNotAvailable(history.error)) || (requests.isError && isNotAvailable(requests.error))) {
    return (
      <div className={styles.usage}>
        <Notice kind="info" title={t("usage.notAvailable.title")}>
          {t("usage.notAvailable.body")}
        </Notice>
      </div>
    );
  }

  const hours = history.data?.hours ?? [];
  const log = requests.data?.requests ?? [];
  const enabled = history.data?.enabled ?? true;

  let body: ReactNode;
  if (history.isPending || requests.isPending) {
    body = (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("usage.reading")}
      </p>
    );
  } else if (history.isError || requests.isError) {
    body = (
      <Notice kind="failure" title={t("usage.failed")}>
        {messageOf(t, history.isError ? history.error : requests.error)}
      </Notice>
    );
  } else if (hours.length === 0 && log.length === 0) {
    body = <EmptyState title={t("usage.empty.title")}>{t("usage.empty.hint")}</EmptyState>;
  } else {
    body = (
      <>
        <Section title={t("usage.totals.title")}>
          <Totals hours={hours} />
        </Section>
        <Section title={t("usage.models.title")}>
          <ByModel hours={hours} />
        </Section>
        <Section title={t("usage.requests.title")}>
          <RequestLog requests={log} capacity={requests.data?.capacity ?? 0} />
        </Section>
      </>
    );
  }

  return (
    <div className={styles.usage}>
      <div className={styles.controls}>
        <Segmented<Span>
          label={t("usage.span")}
          options={[
            { value: "today", label: t("usage.span.today") },
            { value: "week", label: t("usage.span.week") },
            { value: "month", label: t("usage.span.month") },
          ]}
          value={span}
          onChange={setSpan}
        />
        <Button
          busy={clear.isPending}
          onClick={() => {
            clear.reset();
            setAsking(true);
          }}
        >
          {t("action.clearUsage")}
        </Button>
      </div>
      {clear.isSuccess ? <Notice kind="success" live title={t("usage.cleared")} /> : null}
      {clear.isError ? (
        <Notice kind="failure" live title={t("usage.clear.failed")}>
          {messageOf(t, clear.error)}
        </Notice>
      ) : null}
      {enabled ? null : (
        <Notice kind="info" title={t("usage.history.off.title")}>
          <p>{t("usage.history.off.body")}</p>
          <Command command={HISTORY_ON_COMMAND} label={t("usage.history.off.command")} />
        </Notice>
      )}
      {body}
      <p className={styles.hint}>
        {history.data ? <span>{`${t("usage.history.retention", { days: history.data.retention_days })} `}</span> : null}
        <span>{t("usage.grid.later")}</span>
      </p>
      <Dialog
        open={asking}
        onClose={() => setAsking(false)}
        kind="confirm"
        title={t("usage.clear.title")}
        initialFocus={keep}
        actions={
          <>
            <Button ref={keep} onClick={() => setAsking(false)}>
              {t("action.cancel")}
            </Button>
            <Button
              variant="destructive"
              onClick={() => {
                setAsking(false);
                clear.mutate();
              }}
            >
              {t("action.clear")}
            </Button>
          </>
        }
      >
        <p>{t("usage.clear.body")}</p>
      </Dialog>
    </div>
  );
}
