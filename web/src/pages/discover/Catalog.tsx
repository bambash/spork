import { useId, type ReactNode } from "react";

import { useMeta } from "../../api/provider";
import type { CatalogFamily, CatalogMeasurement, CatalogVariant, Engine, HubDownloadList } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Disclosure } from "../../ui/Disclosure";
import { sizeText } from "../../ui/format";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import { Spinner } from "../../ui/Spinner";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import { isNotAvailable, useFleet } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import { CardFit, type CatalogFitState } from "./CardFit";
import { FIT_FEATURE, fitKey, isFitMissing, useCatalogFit } from "./catalogFit";
import {
  CATALOG_FEATURE,
  catalogRequest,
  measuredOnText,
  sourceName,
  sourceText,
  speedOf,
  tokensText,
  useCatalog,
  variantTitle,
  WORKLOADS,
} from "./catalogData";
import { DOWNLOADS_FEATURE, requestInList, useAddDownload, useHubDownloads } from "./downloadData";
import styles from "./Discover.module.css";

/** What every card needs: its download, and the fit of the memory. */
interface CardContext {
  /** The daemon has the download manager. */
  readonly downloads: boolean;
  /** The download list, or undefined while it is not read. */
  readonly list: HubDownloadList | undefined;
  /** The main models folder is not set: a download cannot start. */
  readonly noMainFolder: boolean;
  /** The folder settings are still read: a download waits, with no reason yet. */
  readonly folderPending: boolean;
  /** The memory fit of the cards, or null when the page does not check it. */
  readonly fit: CatalogFitState | null;
}

/**
 * The catalog: the model families that Spork knows to run. Each variant
 * shows its engine, its caveat, its measured speeds with the machine and the
 * engine they were measured on, and the source of each claim. A variant with
 * a download source has a Download button that adds the same download as the
 * repo view. The catalog shows nothing when the daemon has no catalog, when
 * the route answers not_available, or when the catalog has no family.
 */
export function CatalogView({
  noMainFolder = false,
  folderPending = false,
  engineWorking,
  engines = [],
}: {
  readonly noMainFolder?: boolean | undefined;
  readonly folderPending?: boolean | undefined;
  /** True when an engine is working, false when none is, and undefined while the engines are read. */
  readonly engineWorking?: boolean | undefined;
  /** The engines with their copies. A change reads the labels again. */
  readonly engines?: readonly Engine[] | undefined;
}) {
  const t = useT();
  const meta = useMeta();
  const features = meta.data?.features ?? [];
  const enabled = features.includes(CATALOG_FEATURE);
  const downloads = features.includes(DOWNLOADS_FEATURE);
  const catalog = useCatalog(enabled);
  const list = useHubDownloads(downloads);
  const fleet = useFleet();
  const key = fitKey(fleet.data?.instances ?? [], engines);
  const fitFeature = enabled && features.includes(FIT_FEATURE);
  // Until the engines and the fleet are read, each card with a download shows its section as checking.
  // The labels are read only once both are known, so the open does not read twice.
  const waiting = fitFeature && (engineWorking === undefined || fleet.isPending);
  const working = engineWorking === true;
  const fit = useCatalogFit(fitFeature && working && !fleet.isPending, key);

  if (!enabled || (catalog.isError && isNotAvailable(catalog.error))) {
    return null;
  }
  if (catalog.isSuccess && catalog.data.families.length === 0) {
    return null;
  }

  let body: ReactNode;
  if (catalog.isPending) {
    body = (
      <p className={styles.status}>
        <Spinner size={16} /> {t("catalog.reading")}
      </p>
    );
  } else if (catalog.isError) {
    body = (
      <Notice kind="failure" title={t("catalog.error")}>
        {messageOf(t, catalog.error)}
      </Notice>
    );
  } else {
    // No section when the feature is off, when no engine works, or when the daemon has no route for the labels.
    // Another failed read keeps the section, which then reads as not known.
    let fitState: CatalogFitState | null = null;
    if (waiting) {
      fitState = { list: undefined, checking: true, reading: true, failed: false, readAt: 0, key };
    } else if (fitFeature && working && !(fit.isError && isFitMissing(fit.error))) {
      fitState = {
        list: fit.data,
        checking: fit.isLoading,
        reading: fit.isFetching,
        failed: fit.isError,
        readAt: fit.dataUpdatedAt,
        key,
      };
    }
    const context: CardContext = { downloads, list: list.data, noMainFolder, folderPending, fit: fitState };
    body = (
      <>
        <p className={styles.hint}>{t("catalog.intro")}</p>
        {catalog.data.families.map((family) => (
          <Family key={family.id} family={family} context={context} />
        ))}
      </>
    );
  }
  return <Section title={t("catalog.title")}>{body}</Section>;
}

/** The source of a claim, small, after the claim. */
function Source({ text }: { readonly text: string }) {
  return (
    <>
      {" "}
      <small className={styles.source}>{text}</small>
    </>
  );
}

/** One family: its name, what it is good at when the catalog says so, and its variants. */
function Family({ family, context }: { readonly family: CatalogFamily; readonly context: CardContext }) {
  const t = useT();
  const headingId = useId();
  return (
    <section className={styles.family} aria-labelledby={headingId}>
      <h3 id={headingId} className={styles.familyName}>
        {family.name}
      </h3>
      {family.good_at === "" ? null : (
        <p className={styles.claim}>
          {family.good_at}
          {family.good_at_provenance === null ? null : <Source text={sourceText(t, family.good_at_provenance)} />}
        </p>
      )}
      {family.variants.map((variant) => (
        <Variant key={variant.id} family={family} variant={variant} context={context} />
      ))}
    </section>
  );
}

