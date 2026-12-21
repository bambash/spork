import { useRef } from "react";

import { type EngineInstallFacts, type EngineRelease } from "../../api/types.gen";
import { useT, type StringKey } from "../../strings";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { sizeText } from "../../ui/format";
import styles from "./Engines.module.css";

/** Props of the confirmation of an install that needs one. */
export interface InstallConfirmProps {
  readonly engineName: string;
  readonly release: EngineRelease;
  /** The facts of the engine, which hold for every release. */
  readonly facts: EngineInstallFacts;
  /** The repository that the dialog showed when it opened. */
  readonly repository: string;
  /** The key of the checksum sentence, when the release has one. */
  readonly checksum: StringKey | undefined;
  readonly onCancel: () => void;
  readonly onInstall: () => void;
}

/**
 * The question before an install of an engine whose facts say it needs a
 * confirmation. It states the download, the disk space, the time, the hosts
 * and what the install runs. Install sends the confirmation; Cancel sends
 * nothing. Focus stays with the dialog, and it goes back to the row on close.
 */
export function InstallConfirm({
  engineName,
  release,
  facts,
  repository,
  checksum,
  onCancel,
  onInstall,
}: InstallConfirmProps) {
  const t = useT();
  // Focus goes to Cancel on open, as it does in the dialog of a release that Spork cannot verify.
  const cancel = useRef<HTMLButtonElement>(null);
  const vars = { engine: engineName, version: release.version, repo: repository };
  const download = sizeText(t, facts.download_bytes);
  const disk = sizeText(t, facts.disk_bytes);
  // A release that Spork cannot verify says so first. The checksum sentence says where its checksum comes from.
  let origin: StringKey;
  if (release.verified) {
    origin = "engines.install.confirm.from";
  } else {
    origin = checksum === undefined ? "engines.release.confirm.body" : "engines.release.confirm.bodyChecksum";
  }

  return (
    <Dialog
      open
      onClose={onCancel}
      kind="confirm"
      title={t("engines.install.confirm.title", { engine: engineName, version: release.version })}
      initialFocus={cancel}
      actions={
        <>
          <Button ref={cancel} onClick={onCancel}>
            {t("engines.install.confirm.cancel")}
          </Button>
          <Button variant="primary" onClick={onInstall}>
            {t("engines.install.confirm.install")}
          </Button>
        </>
      }
    >
      <p className={styles.text}>{t(origin, vars)}</p>
      {checksum === undefined ? null : <p className={styles.text}>{t(checksum)}</p>}
      <ul className={styles.facts}>
        {download === null ? null : <li>{t("engines.install.confirm.download", { size: download })}</li>}
        {disk === null ? null : <li>{t("engines.install.confirm.disk", { size: disk })}</li>}
        {facts.minutes > 0 ? <li>{t("engines.install.confirm.time", { minutes: facts.minutes })}</li> : null}
      </ul>
      {facts.hosts.length === 0 ? null : (
        <>
          <p className={styles.text}>{t("engines.install.confirm.hosts")}</p>
          <ul className={styles.hosts}>
            {facts.hosts.map((host) => (
              <li key={host}>{host}</li>
            ))}
          </ul>
        </>
      )}
      <p className={styles.text}>{t("engines.install.confirm.thirdParty")}</p>
      {facts.unpinned_packages ? <p className={styles.text}>{t("engines.install.confirm.pinned")}</p> : null}
      <p className={styles.text}>{t("engines.install.confirm.check")}</p>
    </Dialog>
  );
}
