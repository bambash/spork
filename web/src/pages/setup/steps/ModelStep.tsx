import { useLocation } from "wouter";

import type { Engine, HubDownload } from "../../../api/types.gen";
import { useT } from "../../../strings";
import { Button } from "../../../ui/Button";
import { Disclosure } from "../../../ui/Disclosure";
import { formatAmount, sizeText } from "../../../ui/format";
import { Notice } from "../../../ui/Notice";
import { Spinner } from "../../../ui/Spinner";
import { CATALOG_FEATURE, catalogRequest, sourceText, useCatalog, variantTitle } from "../../discover/catalogData";
import {
  DOWNLOADS_FEATURE,
  type DownloadAction,
  actionKey,
  actionsOf,
  nameOf,
  progressText,
  speedText,
  timeLeftText,
  useAddDownload,
  useDownloadAction,
  useHubDownloads,
} from "../../discover/downloadData";
import { isNotAvailable } from "../../serve/fleet";
import { messageOf } from "../../serve/Serve";
import { catalogPicks, jobOf, measuredSpeed, pickView, type CatalogPick } from "../setupData";
import styles from "../Setup.module.css";

/**
 * The model step: the first catalog pick that fits the models disk, with one
 * download button. The pick shows facts only, the size, the free space and the
 * measured speed. No fit label is given before a download. When no pick is
 * there, the step sends the person to Discover.
 */
export function ModelStep({
  engines,
  freeBytes,
  features,
}: {
  readonly engines: readonly Engine[];
  readonly freeBytes: number | null;
  readonly features: readonly string[];
}) {
  const t = useT();
  const [, navigate] = useLocation();
  const catalogOn = features.includes(CATALOG_FEATURE);
  const downloadsOn = features.includes(DOWNLOADS_FEATURE);
  const catalog = useCatalog(catalogOn);
  const list = useHubDownloads(downloadsOn);
  const add = useAddDownload();
  const action = useDownloadAction();
  const toDiscover = (
    <Button variant="primary" onClick={() => navigate("/discover")}>
      {t("setup.model.openDiscover")}
    </Button>
  );

  if (!catalogOn || (catalog.isError && isNotAvailable(catalog.error))) {
    return (
      <>
        <p className={styles.quiet}>{t("setup.model.none")}</p>
        <div className={styles.actions}>{toDiscover}</div>
      </>
    );
  }
  if (catalog.isPending) {
    return (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("setup.model.reading")}
      </p>
    );
  }
  if (catalog.isError) {
    return (
      <Notice
        kind="failure"
        live
        title={t("catalog.error")}
        actions={
          <Button size="small" onClick={() => void catalog.refetch()}>
            {t("action.tryAgain")}
          </Button>
        }
      >
        {messageOf(t, catalog.error)}
      </Notice>
    );
  }

  const picks = catalogPicks(catalog.data, engines, freeBytes);
  const view = pickView(picks);
  if (view.primary === null) {
    return (
      <>
        <p className={styles.quiet}>{t(picks.length === 0 ? "setup.model.none" : "setup.model.noRoom")}</p>
        <div className={styles.actions}>{toDiscover}</div>
      </>
    );
  }

  const pick = view.primary;
  const request = catalogRequest(pick.download);
  const job = jobOf(list.data, request);
  const size = sizeText(t, pick.download.size_bytes) ?? t("reading.none");
  const free = freeBytes === null ? null : sizeText(t, freeBytes);
  const speed = measuredSpeed(pick.variant);
  const title = `${pick.family.name} ${variantTitle(t, pick.variant)}`;

  return (
    <>
      <p className={styles.text}>{title}</p>
      <p className={styles.quiet}>
        {free === null ? t("setup.model.size", { size }) : t("setup.model.sizeFree", { size, free })}
      </p>
      {speed === null ? null : (
        <p className={styles.quiet}>
          {t("setup.model.measured", {
            device: speed.device,
            tokens: formatAmount(speed.tokens),
            source: sourceText(t, speed.source),
          })}
        </p>
      )}

      {job === null ? (
        <>
          {downloadsOn ? null : <p className={styles.quiet}>{t("setup.model.noDownloads")}</p>}
          <div className={styles.actions}>
            <Button
              variant="primary"
              disabled={!downloadsOn}
              busy={add.isPending}
              onClick={() => add.mutate(request)}
            >
              {t("setup.model.download", { model: title, size })}
            </Button>
          </div>
          {add.isError ? (
            <Notice kind="failure" live title={t("downloads.addFailed")}>
              {messageOf(t, add.error)}
            </Notice>
          ) : null}
        </>
      ) : (
        <DownloadJob
          name={nameOf(t, job)}
          job={job}
          onAction={(id, act) => action.mutate({ id, action: act })}
          busy={action.isPending}
        />
      )}

      {view.others.length === 0 ? null : (
        <Disclosure label={t("setup.model.other", { count: formatAmount(view.others.length) })}>
          <OtherPicks picks={view.others} enabled={downloadsOn} onDownload={(p: CatalogPick) => add.mutate(catalogRequest(p.download))} />
        </Disclosure>
      )}
    </>
  );
}

/** A download of the pick: its progress, its speed and time left, and its actions. */
function DownloadJob({
  name,
  job,
  onAction,
  busy,
}: {
  readonly name: string;
  readonly job: HubDownload;
  readonly onAction: (id: string, action: DownloadAction) => void;
  readonly busy: boolean;
}) {
  const t = useT();
  const failed = job.state === "failed";
  const details = [progressText(t, job), speedText(t, job), timeLeftText(t, job)].filter((text) => text !== "");
  return (
    <>
      {failed ? (
        <Notice kind="failure" live title={t("setup.model.failed")}>
          {name}
        </Notice>
      ) : (
        <p className={styles.quiet}>
          {t("setup.model.line", { name, details: details.join(" ") })}
        </p>
      )}
      {failed ? null : <p className={styles.quiet}>{t("setup.model.running")}</p>}
      <div className={styles.actions}>
        {actionsOf(job.state).map((act) => (
          <Button
            key={act}
            size="small"
            variant={act === "cancel" ? "quiet" : "plain"}
            busy={busy}
            onClick={() => onAction(job.id, act)}
          >
            {t(actionKey(act))}
          </Button>
        ))}
      </div>
    </>
  );
}

/** The other picks, each with its size and its download button. A pick that does not fit is off. */
function OtherPicks({
  picks,
  enabled,
  onDownload,
}: {
  readonly picks: readonly CatalogPick[];
  readonly enabled: boolean;
  readonly onDownload: (pick: CatalogPick) => void;
}) {
  const t = useT();
  return (
    <ul className={styles.picks}>
      {picks.map((pick) => {
        const size = sizeText(t, pick.download.size_bytes) ?? t("reading.none");
        return (
          <li key={pick.variant.id} className={styles.pick}>
            <span>{`${pick.family.name} ${variantTitle(t, pick.variant)}`}</span>
            <span className={styles.quiet}>{size}</span>
            <Button size="small" disabled={!enabled || !pick.fits} onClick={() => onDownload(pick)}>
              {t("setup.model.download", { model: `${pick.family.name} ${variantTitle(t, pick.variant)}`, size })}
            </Button>
          </li>
        );
      })}
    </ul>
  );
}
