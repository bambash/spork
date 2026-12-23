import { useState, type ReactNode } from "react";
import { useLocation } from "wouter";

import {
  EngineStateWorking,
  FitLabelTight,
  FitLabelWillNotFit,
  type Engine,
  type FitListEntry,
  type HubDownload,
  type HubDownloadRequest,
} from "../../../api/types.gen";
import { useMeta } from "../../../api/provider";
import { useT, type StringKey, type Translate } from "../../../strings";
import { Status } from "../../../ui/Badge";
import { Button } from "../../../ui/Button";
import { Disclosure } from "../../../ui/Disclosure";
import { formatAmount, sizeText } from "../../../ui/format";
import { Notice } from "../../../ui/Notice";
import { Spinner } from "../../../ui/Spinner";
import { CATALOG_FEATURE, catalogRequest, sourceName, sourceText, tokensText, useCatalog, variantTitle } from "../../discover/catalogData";
import {
  DOWNLOADS_FEATURE,
  actionKey,
  actionsOf,
  nameOf,
  progressText,
  speedText,
  timeLeftText,
  type DownloadAction,
  useAddDownload,
  useDownloadAction,
  useHubDownloads,
} from "../../discover/downloadData";
import { FitWord } from "../../discover/CardFit";
import { FIT_FEATURE, useCatalogFit } from "../../discover/catalogFit";
import { isNotAvailable } from "../../serve/fleet";
import { labelWords, labelsOf } from "../../serve/fit";
import { messageOf } from "../../serve/messages";
import {
  catalogPicks,
  isActiveJob,
  jobOf,
  keepOrder,
  largerThanGpu,
  markOf,
  measuredSpeed,
  orderPicks,
  pickView,
  soldGpuGb,
  soldGpuText,
  type CatalogPick,
  type MeasuredSpeed,
  type PickMark,
} from "../setupData";
import { MACHINE_FEATURE, useMachineProfile } from "../setupReads";
import styles from "../Setup.module.css";
import { PickFit } from "./PickFit";

/**
 * The model step: the first catalog pick that has disk room, with one
 * download button, and the other picks behind a closed disclosure. The pick
 * shows the size, the free space, the measured speed and the fit label of
 * the memory. A pick that will not fit never blocks its download. While one
 * pick downloads, no pick starts a second download from this page.
 */
