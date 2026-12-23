import { useEffect, useId, useRef, useState, type ReactNode } from "react";

import { useT } from "../strings";
import { formatAmount } from "./format";
import { IconChevronRight, IconFailure } from "./icons";
import styles from "./Disclosure.module.css";

/** Props of the disclosure. */
export interface DisclosureProps {
  /** The name of the section, on its button. */
  readonly label: string;
  /** One line under the button. It shows while the disclosure is closed. */
  readonly description?: string | undefined;
  /** The number of problems inside. It shows on the button as "{count} to fix". A count from zero to more opens the disclosure once. */
  readonly problems?: number | undefined;
  /** Starts open. Default: false. */
  readonly defaultOpen?: boolean | undefined;
  /** Makes the disclosure controlled: the caller holds whether it is open. */
  readonly open?: boolean | undefined;
  /** Tells the caller that the user opened or closed it. Used with open. */
  readonly onOpenChange?: ((open: boolean) => void) | undefined;
  /** Mounts the content at the first open, then keeps it. Default: false. */
  readonly lazy?: boolean | undefined;
  /** inline: a button in place. section: the button is a heading of the given level. Default: inline. */
  readonly variant?: "inline" | "section" | undefined;
  /** The heading level of the section variant. Default: 2. */
  readonly headingLevel?: 2 | 3 | 4 | undefined;
  readonly id?: string | undefined;
  /** Shown inside the button, after the name, so it is part of the accessible name: for example, a status word. */
  readonly status?: ReactNode;
  /** Ends the accessible name of the button, for a screen reader only: for example, the model of a card. The visible words come first. */
  readonly nameSuffix?: string | undefined;
  /** Shown beside the button, outside its name: for example, how many values changed. */
  readonly aside?: ReactNode;
  readonly children?: ReactNode;
}

/**
 * A section that a person opens and closes. The button names the section,
 * and the content hides while it is closed. The content stays mounted, so
 * typed values survive a close. A problem inside opens the section and
 * counts on the button.
 */
export function Disclosure({
  label,
  description,
  problems = 0,
  defaultOpen = false,
  open: controlled,
  onOpenChange,
  lazy = false,
  variant = "inline",
  headingLevel = 2,
  id,
  status,
  nameSuffix,
  aside,
  children,
}: DisclosureProps) {
  const t = useT();
  const ownId = useId();
  const buttonId = `${id ?? ownId}-button`;
  const regionId = `${id ?? ownId}-region`;
  const descriptionId = `${id ?? ownId}-description`;
  const [ownOpen, setOwnOpen] = useState(defaultOpen || problems > 0);
  const [everOpen, setEverOpen] = useState(defaultOpen || problems > 0);
  const isControlled = controlled !== undefined;
  const isOpen = isControlled ? controlled : ownOpen;
  // Open by any means, the section has been open: its content stays mounted after a close.
  if (isOpen && !everOpen) {
    setEverOpen(true);
  }

  // A count that goes from zero to more opens the section, once, in the same commit as the problem.
  // The change is seen during the render: an effect would open it one commit later, and a hidden field takes no focus.
  const [counted, setCounted] = useState(problems);
  if (counted !== problems) {
    setCounted(problems);
    if (problems > 0 && counted === 0) {
      setOwnOpen(true);
    }
  }
  // Running again with the same count does nothing, so the callback may change.
  const previous = useRef(problems);
  useEffect(() => {
    const before = previous.current;
    previous.current = problems;
    if (problems > 0 && before === 0) {
      onOpenChange?.(true);
    }
  }, [problems, onOpenChange]);

  const setOpen = (next: boolean): void => {
    if (!isControlled) {
      setOwnOpen(next);
    }
    onOpenChange?.(next);
  };

  const button = (
    <button
      id={buttonId}
      type="button"
      className={styles.trigger}
      aria-expanded={isOpen}
      aria-controls={regionId}
      aria-describedby={description !== undefined && !isOpen ? descriptionId : undefined}
      onClick={() => setOpen(!isOpen)}
    >
      <IconChevronRight size={16} className={styles.chevron} />
      <span className={styles.name}>{label}</span>
      {status !== undefined ? <span className={styles.status}>{status}</span> : null}
      {problems > 0 ? (
        <span className={styles.problems}>
          <IconFailure size={16} label={t("field.error")} />
          <span>{t("disclosure.problems", { count: formatAmount(problems) })}</span>
        </span>
      ) : null}
      {nameSuffix === undefined ? null : <span className="visually-hidden">{` ${nameSuffix}`}</span>}
    </button>
  );

  const Heading = headingLevel === 2 ? "h2" : headingLevel === 3 ? "h3" : "h4";
  const row = (
    <div className={styles.row}>
      {button}
      {aside ? <span className={styles.aside}>{aside}</span> : null}
    </div>
  );
  const heading = variant === "section" ? <Heading className={styles.heading}>{row}</Heading> : row;

  return (
    <div className={variant === "section" ? styles.section : styles.inline}>
      {heading}
      {description !== undefined && !isOpen ? (
        <p id={descriptionId} className={styles.description}>
          {description}
        </p>
      ) : null}
      <div id={regionId} role="group" aria-labelledby={buttonId} className={styles.body} hidden={!isOpen}>
        {lazy && !everOpen ? null : children}
      </div>
    </div>
  );
}
