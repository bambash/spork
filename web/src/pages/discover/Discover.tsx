import { useState, type FormEvent } from "react";
import type { UseQueryResult } from "@tanstack/react-query";

import { useMeta } from "../../api/provider";
import type { HubSearchResponse } from "../../api/types.gen";
import { useT } from "../../strings";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { EmptyState } from "../../ui/EmptyState";
import { formatAmount } from "../../ui/format";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import { Segmented } from "../../ui/Segmented";
import { Select } from "../../ui/Select";
import { Spinner } from "../../ui/Spinner";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import { TextField } from "../../ui/TextField";
import { isNotAvailable } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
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
import { Downloads } from "./Downloads";
import { RepoView } from "./RepoView";
import styles from "./Discover.module.css";

/**
 * The Discover page: the catalog of the models that Spork knows to run, a
 * search of the Hugging Face Hub, the detail of a repo with its choices and
 * its model card, and the download list. It asks the Hub nothing until the
 * user presses Search. It reads the catalog, and with the download manager
 * the download list, at once. Without the Hub client the catalog stays, and
 * a notice takes the place of the search.
 */
export function Discover() {
  const t = useT();
  const meta = useMeta();
  const [draft, setDraft] = useState<SearchInput>(EMPTY_SEARCH);
  const [submitted, setSubmitted] = useState<SearchInput | null>(null);
  const [repo, setRepo] = useState<string | null>(null);
  const search = useHubSearch(submitted);

  if (repo !== null) {
    return <RepoView repo={repo} onBack={() => setRepo(null)} after={<Downloads />} />;
  }

  const hubMissing =
    (meta.data !== undefined && !meta.data.features.includes(HUB_FEATURE)) ||
    (search.isError && isNotAvailable(search.error));

  const onSubmit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    setSubmitted({ ...draft, text: draft.text.trim() });
  };

  return (
    <div className={styles.discover}>
      <CatalogView />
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
              <Button type="submit" variant="primary">
                {t("action.search")}
              </Button>
            </form>
            <p className={styles.hint}>{t("discover.search.privacy")}</p>
          </Section>
          <Section title={t("discover.results.title")}>
            <Results submitted={submitted !== null} search={search} onOpen={setRepo} />
          </Section>
        </>
      )}
      <Downloads />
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
    <Table caption={t("discover.results.caption")}>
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
            <TD>
              <Button variant="quiet" size="small" onClick={() => onOpen(result.id)}>
                {result.id}
              </Button>
            </TD>
            <TD>
              <span className={styles.badges}>
                {result.formats.length === 0
                  ? t("discover.cell.none")
                  : result.formats.map((format) => <Badge key={format}>{t(formatKey(format))}</Badge>)}
              </span>
            </TD>
            <TD>{result.task === "" ? t("discover.cell.none") : result.task}</TD>
            <TD numeric>{formatAmount(result.downloads)}</TD>
            <TD numeric>{formatAmount(result.likes)}</TD>
          </TR>
        ))}
      </TBody>
    </Table>
  );
}