export function ModelStep({
  engines,
  freeBytes,
  gpuBytes,
  features,
  loaded,
}: {
  readonly engines: readonly Engine[];
  readonly freeBytes: number | null;
  /** The GPU memory when the GPU has memory of its own, or null. */
  readonly gpuBytes: number | null;
  readonly features: readonly string[];
  /** The key of the instances that hold an engine. A change reads the labels again. */
  readonly loaded: string;
}) {
  const t = useT();
  const [, navigate] = useLocation();
  // The kind of memory of this machine picks the measured speed. The query is shared with the page.
  const meta = useMeta();
  const machineOn = meta.data?.features.includes(MACHINE_FEATURE) ?? false;
  const machine = useMachineProfile(machineOn);
  // The primary pick when the person last pressed Download. It stays primary, so a press never moves a row.
  const [held, setHeld] = useState<string | null>(null);
  // The order of the rows on a GPU with memory of its own, as they first showed. It stays for as long as the step is mounted (D1517-4).
  const [kept, setKept] = useState<readonly string[] | null>(null);
  const catalogOn = features.includes(CATALOG_FEATURE);
  const downloadsOn = features.includes(DOWNLOADS_FEATURE);
  const catalog = useCatalog(catalogOn);
  const list = useHubDownloads(downloadsOn);
  const add = useAddDownload();
  const action = useDownloadAction();
  const fit = useCatalogFit(
    catalogOn && features.includes(FIT_FEATURE) && engines.some((engine) => engine.state === EngineStateWorking),
    loaded,
  );
  const toDiscover = (
    <Button variant="primary" onClick={() => navigate("/models/discover")}>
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

  // The picks show when their order is settled: the machine read has answered or failed, or the daemon has no
  // machine route, and on a GPU with memory of its own the first fit answer is in or the read failed (D1517-4).
  // A disabled query never counts as pending: its fetch status is idle. Until then the step reads as it does while the catalog loads.
  const machineSettled = !machineOn || machine.isFetched || machine.fetchStatus === "idle";
  if (!machineSettled || (gpuBytes !== null && fit.isLoading)) {
    return (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("setup.model.reading")}
      </p>
    );
  }

  const picks = catalogPicks(catalog.data, engines, freeBytes);
  const jobs = new Map(picks.map((pick) => [pick.variant.id, jobOf(list.data, catalogRequest(pick.download))] as const));
  const started = new Set([...jobs].filter(([, job]) => job !== null).map(([id]) => id));
  const fitOf = (p: CatalogPick) => fit.data?.models.find((entry) => entry.model === p.variant.id);
  // On a GPU with memory of its own the picks run well first, and a mark says what runs slower or fails. See D1517-4.
  const dedicatedGpu = gpuBytes !== null;
  const markFor = (p: CatalogPick): PickMark | null => markOf(p, fitOf(p), dedicatedGpu);
  // The order is settled here, so the first order is kept for as long as the step is mounted.
  const firstOrder = orderPicks(picks, fitOf, dedicatedGpu).map((p) => p.variant.id);
  if (dedicatedGpu && kept === null) {
    setKept(firstOrder);
  }
  const ordered = dedicatedGpu ? keepOrder(picks, kept ?? firstOrder) : picks;
  const view = pickView(ordered, labelsOf(fit.data), started, held);
  // A press on any Download keeps the current primary pick in its place.
  const download = (request: HubDownloadRequest): void => {
    setHeld(view.primary?.variant.id ?? null);
    add.mutate(request);
  };
  const busy = [...jobs.values()].some((job) => job !== null && isActiveJob(job));
  const addError = add.isError ? (
    <Notice kind="failure" live title={t("downloads.addFailed")}>
      {messageOf(t, add.error)}
    </Notice>
  ) : null;
  const actionError = action.isError ? (
    <Notice kind="failure" live title={t("downloads.actionFailed")}>
      {messageOf(t, action.error)}
    </Notice>
  ) : null;
  const onAction = (id: string, act: DownloadAction): void => action.mutate({ id, action: act });

  const pick = view.primary;
  if (pick === null) {
    return (
      <>
        <p className={styles.quiet}>{t(picks.length === 0 ? "setup.model.none" : "setup.model.noRoom")}</p>
        <div className={styles.actions}>{toDiscover}</div>
      </>
    );
  }

  const primaryJob = jobs.get(pick.variant.id) ?? null;
  const free = freeBytes === null ? null : sizeText(t, freeBytes);
  // Until the machine read answers, the kind of its memory is not known, so no speed shows.
  // A daemon without the route, or a failed read, gets the first measurement.
  const speed = !machineOn || machine.isFetched ? measuredSpeed(pick.variant, machine.data?.memory_kind) : null;
  const title = pickTitle(t, pick);
  const size = sizeText(t, pick.download.size_bytes) ?? t("reading.none");
  const otherJobs = view.others.some((other) => jobs.get(other.variant.id) !== null);

  // A pick that will not fit keeps its download, and Open Discover comes first.
  const primaryMark = markFor(pick);
  const willNotFit = fitOf(pick)?.label === FitLabelWillNotFit;
  // A tight pick names the GPU memory as the card is sold, only when the pick is larger than that sold size.
  // A pick that reads the same as the card, such as 32.02 GB on a 32 GB card, or that lies between the reported
  // and the sold size, keeps the words of a tight pick: the sentence would read as a fault.
  // Shared or unknown memory keeps them too. See D1514.
  const gpuText = gpuBytes === null ? null : soldGpuText(t, gpuBytes);
  const soldBytes = gpuBytes === null ? 0 : soldGpuGb(gpuBytes) * 2 ** 30;
  const tightGpuText =
    fitOf(pick)?.label === FitLabelTight &&
    gpuBytes !== null &&
    largerThanGpu(pick, gpuBytes) &&
    pick.download.size_bytes > soldBytes &&
    size !== gpuText
      ? gpuText
      : null;

  return (
    <>
      <p className={styles.text}>{title}</p>
      <p className={styles.quiet}>
        {free === null ? t("setup.model.size", { size }) : t("setup.model.sizeFree", { size, free })}
      </p>
      <PickFit entry={fitOf(pick)} checking={fit.isLoading} largerThan={tightGpuText} />
      {primaryMark === null ? null : (
        <p className={styles.text}>
          <Mark mark={primaryMark} />
        </p>
      )}
      {speed === null ? null : <p className={styles.quiet}>{measuredText(t, speed)}</p>}

      {primaryJob === null ? (
        <>
          {downloadsOn ? null : <p className={styles.quiet}>{t("setup.model.noDownloads")}</p>}
          <div className={styles.actions}>
            {willNotFit ? toDiscover : null}
            <Button
              variant={willNotFit ? "plain" : "primary"}
              disabled={!downloadsOn || busy}
              busy={add.isPending}
              onClick={() => download(catalogRequest(pick.download))}
            >
              {t("setup.model.download", { model: title, size })}
            </Button>
          </div>
        </>
      ) : (
        <DownloadJob job={primaryJob} onAction={onAction} busy={action.isPending} />
      )}
      {addError}
      {actionError}

      {view.others.length === 0 ? null : (
        <Disclosure label={t("setup.model.other", { count: formatAmount(view.others.length) })} defaultOpen={otherJobs}>
          <OtherPicks
            picks={view.others}
            free={free}
            fitOf={fitOf}
            markFor={markFor}
            jobs={jobs}
            enabled={downloadsOn}
            busy={busy}
            pending={add.isPending}
            onDownload={(p) => download(catalogRequest(p.download))}
            onAction={onAction}
            actionBusy={action.isPending}
          />
        </Disclosure>
      )}
    </>
  );
}

