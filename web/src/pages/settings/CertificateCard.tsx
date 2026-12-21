import { useEffect, useRef, useState, type ReactNode } from "react";

import { useMeta } from "../../api/provider";
import { LANFallbackCertificate, type WorkbenchCertificate } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { Command } from "../../ui/Command";
import { formatDate } from "../../ui/format";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { messageOf } from "../serve/Serve";
import styles from "./Settings.module.css";
import { certificateFileText, downloadAuthority } from "./certificate";
import { useControlSettings } from "./workbench";

/** How long the copy result stays in the status line, in milliseconds. */
const COPY_NOTE_MS = 2000;

/** What the copy button last did. */
type CopyNote = "idle" | "copied" | "byHand";

/** One fingerprint as the API gives it, with a button that copies it. */
function Fingerprint({ value, copyLabel }: { readonly value: string; readonly copyLabel: string }) {
  const t = useT();
  const textRef = useRef<HTMLElement>(null);
  const [note, setNote] = useState<CopyNote>("idle");

  // The result leaves the status line after a while, as the copy button of a command does.
  useEffect(() => {
    if (note !== "copied") {
      return;
    }
    const timer = setTimeout(() => setNote("idle"), COPY_NOTE_MS);
    return () => clearTimeout(timer);
  }, [note]);

  const selectByHand = (): void => {
    const node = textRef.current;
    const selection = window.getSelection();
    if (node && selection) {
      const range = document.createRange();
      range.selectNodeContents(node);
      selection.removeAllRanges();
      selection.addRange(range);
    }
    setNote("byHand");
  };

  const copy = (): void => {
    const clipboard = navigator.clipboard as Clipboard | undefined;
    if (!clipboard) {
      selectByHand();
      return;
    }
    clipboard.writeText(value).then(
      () => setNote("copied"),
      () => selectByHand(),
    );
  };

  return (
    <div className={styles.listening}>
      <code ref={textRef} className={styles.fingerprint}>
        {value}
      </code>
      <div className={styles.actions}>
        <Button size="small" aria-label={copyLabel} onClick={copy}>
          {t("action.copy")}
        </Button>
      </div>
      {/* Read out after a click, so the user hears what happened. */}
      <p className={styles.quiet} role="status">
        {note === "copied" ? t("settings.certificate.copied") : note === "byHand" ? t("settings.certificate.copyByHand") : null}
      </p>
    </div>
  );
}

/** The facts of the certificate, the addresses to open, the download and the steps. */
function Details({ certificate }: { readonly certificate: WorkbenchCertificate }) {
  const t = useT();
  const meta = useMeta();
  const until = formatDate(new Date(certificate.not_after));
  const file = certificateFileText(certificate.authority_pem);
  const urls = meta.data?.network_urls ?? [];
  return (
    <div className={styles.form}>
      <dl className={styles.listening}>
        <dt>{t("settings.certificate.authority")}</dt>
        <dd>
          <Fingerprint
            value={certificate.authority_fingerprint}
            copyLabel={t("settings.certificate.copyAuthority")}
          />
        </dd>
        <dt>{t("settings.certificate.leaf")}</dt>
        <dd>
          <Fingerprint value={certificate.fingerprint} copyLabel={t("settings.certificate.copyLeaf")} />
        </dd>
      </dl>
      {until !== null ? <p className={styles.quiet}>{t("settings.certificate.validUntil", { date: until })}</p> : null}
      <p className={styles.quiet}>
        {t("settings.certificate.addresses", { addresses: certificate.addresses.join(", ") })}
      </p>
      {urls.map((url) => (
        <Command key={url} command={url} label={t("settings.certificate.openAt", { address: url })} />
      ))}
      {file !== null ? (
        <div className={styles.listening}>
          <div className={styles.actions}>
            <Button onClick={() => downloadAuthority(file)}>{t("settings.certificate.download")}</Button>
          </div>
          <p className={styles.quiet}>{t("settings.certificate.downloadHint")}</p>
        </div>
      ) : (
        <p className={styles.quiet}>{t("settings.certificate.notAvailable")}</p>
      )}
      <div className={styles.listening}>
        <p className={styles.quiet}>{t("settings.certificate.steps.title")}</p>
        <ol>
          <li>{t("settings.certificate.step.install")}</li>
          <li>{t("settings.certificate.step.compare")}</li>
          <li>{t("settings.certificate.step.open")}</li>
        </ol>
      </div>
    </div>
  );
}

/**
 * The Certificate card of the Settings page. It shows the fingerprints of the
 * certificate of the workbench and of its authority, and the file of the
 * authority to install on another device.
 */
export function CertificateCard() {
  const t = useT();
  const settings = useControlSettings();
  let body: ReactNode;
  if (settings.isError) {
    body = (
      <Notice kind="failure" live title={t("settings.certificate.readFailed")}>
        {messageOf(t, settings.error)}
      </Notice>
    );
  } else if (settings.data === undefined) {
    body = (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("settings.certificate.reading")}
      </p>
    );
  } else if (settings.data.certificate !== null) {
    body = <Details certificate={settings.data.certificate} />;
  } else if (settings.data.lan_fallback_reason === LANFallbackCertificate) {
    body = <p className={styles.quiet}>{t("settings.certificate.failed")}</p>;
  } else {
    body = <p className={styles.quiet}>{t("settings.certificate.none")}</p>;
  }
  return <Card title={t("settings.certificate.title")}>{body}</Card>;
}
