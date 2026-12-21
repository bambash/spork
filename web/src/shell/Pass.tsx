import { Children, isValidElement, type ReactNode } from "react";

import { useT } from "../strings";
import { PilotLight } from "../ui/PilotLight";
import styles from "./Pass.module.css";

/** Props of the pass. */
export interface PassProps {
  /** One Ticket (compact) for each loaded model. None shows the empty state. */
  readonly children?: ReactNode;
  /** True while a loaded model generates tokens. It lights the pilot light. */
  readonly generating?: boolean;
  /** The machine readings, after the tickets and before the pilot light. */
  readonly machine?: ReactNode;
}

/**
 * The pass (docs/brand.md 3.3): the strip at the top of the window that shows
 * what is being served, on every page. Tickets hang on it. With nothing
 * loaded it says so.
 *
 * It is a named group inside the banner, not a landmark of its own. Home has
 * a section with the same name, and two landmarks must not share one.
 */
export function Pass({ children, generating = false, machine }: PassProps) {
  const t = useT();
  const tickets = Children.toArray(children);
  return (
    <div role="group" className={styles.pass} aria-label={t("pass.label")}>
      {tickets.length > 0 ? (
        <>
          <p className={styles.label} aria-hidden="true">
            {t("pass.label")}
          </p>
          {/* The role keeps the list a list where the style sheet removes
              the bullets: one browser else drops it for a screen reader. */}
          <ul role="list" className={styles.tickets}>
            {tickets.map((ticket, index) => (
              // The ticket's own key: when a model unloads, the tickets
              // after it stay the same elements and do not arrive again.
              <li key={isValidElement(ticket) ? ticket.key : index} className={styles.slot}>
                {ticket}
              </li>
            ))}
          </ul>
        </>
      ) : (
        <p className={styles.empty}>{t("pass.empty")}</p>
      )}
      {machine}
      <PilotLight active={generating} className={styles.pilot} />
    </div>
  );
}
