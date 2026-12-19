import type { AnchorHTMLAttributes, ReactNode } from "react";
import { Link as RouterLink } from "wouter";

import { useT } from "../strings";
import { cx } from "./cx";
import { IconExternal } from "./icons";
import styles from "./Link.module.css";

/** Props of the link. */
export interface LinkProps extends Omit<AnchorHTMLAttributes<HTMLAnchorElement>, "href"> {
  /** A path inside the workbench, or a full address with `external`. */
  readonly href: string;
  /** Marks a link that leaves the workbench. It opens in a new window. */
  readonly external?: boolean;
  readonly children: ReactNode;
}

/**
 * A text link. A link is underlined, so it never depends on colour alone. A
 * path inside the workbench changes the page without a reload.
 */
export function Link({ href, external = false, className, children, ...rest }: LinkProps) {
  const t = useT();
  if (external) {
    return (
      <a
        {...rest}
        href={href}
        className={cx(styles.link, className)}
        target="_blank"
        rel="noreferrer noopener"
      >
        {children}
        <IconExternal size={14} className={styles.external} label={t("link.external")} />
      </a>
    );
  }
  return (
    <RouterLink {...rest} href={href} className={cx(styles.link, className)}>
      {children}
    </RouterLink>
  );
}
