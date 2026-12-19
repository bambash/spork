// The formatters that the components share. Every number a user reads goes
// through one of them, so the same amount reads the same everywhere. The
// string table is in English, so they format for English.

import type { Translate } from "../strings";

const amountFormat = new Intl.NumberFormat("en", { maximumFractionDigits: 1 });
const wholeFormat = new Intl.NumberFormat("en", { maximumFractionDigits: 0 });
const percentFormat = new Intl.NumberFormat("en", { style: "percent", maximumFractionDigits: 0 });

// An amount above zero that rounds to zero shows as less than `least`, the
// smallest amount that the format can show. A small real amount then never
// reads as nothing.
function formatWith(format: Intl.NumberFormat, least: number, value: number): string {
  const text = format.format(value);
  return value > 0 && text === format.format(0) ? `<${format.format(least)}` : text;
}

/**
 * Formats an amount with one decimal at most, and with a comma between
 * thousands: "19.6", "12,345".
 *
 * An amount above zero that rounds to zero shows as "<0.1". Give it a finite
 * number that is not negative: the caller decides what a reading that cannot
 * be right shows.
 */
export function formatAmount(value: number): string {
  return formatWith(amountFormat, 0.1, value);
}

// Formats an amount as a whole number: "310", "1,023". An amount above zero
// that rounds to zero shows as "<1".
function formatWhole(value: number): string {
  return formatWith(wholeFormat, 1, value);
}

/** The units of a size. One MB is 2^20 bytes, and one GB is 2^30 bytes. */
export type SizeUnit = "MB" | "GB";

/** A size, ready to show: the amount as text, and its unit. */
export interface Size {
  readonly amount: string;
  readonly unit: SizeUnit;
}

const MB = 2 ** 20;
const GB = 2 ** 30;

/**
 * Turns a count of bytes into the amount and the unit to show: MB below
 * 1 GB, and GB from there. An amount in MB is a whole number, and an amount
 * in GB has one decimal at most. The units are powers of 2^10, as in
 * Windows, so a size equals what Task Manager, Explorer and the firmware
 * setup show (docs/design.md section 2.4, docs/brand.md section 2, rule 3).
 *
 * It returns null for a count that cannot be right: a negative number, or
 * one that is not finite.
 */
export function formatBytes(bytes: number): Size | null {
  if (!Number.isFinite(bytes) || bytes < 0) {
    return null;
  }
  if (bytes < GB) {
    const amount = formatWhole(bytes / MB);
    // A size just under 1 GB rounds to 1,024 MB. It shows as 1 GB.
    if (amount !== formatWhole(GB / MB)) {
      return { amount, unit: "MB" };
    }
  }
  return { amount: formatAmount(bytes / GB), unit: "GB" };
}

/**
 * Returns the text of a size in bytes, with its unit: "19.6 GB". The words
 * come from the string table. It returns null when the size is missing or
 * cannot be right, so the caller shows "No reading yet" and never a number.
 */
export function sizeText(t: Translate, bytes: number | null | undefined): string | null {
  const size = typeof bytes === "number" ? formatBytes(bytes) : null;
  if (!size) {
    return null;
  }
  return t("amount.unit", {
    amount: size.amount,
    unit: t(size.unit === "MB" ? "unit.mb" : "unit.gb"),
  });
}

/**
 * Returns a part of a whole, from 0 to 1, as a whole number of percent. It
 * rounds down, so work that is not done never reads as 100. A value outside
 * the range counts as the nearest end, and a value that is not a number as 0.
 */
export function wholePercent(fraction: number): number {
  if (!(fraction > 0)) {
    return 0;
  }
  // The small sum keeps 0.29 from counting as 28: as a float it is 28.999….
  return Math.min(100, Math.floor(fraction * 100 + 1e-9));
}

/** Formats a part of a whole, from 0 to 1, as a whole percentage, rounded down: "42%". */
export function formatPercent(fraction: number): string {
  return percentFormat.format(wholePercent(fraction) / 100);
}

const longDate = new Intl.DateTimeFormat("en", {
  day: "numeric",
  month: "long",
  year: "numeric",
});

/**
 * Formats a date in full: "December 18, 2026". It returns null for a date
 * that is not valid, so the caller shows no date and never a wrong one.
 */
export function formatDate(date: Date): string | null {
  return Number.isNaN(date.getTime()) ? null : longDate.format(date);
}
