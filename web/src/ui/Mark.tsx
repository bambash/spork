// The mark (docs/brand.md section 4): a spork seen from above, tilted 20
// degrees, with a four-point spark off the tip of one tine. The spork is the
// text colour. The spark is copper, or the text colour for one-colour use.
//
// The spork is a spoon bowl with two notches cut into its tip, which leaves
// three short tines. There are two drawings. The small one is for 16 to 24
// pixels: a wider bowl, wider notches, a thicker handle and a larger spark,
// so each part still shows at that size. public/favicon.svg holds a copy of
// the small drawing, and a test keeps the two the same.

import type { SVGProps } from "react";

import { useT } from "../strings";
import { cx } from "./cx";
import styles from "./Mark.module.css";

/** Props of the mark. */
export interface MarkProps extends Omit<SVGProps<SVGSVGElement>, "children"> {
  /** The size in CSS pixels. Up to 24 pixels the small drawing is used. */
  readonly size?: number;
  /** Forces one of the two drawings. The default picks by size. */
  readonly drawing?: "small" | "large";
  /** The colour of the spark. "ink" gives the one-colour mark. */
  readonly spark?: "copper" | "ink";
  /** A name for assistive technology. Without it the mark is hidden from it. */
  readonly label?: string;
}

/** The largest size, in CSS pixels, that uses the small drawing. */
export const SMALL_MARK_MAX = 24;

// Both sporks are drawn upright around the origin, bowl up, and tilted by a
// transform. The outline runs from the end of the handle up the left side,
// over the three tines, and down the right side.

/** The spork of the large drawing, on a 48-unit square. */
const SPORK_LARGE =
  "M 0 21 A 2.1 2.1 0 0 1 -2.1 18.9 L -1.6 3.8 C -1.6 1 -7.9 -1.1 -7.9 -9.5 " +
  "A 7.9 10.5 0 0 1 -5.2 -17.4 Q -4.4 -18.22 -4.28 -17.42 L -3.65 -13.55 " +
  "A 0.75 0.75 0 0 0 -2.15 -13.55 L -1.52 -19.03 Q -1.4 -19.83 -0.6 -19.97 " +
  "A 7.9 10.5 0 0 1 0.6 -19.97 Q 1.4 -19.83 1.52 -19.03 L 2.15 -13.55 " +
  "A 0.75 0.75 0 0 0 3.65 -13.55 L 4.28 -17.42 Q 4.4 -18.22 5.2 -17.4 " +
  "A 7.9 10.5 0 0 1 7.9 -9.5 C 7.9 -1.1 1.6 1 1.6 3.8 L 2.1 18.9 " +
  "A 2.1 2.1 0 0 1 0 21 Z";

const LARGE_TRANSFORM = "translate(17.48 26.03) rotate(20) scale(0.9)";

/** The spork of the small drawing, on a 16-unit square. */
const SPORK_SMALL =
  "M 0 6.5 A 1 1 0 0 1 -1 5.5 L -0.9 2.3 C -0.9 1.1 -3.8 0.9 -3.8 -2.4 " +
  "A 3.8 4.5 0 0 1 -2.6 -5.68 Q -2.3 -5.98 -2.25 -5.68 L -1.9 -3.95 " +
  "A 0.45 0.45 0 0 0 -1 -3.95 L -0.64 -6.54 Q -0.6 -6.84 -0.3 -6.89 " +
  "A 3.8 4.5 0 0 1 0.3 -6.89 Q 0.6 -6.84 0.65 -6.54 L 1 -3.95 " +
  "A 0.45 0.45 0 0 0 1.9 -3.95 L 2.26 -5.68 Q 2.3 -5.98 2.6 -5.68 " +
  "A 3.8 4.5 0 0 1 3.8 -2.4 C 3.8 0.9 0.9 1.1 0.9 2.3 L 1 5.5 " +
  "A 1 1 0 0 1 0 6.5 Z";

const SMALL_TRANSFORM = "translate(5.06 8.64) rotate(20)";

/** A four-point spark around a centre, with longer vertical points. */
function sparkPath(cx: number, cy: number, rx: number, ry: number, k: number): string {
  // Two decimals are enough for the drawing, and they keep the path free of
  // floating-point noise, so the favicon can hold the same text.
  const n = (value: number): number => Math.round(value * 100) / 100;
  return (
    `M${n(cx)} ${n(cy - ry)}` +
    `Q${n(cx + k)} ${n(cy - k)} ${n(cx + rx)} ${n(cy)}` +
    `Q${n(cx + k)} ${n(cy + k)} ${n(cx)} ${n(cy + ry)}` +
    `Q${n(cx - k)} ${n(cy + k)} ${n(cx - rx)} ${n(cy)}` +
    `Q${n(cx - k)} ${n(cy - k)} ${n(cx)} ${n(cy - ry)}Z`
  );
}

/** The Spork mark. */
export function Mark({ size = 32, drawing, spark = "copper", label, ...rest }: MarkProps) {
  const small = drawing ? drawing === "small" : size <= SMALL_MARK_MAX;
  const sparkFill = spark === "copper" ? "var(--copper)" : "currentColor";
  return (
    <svg
      width={size}
      height={size}
      viewBox={small ? "0 0 16 16" : "0 0 48 48"}
      fill="currentColor"
      focusable="false"
      data-mark={small ? "small" : "large"}
      {...(label ? { role: "img", "aria-label": label } : { "aria-hidden": true })}
      {...rest}
    >
      {small ? (
        <>
          <path d={SPORK_SMALL} transform={SMALL_TRANSFORM} />
          <path d={sparkPath(12.27, 3.81, 2.1, 2.6, 0.4)} fill={sparkFill} />
        </>
      ) : (
        <>
          <path d={SPORK_LARGE} transform={LARGE_TRANSFORM} />
          <path d={sparkPath(33.83, 9.72, 4.4, 5.6, 0.85)} fill={sparkFill} />
        </>
      )}
    </svg>
  );
}

/**
 * The spark alone, as a small glyph in the text colour. The rail uses it to
 * mark the current page.
 */
export function Spark(props: Omit<SVGProps<SVGSVGElement>, "children">) {
  return (
    <svg viewBox="0 0 9 11" fill="currentColor" aria-hidden="true" focusable="false" {...props}>
      <path d={sparkPath(4.5, 5.5, 4.5, 5.5, 0.7)} />
    </svg>
  );
}

/** Props of the wordmark. */
export interface WordmarkProps {
  readonly className?: string | undefined;
}

/**
 * The name of the product in the display face. It stands beside the mark in
 * the masthead, and the two together are the lockup.
 */
export function Wordmark({ className }: WordmarkProps) {
  const t = useT();
  return <span className={cx(styles.wordmark, className)}>{t("app.name")}</span>;
}
