import type { CSSProperties } from "react";

import { useT } from "../../strings";
import { cx } from "../../ui/cx";
import { formatAmount } from "../../ui/format";
import { dayDate, formatCompact, type UsageDay } from "./usageDays";
import styles from "./DayBars.module.css";

const weekday = new Intl.DateTimeFormat("en", { weekday: "short" });
const monthDay = new Intl.DateTimeFormat("en", { month: "short", day: "numeric" });

/** The gap between bars, in pixels: wide for a week, narrow for a longer range. */
function gapOf(days: number): number {
  if (days <= 7) {
    return 6;
  }
  return days <= 30 ? 2 : 1;
}

/**
 * The output tokens of each day, as bars. The drawing is HTML and CSS, and
 * the screen reader gets a table with a row for each day instead. A visible
 * line under the bars gives the sum and the highest day for everyone. A day
 * with no tokens has no bar. The last day is today, and it is filled.
 */
export function DayBars({ days }: { readonly days: readonly UsageDay[] }) {
  const t = useT();
  const short = days.length <= 7;
  const last = days.length - 1;
  const total = days.reduce((sum, day) => sum + day.output, 0);
  const highest = days.reduce<number>((best, day, index) => (day.output > (days[best]?.output ?? 0) ? index : best), -1);
  const max = days[highest]?.output ?? 0;

  const dayText = (index: number): string => {
    const day = days[index];
    if (day === undefined) {
      return "";
    }
    const date = monthDay.format(dayDate(day.start));
    return index === last ? `${t("home.usage.today")}, ${date}` : date;
  };

  const summary =
    highest < 0
      ? `${t("home.today.output")}: ${formatAmount(total)}`
      : t("home.usage.summary", {
          total: formatAmount(total),
          day: dayText(highest),
          count: formatAmount(max),
        });

  const style = { "--days": String(days.length), "--gap": `${gapOf(days.length)}px` } as CSSProperties;

  return (
    <div className={styles.chart}>
      <div className={cx(styles.plot, short && styles.week)} style={style} aria-hidden="true">
        {days.map((day, index) => {
          const height = max > 0 ? (day.output / max) * 100 : 0;
          return (
            <div key={day.start} className={styles.column}>
              {short ? <span className={styles.value}>{formatCompact(day.output)}</span> : null}
              <div className={styles.track}>
                {day.output > 0 ? (
                  <div
                    className={cx(styles.bar, index === last && styles.today)}
                    style={{ height: `${height}%` }}
                  />
                ) : null}
              </div>
              {short ? (
                <span className={styles.name}>
                  {index === last ? t("home.usage.today") : weekday.format(dayDate(day.start))}
                </span>
              ) : null}
            </div>
          );
        })}
      </div>
      {short ? null : (
        <div className={styles.ends}>
          <span>{dayText(0)}</span>
          <span>{t("home.usage.today")}</span>
        </div>
      )}
      <p className={styles.summary}>{summary}</p>
      {/* The class goes on a wrapper: a table ignores the size and the overflow of the class. */}
      <div className="visually-hidden">
        <table>
          <caption>{t("home.usage.byDay")}</caption>
          <thead>
            <tr>
              <th scope="col">{t("home.usage.day")}</th>
              <th scope="col">{t("home.today.output")}</th>
            </tr>
          </thead>
          <tbody>
            {days.map((day, index) => (
              <tr key={day.start}>
                <th scope="row">{dayText(index)}</th>
                <td>{formatAmount(day.output)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
