import { useEffect, useRef, useState } from "react";

import type { ChatPromptProgress } from "../../api/types.gen";
import { useT, type Translate } from "../../strings";
import { formatPercent } from "../../ui/format";

/** How often a screen reader hears the percentage while the engine reads the prompt. */
export const SAY_EVERY_MS = 5_000;

/** The part of the prompt that the engine has read, rounded down: "42%". */
export function percentOf(reading: ChatPromptProgress): string {
  return formatPercent(reading.processed / reading.total);
}

/**
 * A hidden status line that speaks the percentage of the prompt every
 * SAY_EVERY_MS, while the engine reads it. It stands beside the log, not in
 * it, because the log is busy during a reply. The visible line of the reply
 * is silent.
 */
export function ReadingStatus({ reading }: { readonly reading: ChatPromptProgress | null }) {
  const t = useT();
  const [said, setSaid] = useState("");
  // The timer reads the newest report from here, so a new report does not restart it.
  const latest = useRef<{ reading: ChatPromptProgress | null; t: Translate }>({ reading, t });
  useEffect(() => {
    latest.current = { reading, t };
  });
  const active = reading !== null;
  useEffect(() => {
    if (!active) {
      return;
    }
    const timer = window.setInterval(() => {
      const now = latest.current;
      if (now.reading !== null) {
        setSaid(now.t("chat.reading.said", { percent: percentOf(now.reading) }));
      }
    }, SAY_EVERY_MS);
    return () => {
      window.clearInterval(timer);
      setSaid("");
    };
  }, [active]);
  return (
    <p className="visually-hidden" role="status">
      {said}
    </p>
  );
}
