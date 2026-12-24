import { useState, type FormEvent } from "react";
import type { UseQueryResult } from "@tanstack/react-query";
import { useLocation, useSearch } from "wouter";

import { useMeta } from "../../api/provider";
import { EngineStateWorking, type HubSearchResponse } from "../../api/types.gen";
import { useT } from "../../strings";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Disclosure } from "../../ui/Disclosure";
import { EmptyState } from "../../ui/EmptyState";
import { formatAmount } from "../../ui/format";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import { Segmented } from "../../ui/Segmented";
import { Select } from "../../ui/Select";
import { Spinner } from "../../ui/Spinner";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import { TextField } from "../../ui/TextField";
import { useEngines } from "../engines/engineData";
import { isNotAvailable } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import { useModelFolders } from "../models/library";
import { tabAddress } from "../models/tabs";
import {
  EMPTY_SEARCH,
  FORMAT_FILTERS,
  formatKey,
  HUB_FEATURE,
  MAX_QUERY_LENGTH,
  SORTS,
  TASKS,
  toSort,
  useHubSearch,
  type SearchInput,
} from "./discoverData";
import { CatalogView } from "./Catalog";
import { DOWNLOADS_FEATURE, useHubDownloads } from "./downloadData";
import { Downloads } from "./Downloads";
import { FROM_RESULTS, REPO_PARAMETER, isFromResults, repoOf } from "./repoAddress";
import { RepoView } from "./RepoView";
import styles from "./Discover.module.css";

/**
 * The Discover tab: the download list when it holds an item, the catalog of
 * the models that Spork knows to run, a search of the Hugging Face Hub, the
 * detail of a repo with its choices and its model card, and the download
 * list otherwise. It says at once when a download cannot start: no main
 * models folder, or no engine to run the model. The page asks the Hub when the
 * person presses Search, opens a repo, or opens an address that names one.
 * Without the Hub client the catalog stays, and a notice takes the place of
 * the search.
 */
export function Discover() {
  const t = useT();
  const meta = useMeta();
  const folders = useModelFolders();
  const engines = useEngines();
  const [, navigate] = useLocation();
  // The repo of the address: a reload or a bookmark opens the same repo.
  const search = useSearch();
  const repo = repoOf(search);
  const downloadsEnabled = meta.data?.features.includes(DOWNLOADS_FEATURE) ?? false;
  const downloadList = useHubDownloads(downloadsEnabled);
  const [draft, setDraft] = useState<SearchInput>(EMPTY_SEARCH);
  const [submitted, setSubmitted] = useState<SearchInput | null>(null);
  const [optionsOpen, setOptionsOpen] = useState(false);
  const results = useHubSearch(submitted);

  // A download needs the main folder. The folder is unknown while it is read,
  // so the page says nothing then, and a read that fails says nothing either.
  const noMainFolder = folders.data !== undefined && folders.data.dir.trim() === "";
  // While the folders are read, every Download is off and says nothing yet.
  const folderPending = folders.isPending;
  const working = engines.data?.engines.some((engine) => engine.state === EngineStateWorking) ?? false;
  const noEngine = engines.isSuccess && !working;
  // The download list comes first while it holds an item, and last otherwise.
  const downloadsFirst = (downloadList.data?.downloads.length ?? 0) > 0;
  // The search options open by themselves when one of them is not the default.
  const changed = [
    draft.format !== EMPTY_SEARCH.format,
    draft.task !== EMPTY_SEARCH.task,
    draft.sort !== EMPTY_SEARCH.sort,
  ].filter(Boolean).length;
  const optionsDiffer = changed > 0;
  // The change is seen during the render, not in an effect.
  const [optionsSeen, setOptionsSeen] = useState(false);
  if (optionsDiffer !== optionsSeen) {
    setOptionsSeen(optionsDiffer);
    if (optionsDiffer) {
      setOptionsOpen(true);
    }
  }

  // A repo that the results open is one step in the history: Back to the results goes back over it.
  const openRepo = (id: string): void => {
    navigate(tabAddress("discover", search, { [REPO_PARAMETER]: id }), { state: FROM_RESULTS });
  };
  // A bookmark has no results before it: the address then loses the repo, and the page keeps no step.
  const backToResults = (): void => {
    if (isFromResults(window.history.state)) {
      window.history.back();
      return;
    }
    navigate(tabAddress("discover", search, { [REPO_PARAMETER]: null }), { replace: true });
  };

  const hubMissing =
    (meta.data !== undefined && !meta.data.features.includes(HUB_FEATURE)) ||
    (results.isError && isNotAvailable(results.error));

  // The repo waits for the meta: without the Hub client it has no view, and the daemon gets no read for it.
  if (repo !== null && meta.isPending) {
    return (
      <p className={styles.status}>
        <Spinner size={16} /> {t("discover.repo.reading")}
      </p>
    );
  }
  // A repo without the Hub client has no view: the notice of the search stands in its place.
  if (repo !== null && !hubMissing) {
    return (
      <RepoView
        key={repo}
        repo={repo}
        noMainFolder={noMainFolder}
        folderPending={folderPending}
        onBack={backToResults}
        after={<Downloads />}
      />
    );
  }

  const onSubmit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    setSubmitted({ ...draft, text: draft.text.trim() });
  };

  return (
    <div className={styles.discover}>
      {downloadsFirst ? <Downloads /> : null}
      {noMainFolder ? (
        <Notice
          kind="caution"
          title={t("discover.noFolder.title")}
          actions={<Link href="/models#folders">{t("action.chooseModelsFolder")}</Link>}
        >
          {t("discover.noFolder.body")}
        </Notice>
      ) : null}
      {!noMainFolder && noEngine ? (
        <p className={styles.hint}>
          {t("discover.noEngine")} <Link href="/models/engines">{t("action.openEngines")}</Link>
        </p>
      ) : null}
      <CatalogView
        noMainFolder={noMainFolder}
        folderPending={folderPending}
        engineWorking={engines.isPending ? undefined : working}
        engines={engines.data?.engines}
      />
      {hubMissing ? (
        <Notice kind="info" title={t("discover.notAvailable.title")}>
          {t("discover.notAvailable.body")}
        </Notice>
      ) : (
        <>
          <Section title={t("discover.search.title")}>
            <form role="search" aria-label={t("discover.search.label")} className={styles.form} onSubmit={onSubmit}>
              <TextField
                label={t("discover.search.text")}
                value={draft.text}
                maxLength={MAX_QUERY_LENGTH}
                onChange={(event) => setDraft({ ...draft, text: event.target.value })}
              />
              <div className={styles.options}>
                <Disclosure
                  label={t("discover.search.options")}
                  aside={
                    changed === 0 ? undefined : (
                      <span className={styles.quiet}>
                        {t(changed === 1 ? "serve.settings.changed.one" : "serve.settings.changed.other", {
                          count: formatAmount(changed),
                        })}
                      </span>
                    )
                  }
                  open={optionsOpen}
                  onOpenChange={setOptionsOpen}
                >
                  <div className={styles.optionFields}>
                    <Segmented
                      label={t("discover.search.format")}
                      value={draft.format}
                      options={FORMAT_FILTERS.map(([value, key]) => ({ value, label: t(key) }))}
                      onChange={(format) => setDraft({ ...draft, format })}
                    />
                    <Select
                      label={t("discover.search.task")}
                      value={draft.task}
                      options={TASKS.map(([value, key]) => ({ value, label: t(key) }))}
                      onChange={(event) => setDraft({ ...draft, task: event.target.value })}
                    />
                    <Select
                      label={t("discover.search.sort")}
                      value={draft.sort}
                      options={SORTS.map(([value, key]) => ({ value, label: t(key) }))}
                      onChange={(event) => setDraft({ ...draft, sort: toSort(event.target.value) })}
                    />
                  </div>
                </Disclosure>
              </div>
              <Button type="submit" variant="primary">
                {t("action.search")}
              </Button>
            </form>
            <p className={styles.hint}>{t("discover.search.privacy")}</p>
          </Section>
          <Section title={t("discover.results.title")}>
            <Results submitted={submitted !== null} search={results} onOpen={openRepo} />
          </Section>
        </>
      )}
      {downloadsFirst ? null : <Downloads />}
    </div>
  );
}