/** The words of each mark. */
const markWords: Readonly<Record<PickMark, StringKey>> = {
  longPrompt: "setup.model.mark.longPrompt",
  readsDisk: "setup.model.mark.readsDisk",
};

/** The short mark of a pick that runs slower or fails on a GPU with memory of its own. */
function Mark({ mark }: { readonly mark: PickMark | null }) {
  const t = useT();
  return mark === null ? null : <Status tone="caution">{t(markWords[mark])}</Status>;
}

/** The name of a pick: its family, and its variant as the catalog titles it. */
function pickTitle(t: Translate, pick: CatalogPick): string {
  return [pick.family.name, variantTitle(t, pick.variant)].filter((part) => part !== "").join(" ");
}

/**
 * The measured speed of a pick, with the device and the source when the
 * catalog gives them. A device or a source that is empty is left out, so the
 * line never shows a label with no value.
 */
function measuredText(t: Translate, measured: MeasuredSpeed): string {
  const tokens = tokensText(t, measured.speed);
  const source = sourceName(measured.source);
  if (measured.device === "") {
    return t("setup.model.measuredBare", { tokens });
  }
  if (source === "") {
    return t("setup.model.measuredNoSource", { device: measured.device, tokens });
  }
  return t("setup.model.measured", { device: measured.device, tokens, source: sourceText(t, measured.source) });
}

/** The line of a running download: its name, then its details. A trailing period in the details is not doubled. */
function lineOf(t: Translate, name: string, details: readonly string[]): string {
  const text = details.join(" ").replace(/\.$/, "");
  return text === "" ? name : t("setup.model.line", { name, details: text });
}

/** A download of a pick: its progress, its speed and time left, its failure with the reason, and its actions. */
function DownloadJob({
  job,
  onAction,
  busy,
}: {
  readonly job: HubDownload;
  readonly onAction: (id: string, action: DownloadAction) => void;
  readonly busy: boolean;
}) {
  const t = useT();
  const failed = job.state === "failed";
  const details = [progressText(t, job), speedText(t, job), timeLeftText(t, job)].filter((text) => text !== "");
  const name = nameOf(t, job);
  return (
    <>
      {failed ? (
        <Notice kind="failure" live title={t("setup.model.failed")}>
          {job.failure?.message ?? name}
        </Notice>
      ) : (
        <>
          <p className={styles.quiet}>{lineOf(t, name, details)}</p>
          <p className={styles.quiet}>{t("setup.model.running")}</p>
        </>
      )}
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

/** The other picks: each with its size, and its job or its download button. A pick that does not fit is off. */
function OtherPicks({
  picks,
  free,
  fitOf,
  markFor,
  jobs,
  enabled,
  busy,
  pending,
  onDownload,
  onAction,
  actionBusy,
}: {
  readonly picks: readonly CatalogPick[];
  /** The free space of the disk as text, or null when it is not known. */
  readonly free: string | null;
  /** The fit entry of a pick, or undefined when the page has none. */
  readonly fitOf: (pick: CatalogPick) => FitListEntry | undefined;
  /** The mark of a pick, or null. */
  readonly markFor: (pick: CatalogPick) => PickMark | null;
  readonly jobs: ReadonlyMap<string, HubDownload | null>;
  readonly enabled: boolean;
  readonly busy: boolean;
  readonly pending: boolean;
  readonly onDownload: (pick: CatalogPick) => void;
  readonly onAction: (id: string, action: DownloadAction) => void;
  readonly actionBusy: boolean;
}) {
  const t = useT();
  return (
    <ul className={styles.picks}>
      {picks.map((pick) => {
        const size = sizeText(t, pick.download.size_bytes) ?? t("reading.none");
        const title = pickTitle(t, pick);
        const job = jobs.get(pick.variant.id) ?? null;
        // Only a label of the known words shows beside a pick. Any other label, and a pick with none, shows nothing.
        const label = pick.fits ? (fitOf(pick)?.label ?? null) : null;
        const row: ReactNode =
          job === null ? (
            <Button
              size="small"
              disabled={!enabled || !pick.fits || busy}
              busy={pending}
              onClick={() => onDownload(pick)}
            >
              {t("setup.model.download", { model: title, size })}
            </Button>
          ) : (
            <DownloadJob job={job} onAction={onAction} busy={actionBusy} />
          );
        return (
          <li key={pick.variant.id} className={styles.pick}>
            <span className={styles.text}>{title}</span>
            <div className={styles.pickMeta}>
              <span className={styles.quiet}>
                {pick.fits || free === null ? size : t("setup.model.needs", { size, free })}
              </span>
              {label !== null && Object.prototype.hasOwnProperty.call(labelWords, label) ? <FitWord label={label} /> : null}
              <Mark mark={markFor(pick)} />
            </div>
            <div className={styles.pickAct}>{row}</div>
          </li>
        );
      })}
    </ul>
  );
}
