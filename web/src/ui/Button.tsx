import type { ButtonHTMLAttributes, MouseEvent, ReactNode, Ref } from "react";

import { useT } from "../strings";
import styles from "./Button.module.css";
import { cx } from "./cx";
import { Spinner } from "./Spinner";
import { Tooltip } from "./Tooltip";

/** The look of a button. One view has at most one primary button. */
export type ButtonVariant = "primary" | "plain" | "quiet" | "destructive";

/** Props of the button. */
export interface ButtonProps extends Omit<ButtonHTMLAttributes<HTMLButtonElement>, "type"> {
  readonly variant?: ButtonVariant;
  readonly size?: "medium" | "small";
  /** Shows a spinner and ignores clicks. The button keeps the focus. */
  readonly busy?: boolean;
  /** An icon before the label. */
  readonly icon?: ReactNode;
  readonly type?: "button" | "submit" | "reset";
  /** Gives the caller the button element, to move the focus to it. */
  readonly ref?: Ref<HTMLButtonElement> | undefined;
}

/**
 * A button. The label is a literal verb (docs/brand.md section 2): Load,
 * Unload, Download, Install, Undo.
 */
export function Button({
  variant = "plain",
  size = "medium",
  busy = false,
  icon,
  type = "button",
  className,
  children,
  onClick,
  ...rest
}: ButtonProps) {
  const t = useT();
  const handleClick = (event: MouseEvent<HTMLButtonElement>): void => {
    if (busy) {
      event.preventDefault();
      return;
    }
    onClick?.(event);
  };
  return (
    <button
      type={type}
      data-variant={variant}
      className={cx(styles.button, styles[variant], size === "small" && styles.small, className)}
      aria-busy={busy || undefined}
      aria-disabled={busy || undefined}
      onClick={handleClick}
      {...rest}
    >
      <span className={styles.content}>
        {busy ? <Spinner size={size === "small" ? 14 : 16} /> : icon}
        {children}
      </span>
      {busy ? <span className="visually-hidden">{t("button.busy")}</span> : null}
    </button>
  );
}

/** Props of the icon button. */
export interface IconButtonProps extends Omit<ButtonProps, "children" | "icon" | "aria-label"> {
  /** The name of the action. It is the accessible name and the tooltip. */
  readonly label: string;
  readonly children: ReactNode;
  /** Turns the tooltip off. An open tooltip takes the Escape key, so a control that shares Escape with an action needs this. */
  readonly hideTooltip?: boolean;
}

/** A square button that shows only an icon. The label names it. */
export function IconButton({ label, className, children, hideTooltip = false, ...rest }: IconButtonProps) {
  return (
    <Tooltip text={label} role="label" disabled={hideTooltip}>
      <Button {...rest} className={cx(styles.iconOnly, className)} aria-label={label}>
        {children}
      </Button>
    </Tooltip>
  );
}
