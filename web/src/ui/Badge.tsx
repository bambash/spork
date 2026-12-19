import type { ReactNode } from "react";

import styles from "./Badge.module.css";
import { cx } from "./cx";
import {
  IconCaution,
  IconFailure,
  IconFlame,
  IconInfo,
  IconNeutral,
  IconSuccess,
  IconWaiting,
  type Icon,
} from "./icons";

/** The meaning a colour carries. The names follow docs/brand.md 3.1. */
export type Tone = "neutral" | "good" | "caution" | "failure" | "info";

/** Props of the badge. */
export interface BadgeProps {
  readonly tone?: Tone;
  /** The word or the count. A badge always holds text. */
  readonly children: ReactNode;
  readonly className?: string | undefined;
}

/**
 * A small label for a kind, a format or a count: "GGUF", "Pinned", "3". The
 * text carries the meaning; the tone only supports it.
 */
export function Badge({ tone = "neutral", children, className }: BadgeProps) {
  return <span className={cx(styles.badge, styles[tone], className)}>{children}</span>;
}

/** The state a status label shows. "live" is work in progress right now. */
export type StatusTone = Tone | "waiting" | "live";

const statusIcons: Readonly<Record<StatusTone, Icon>> = {
  neutral: IconNeutral,
  good: IconSuccess,
  caution: IconCaution,
  failure: IconFailure,
  info: IconInfo,
  waiting: IconWaiting,
  live: IconFlame,
};

/** Props of the status label. */
export interface StatusProps {
  readonly tone: StatusTone;
  /** The state as a short word: "Ready", "Loading", "Failed". */
  readonly children: ReactNode;
  readonly className?: string | undefined;
}

/**
 * The state of a thing: an icon with its own outline, and a word. The colour
 * is on the icon only, so the label reads the same in greyscale.
 */
export function Status({ tone, children, className }: StatusProps) {
  const StatusIcon = statusIcons[tone];
  return (
    <span className={cx(styles.status, className)}>
      <StatusIcon size={16} className={cx(styles.statusIcon, styles[`${tone}Icon`])} />
      <span>{children}</span>
    </span>
  );
}
