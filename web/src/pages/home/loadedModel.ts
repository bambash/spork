// The rules of the loaded-model card on Home: which instance it shows, the
// version of its engine, and how long ago it was loaded. Pure functions,
// except the hook that renews the time each minute.

import { useEffect, useState } from "react";

import type { Engine, Instance } from "../../api/types.gen";
import type { Translate } from "../../strings";
import { usePageVisible } from "../../vitals/vitalsData";
import { currentInstance, readyInstance } from "../serve/fleet";

/** The instance that Home shows: the ready one, else the one that Serve shows. */
export function shownInstance(instances: readonly Instance[]): Instance | null {
  return readyInstance(instances) ?? currentInstance(instances);
}

/**
 * The version of the engine copy whose program the command line starts with,
 * or "" when no copy matches. A copy matches when its program is the whole
 * command line, or starts it, followed by a space or a quote. A longer path
 * with the same start does not match, and no copy is guessed.
 */
export function engineVersionOf(instance: Instance, engines: readonly Engine[]): string {
  const copies = engines.find((engine) => engine.id === instance.engine)?.installations ?? [];
  const line = instance.command_line;
  const match = copies.find((copy) => {
    const program = copy.program;
    if (program === "" || line === "") {
      return false;
    }
    return line === program || line.startsWith(`${program} `) || line.startsWith(`"${program}"`);
  });
  return match?.version ?? "";
}

const MINUTE_MS = 60_000;
const HOUR_MIN = 60;
const DAY_H = 24;

/**
 * The time since the load in words, or null without a time that can be read.
 * A time after now, from two clocks that differ, counts as just now.
 */
export function sinceLoadText(t: Translate, readyAt: string | null, now: number): string | null {
  if (readyAt === null) {
    return null;
  }
  const at = Date.parse(readyAt);
  if (!Number.isFinite(at)) {
    return null;
  }
  const minutes = Math.floor(Math.max(0, now - at) / MINUTE_MS);
  if (now - at < MINUTE_MS) {
    return t("home.card.sinceNow");
  }
  if (minutes < HOUR_MIN) {
    return t("home.card.sinceMinutes", { minutes });
  }
  const hours = Math.floor(minutes / HOUR_MIN);
  if (hours < DAY_H) {
    return t("home.card.sinceHours", { hours, minutes: minutes % HOUR_MIN });
  }
  const days = Math.floor(hours / DAY_H);
  return t("home.card.sinceDays", { days, hours: hours % DAY_H });
}

/** The current time, renewed each minute while the page is shown. */
export function useMinute(): number {
  const visible = usePageVisible();
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!visible) {
      return;
    }
    const timer = setInterval(() => setNow(Date.now()), MINUTE_MS);
    return () => clearInterval(timer);
  }, [visible]);
  return now;
}