interface ResultsProps {
  readonly submitted: boolean;
  readonly search: UseQueryResult<HubSearchResponse>;
  readonly onOpen: (repo: string) => void;
}

/** The results of the last search, or the state before and while it runs. */
function Results({ submitted, search, onOpen }: ResultsProps) {
  const t = useT();
  if (!submitted) {
    return <EmptyState title={t("discover.results.idle.title")}>{t("discover.results.idle.hint")}</EmptyState>;
  }
  if (search.isPending) {
    return (
      <p className={styles.status}>
        <Spinner size={16} /> {t("discover.results.searching")}
      </p>
    );
  }
  if (search.isError) {
    return (
      <Notice kind="failure" title={t("discover.search.error")}>
        {messageOf(t, search.error)}
      </Notice>
    );
  }
  const results = search.data.results;
  if (results.length === 0) {
    return <EmptyState title={t("discover.results.empty.title")}>{t("discover.results.empty.hint")}</EmptyState>;
  }
  return (
    <Table caption={t("discover.results.caption")} stack>
      <THead>
        <TR>
          <TH>{t("discover.col.repo")}</TH>
          <TH>{t("discover.col.formats")}</TH>
          <TH>{t("discover.col.task")}</TH>
          <TH numeric>{t("discover.col.downloads")}</TH>
          <TH numeric>{t("discover.col.likes")}</TH>
        </TR>
      </THead>
      <TBody>
        {results.map((result) => (
          <TR key={result.id}>
            <TD label={t("discover.col.repo")}>
              <Button variant="quiet" size="small" onClick={() => onOpen(result.id)}>
                {result.id}
              </Button>
            </TD>
            <TD label={t("discover.col.formats")}>
              <span className={styles.badges}>
                {result.formats.length === 0
                  ? t("discover.cell.none")
                  : result.formats.map((format) => <Badge key={format}>{t(formatKey(format))}</Badge>)}
              </span>
            </TD>
            <TD label={t("discover.col.task")}>{result.task === "" ? t("discover.cell.none") : result.task}</TD>
            <TD numeric label={t("discover.col.downloads")}>
              {formatAmount(result.downloads)}
            </TD>
            <TD numeric label={t("discover.col.likes")}>
              {formatAmount(result.likes)}
            </TD>
          </TR>
        ))}
      </TBody>
    </Table>
  );
}
