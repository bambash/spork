// The pages for the states without a session. Each one says what happened,
// then names the one command that fixes it. The instructions are literal;
// the strapline may carry the one flavoured line of the page.

import type { SignedOutReason } from "../../api/session";
import { useT, type StringKey } from "../../strings";
import { Status } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Command } from "../../ui/Command";
import { SessionFrame } from "./SessionFrame";
import { SignInForm } from "./SignInForm";
import styles from "./SessionPages.module.css";

const signedOutText: Readonly<Record<Exclude<SignedOutReason, "codeRefused">, { title: StringKey; lead: StringKey }>> = {
  none: { title: "gate.signedOut.title", lead: "gate.signedOut.lead" },
  byUser: { title: "gate.signedOut.byUser.title", lead: "gate.signedOut.byUser.lead" },
  ended: { title: "gate.signedOut.ended.title", lead: "gate.signedOut.ended.lead" },
};

/** The browser holds no session: it never had one, the user signed out, or the daemon ended it. When the daemon takes a password, the page offers it. */
export function SignedOutPage({
  reason,
  host = window.location.host,
}: {
  readonly reason: Exclude<SignedOutReason, "codeRefused">;
  /** The address of the page. */
  readonly host?: string;
}) {
  const t = useT();
  const text = signedOutText[reason];
  return (
    <SessionFrame title={t(text.title)} strapline={t("gate.signedOut.strapline")} lead={t(text.lead)}>
      <SignInForm host={host} />
      <Command command={t("command.open")} label={t("gate.signedOut.step")} />
    </SessionFrame>
  );
}

/** The login code of the address was used already, or it is older than 60 seconds. */
export function CodeRefusedPage() {
  const t = useT();
  return (
    <SessionFrame title={t("gate.code.title")} strapline={t("gate.code.strapline")} lead={t("gate.code.lead")}>
      <Command command={t("command.open")} label={t("gate.code.step")} />
    </SessionFrame>
  );
}

/** Props of the pages that offer to ask again. */
export interface RetryProps {
  /** The address of the page, which is the address of the daemon: "127.0.0.1:8765". */
  readonly host: string;
  readonly onRetry: () => void;
}

/** Nothing answers at the address. The session waits, and the page asks again by itself. */
export function UnreachablePage({ host, onRetry }: RetryProps) {
  const t = useT();
  return (
    <SessionFrame
      title={t("gate.unreachable.title")}
      strapline={t("gate.unreachable.strapline")}
      lead={t("gate.unreachable.lead", { host })}
    >
      <Command command={t("command.start")} label={t("gate.unreachable.step")} />
      <div className={styles.retry}>
        <Status tone="waiting">{t("gate.unreachable.retrying")}</Status>
        <Button size="small" onClick={onRetry}>
          {t("action.tryAgain")}
        </Button>
      </div>
    </SessionFrame>
  );
}

/** A program answers at the address, but it failed the proof. Nothing was sent to it. */
export function NotSporkPage({ host, onRetry }: RetryProps) {
  const t = useT();
  return (
    <SessionFrame
      title={t("gate.notSpork.title")}
      strapline={t("gate.notSpork.strapline")}
      lead={t("gate.notSpork.lead", { host })}
    >
      <Command command={t("command.open")} label={t("gate.notSpork.step")} />
      <div className={styles.retry}>
        <p className={styles.note}>{t("gate.notSpork.retry")}</p>
        <Button size="small" onClick={onRetry}>
          {t("action.tryAgain")}
        </Button>
      </div>
    </SessionFrame>
  );
}

/** The browser gives this page no random numbers, so it cannot make a challenge for the proof. */
export function UnsupportedPage() {
  const t = useT();
  return (
    <SessionFrame
      title={t("gate.unsupported.title")}
      strapline={t("gate.unsupported.strapline")}
      lead={t("gate.unsupported.lead")}
    >
      <Command command={t("command.open")} label={t("gate.unsupported.step")} />
      <p className={styles.note}>{t("gate.unsupported.detail")}</p>
    </SessionFrame>
  );
}

/**
 * The address of the page with the scheme https. The host, the port, the
 * path, the query and the fragment stay. The address comes from the browser
 * location, never from an answer of the daemon.
 */
export function httpsAddressOf(href: string): string {
  const url = new URL(href);
  url.protocol = "https:";
  return url.toString();
}

/** Props of the page that asks for the https address. */
export interface HTTPSRequiredPageProps {
  /** The address of the page. The browser location by default. */
  readonly href?: string;
  /** Opens an address. The browser goes there by default. */
  readonly open?: (address: string) => void;
}

/** This page is plain HTTP from another machine. The daemon answers over HTTPS only. */
export function HTTPSRequiredPage({
  href = window.location.href,
  open = (address) => window.location.assign(address),
}: HTTPSRequiredPageProps) {
  const t = useT();
  return (
    <SessionFrame title={t("gate.https.title")} strapline={t("gate.https.strapline")} lead={t("gate.https.lead")}>
      <div>
        <Button variant="primary" onClick={() => open(httpsAddressOf(href))}>
          {t("gate.https.button")}
        </Button>
      </div>
    </SessionFrame>
  );
}