/** Props of one variant. */
interface VariantProps {
  readonly family: CatalogFamily;
  readonly variant: CatalogVariant;
  readonly context: CardContext;
}

/** One variant: its engine, its caveat, its memory fit, its measured speeds and its download. */
function Variant({ family, variant, context }: VariantProps) {
  const t = useT();
  const headingId = useId();
  const title = variantTitle(t, variant);
  const forModel = t("catalog.card.forModel", { family: family.name, variant: title });
  return (
    <article className={styles.variant} aria-labelledby={headingId}>
      <h4 id={headingId} className={styles.variantName}>
        {title}
      </h4>
      <p className={styles.claim}>
        {t("catalog.engine", { engine: variant.engine })}
        <Source text={sourceText(t, variant.engine_provenance)} />
      </p>
      {variant.note === "" ? null : (
        <p className={styles.claim}>
          {t("catalog.note", { note: variant.note })}
          {variant.note_provenance === null ? null : <Source text={sourceText(t, variant.note_provenance)} />}
        </p>
      )}
      <CardFit variant={variant} fit={context.fit} forModel={forModel} />
      {variant.measurements.length === 0 ? null : (
        <Disclosure label={t("catalog.speeds.title")} nameSuffix={forModel}>
          <Speeds
            caption={t("catalog.speeds.caption", { family: family.name, variant: title })}
            measurements={variant.measurements}
          />
        </Disclosure>
      )}
      <VariantDownload family={family} title={title} variant={variant} context={context} />
    </article>
  );
}

/**
 * The measured speeds of a variant: one row for each measurement, named by
 * the machine and the engine with its version, the four workloads in a fixed
 * order, and the source of the row. The caption says the unit once.
 */
function Speeds({ caption, measurements }: { readonly caption: string; readonly measurements: readonly CatalogMeasurement[] }) {
  const t = useT();
  return (
    <Table caption={caption} showCaption>
      <THead>
        <TR>
          <TH>{t("catalog.col.measuredOn")}</TH>
          {WORKLOADS.map(([workload, key]) => (
            <TH key={workload} numeric>
              {t(key)}
            </TH>
          ))}
          <TH>{t("catalog.col.source")}</TH>
        </TR>
      </THead>
      <TBody>
        {measurements.map((measurement, index) => (
          <TR key={index}>
            <TH scope="row">{measuredOnText(t, measurement)}</TH>
            {WORKLOADS.map(([workload]) => (
              <TD key={workload} numeric>
                {tokensText(t, speedOf(measurement, workload))}
              </TD>
            ))}
            <TD>{sourceName(measurement.provenance)}</TD>
          </TR>
        ))}
      </TBody>
    </Table>
  );
}

/** Props of the download part of a variant. */
interface VariantDownloadProps {
  readonly family: CatalogFamily;
  /** The title of the variant, as its heading shows it. */
  readonly title: string;
  readonly variant: CatalogVariant;
  readonly context: CardContext;
}

/**
 * The download of a variant: its size and the source of the claim, and the
 * Download button with the download manager. The button and its notices are
 * those of the repo view. A variant without a source says so in plain text.
 * Each variant owns its add, so a download of one variant does not change the
 * state of another.
 */
function VariantDownload({ family, title, variant, context }: VariantDownloadProps) {
  const t = useT();
  const { downloads, list, noMainFolder, folderPending } = context;
  const add = useAddDownload();
  const reasonId = useId();
  const blocked = noMainFolder || folderPending;
  if (variant.download === null) {
    return <p className={styles.quiet}>{t("catalog.download.none")}</p>;
  }
  const request = catalogRequest(variant.download);
  const size = sizeText(t, variant.download.size_bytes) ?? t("reading.none");
  const listed = requestInList(list, request);
  return (
    <div className={styles.download}>
      <p className={styles.claim}>
        {t("catalog.download.size", { size })}
        <Source text={sourceText(t, variant.download.provenance)} />
      </p>
      {downloads ? (
        <div className={styles.downloadAction}>
          <Button
            size="small"
            disabled={listed || blocked}
            busy={add.isPending}
            aria-label={t("catalog.download.named", { family: family.name, variant: title })}
            aria-describedby={noMainFolder ? reasonId : undefined}
            onClick={() => add.mutate(request)}
          >
            {t("action.download")}
          </Button>
          {noMainFolder ? (
            <span id={reasonId} className={styles.quiet}>
              {t("discover.download.noFolder")} <Link href="/models#folders">{t("action.chooseModelsFolder")}</Link>
            </span>
          ) : null}
          {listed && !blocked ? <span className={styles.quiet}>{t("discover.download.inList")}</span> : null}
        </div>
      ) : (
        <p className={styles.quiet}>{t("discover.choices.noDownloads")}</p>
      )}
      {add.isError ? (
        <Notice kind="failure" live title={t("downloads.addFailed")}>
          {messageOf(t, add.error)}
        </Notice>
      ) : null}
      {add.isSuccess ? (
        <Notice kind="success" live title={t("downloads.added.title")}>
          {t("downloads.added.body")}
        </Notice>
      ) : null}
    </div>
  );
}
