import { useId, type ReactNode } from "react";

import { useT, type StringKey } from "../strings";
import { cx } from "./cx";
import { sizeText } from "./format";
import { IconFailure } from "./icons";
import { layoutPlate, plateTicks, type PlateFill, type PlateSegment } from "./plateLayout";
import styles from "./Plate.module.css";

/** Props of the plate. */
export interface PlateProps {
  /** The name of the group of bars, for a screen reader. */
  readonly label: string;
  /** One PlateBar for each limit. */
  readonly children: ReactNode;
  readonly className?: string | undefined;
}

/**
 * Memory, as a plate (docs/brand.md 3.3): one bar for each limit, such as the
 * GPU memory share and Windows RAM. A model has to fit under every bar.
 */
export function Plate({ label, children, className }: PlateProps) {
  return (
    <div role="group" aria-label={label} className={cx(styles.plate, className)}>
      {children}
    </div>
  );
}

/** Props of one bar of the plate. */
export interface PlateBarProps {
  /** The name of the limit: "GPU memory share". */
  readonly label: string;
  /**
   * The limit, in bytes. Null means that it is not read yet. A limit that is
   * not a positive number is a failed reading, and shows as not read.
   */
  readonly limit: number | null;
  /** What uses the limit, from the left, in the order given. Each amount is in bytes. */
  readonly segments?: readonly PlateSegment[];
}

// The word for a fill that has a meaning. The swatch is a picture, and two
// hatchings are hard to tell apart, so the legend says the kind in words.
const fillKinds: Readonly<Record<Exclude<PlateFill, "solid">, StringKey>> = {
  reserved: "plate.fill.reserved",
  locked: "plate.fill.locked",
  other: "plate.fill.other",
};

/**
 * One limit, drawn like a ruler: the numbers at the ends, a tick for each
 * step, and a segment for each thing that uses the limit. Hatching marks
 * memory that is reserved or locked.
 *
 * Every amount is a count of bytes. The bar shows each one in MB or GB, with
 * its unit. An amount without a reading says so in its row, and the sum then
 * says that it is the least the true sum can be.
 *
 * The picture is hidden from a screen reader. The line above the bar and the
 * list under it say the same thing in words.
 */
export function PlateBar({ label, limit, segments = [] }: PlateBarProps) {
  const t = useT();
  const labelId = useId();
  const limitText = sizeText(t, limit);

  if (limit === null || limit <= 0 || limitText === null) {
    return (
      <div role="group" aria-labelledby={labelId} className={styles.bar}>
        <div className={styles.head}>
          <span id={labelId} className={styles.label}>
            {label}
          </span>
          <span className={styles.summary}>{t("reading.none")}</span>
        </div>
        <div className={styles.ruler} aria-hidden="true">
          <span className={styles.end}>0</span>
          <div className={cx(styles.track, styles.unknown)} />
          <span className={styles.end}>— {t("unit.gb")}</span>
        </div>
      </div>
    );
  }

  const layout = layoutPlate(limit, segments);
  const ticks = plateTicks(limit);
  const none = t("reading.none");

  return (
    <div role="group" aria-labelledby={labelId} className={styles.bar}>
      <div className={styles.head}>
        <span id={labelId} className={styles.label}>
          {label}
        </span>
        <span className={styles.summary}>
          {t(layout.partial ? "plate.usedPartial" : "plate.used", {
            used: sizeText(t, layout.used) ?? none,
            limit: limitText,
          })}
        </span>
      </div>
      <div className={styles.ruler} aria-hidden="true">
        <span className={styles.end}>0</span>
        <div className={styles.track}>
          {layout.segments.map((segment) =>
            segment.width > 0 ? (
              <span
                key={segment.id}
                className={cx(
                  styles.segment,
                  styles[segment.fill],
                  segment.alternate && styles.alternate,
                )}
                style={{ left: `${segment.start}%`, width: `${segment.width}%` }}
              />
            ) : null,
          )}
          <span className={styles.ticks}>
            {ticks.map((tick) => (
              <span
                key={tick.at}
                className={cx(styles.tick, tick.major && styles.major)}
                style={{ left: `${tick.at}%` }}
              />
            ))}
          </span>
        </div>
        <span className={styles.end}>{limitText}</span>
      </div>
      {layout.over > 0 ? (
        <p className={styles.over}>
          <IconFailure size={16} />
          {t(layout.partial ? "plate.overAtLeast" : "plate.over", {
            amount: sizeText(t, layout.over) ?? none,
          })}
        </p>
      ) : null}
      {/* The role keeps the list a list where the style sheet removes the
          bullets: one browser else drops it for a screen reader. */}
      <ul role="list" className={styles.legend}>
        {layout.segments.map((segment) => (
          <li key={segment.id} className={styles.entry}>
            {/* A row without a reading has nothing on the bar, so its swatch
                is empty and dashed, like a bar that is not read. */}
            <span
              className={
                segment.bytes === null
                  ? cx(styles.swatch, styles.missing)
                  : cx(styles.swatch, styles[segment.fill], segment.alternate && styles.alternate)
              }
              aria-hidden="true"
            />
            <span className={styles.name}>
              {segment.fill === "solid"
                ? segment.label
                : t("plate.entry", { name: segment.label, kind: t(fillKinds[segment.fill]) })}
            </span>
            <span className={styles.amount}>{sizeText(t, segment.bytes) ?? none}</span>
          </li>
        ))}
        <li className={styles.entry}>
          <span className={cx(styles.swatch, styles.free)} aria-hidden="true" />
          <span className={styles.name}>
            {t(layout.partial ? "plate.freeAtMost" : "plate.free")}
          </span>
          <span className={styles.amount}>{sizeText(t, layout.free) ?? none}</span>
        </li>
      </ul>
    </div>
  );
}
