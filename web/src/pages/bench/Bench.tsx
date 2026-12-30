import { Fragment, useState, type ReactNode } from "react";

import { BenchDone, BenchRunning, type BenchRun, type BenchSummary } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Disclosure } from "../../ui/Disclosure";
import { EmptyState } from "../../ui/EmptyState";
import { formatDate } from "../../ui/format";
import { LeaderList } from "../../ui/LeaderList";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import { Select } from "../../ui/Select";
import { Spinner } from "../../ui/Spinner";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import { isNotAvailable, readyInstance, useFleet } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import { DeviceReport } from "./DeviceReport";
import {
  caseLabel,
  choiceLabel,
  compareRows,
  engineText,
  machineDifferences,
  machineFacts,
  machineText,
  measuredOn,
  type MachineComparison,
  progressText,
  secondsText,
  settingsText,
  speedText,
  stateText,
  useBenchList,
  useBenchRun,
  useCancelBench,
  useStartBench,
} from "./benchData";
import styles from "./Bench.module.css";

/** The result of one run: what it was measured on, the warm-up apart, and each case with its runs and its median. */
function RunResult({ run }: { readonly run: BenchRun }) {
  const t = useT();
  const first = run.cases[0];
  return (
    <div className={styles.result}>
      <p className={styles.measured}>{measuredOn(t, run)}</p>
      <Disclosure label={t("bench.machine.details")}>
        <LeaderList items={machineFacts(t, run.machine)} unknownText={t("bench.fact.notRecorded")} />
      </Disclosure>
      <p className={styles.quiet}>{t("bench.explain", { runs: run.settings.runs })}</p>
      {run.state !== BenchDone && run.failure ? (
        <Notice kind="caution" title={t("bench.notFinished")}>
          {run.failure.message}
        </Notice>
      ) : null}
      {run.warmup ? (
        <Table caption={t("bench.table.warmup")} showCaption>
          <THead>
            <TR>
              <TH>{t("bench.col.case")}</TH>
              <TH numeric>{t("bench.col.ttft")}</TH>
              <TH numeric>{t("bench.col.decode")}</TH>
              <TH numeric>{t("bench.col.prompt")}</TH>
            </TR>
          </THead>
          <TBody>
            <TR>
              <TH scope="row">{first ? caseLabel(t, first) : null}</TH>
              <TD numeric>{secondsText(t, run.warmup.ttft_seconds)}</TD>
              <TD numeric>{speedText(t, run.warmup.decode_tokens_per_second)}</TD>
              <TD numeric>{speedText(t, run.warmup.prompt_tokens_per_second)}</TD>
            </TR>
          </TBody>
        </Table>
      ) : null}
      <Table caption={t("bench.table.cases")} showCaption>
        <THead>
          <TR>
            <TH>{t("bench.col.case")}</TH>
            <TH>{t("bench.col.run")}</TH>
            <TH numeric>{t("bench.col.ttft")}</TH>
            <TH numeric>{t("bench.col.decode")}</TH>
            <TH numeric>{t("bench.col.prompt")}</TH>
          </TR>
        </THead>
        <TBody>
          {run.cases.map((item) => (
            <Fragment key={item.id}>
              {item.samples.map((sample, index) => (
                <TR key={index}>
                  <TH scope="row">{caseLabel(t, item)}</TH>
                  <TD>{t("bench.row.run", { run: index + 1 })}</TD>
                  <TD numeric>{secondsText(t, sample.ttft_seconds)}</TD>
                  <TD numeric>{speedText(t, sample.decode_tokens_per_second)}</TD>
                  <TD numeric>{speedText(t, sample.prompt_tokens_per_second)}</TD>
                </TR>
              ))}
              <TR>
                <TH scope="row">{caseLabel(t, item)}</TH>
                <TH scope="row">{t("bench.row.median")}</TH>
                <TD numeric>{secondsText(t, item.median.ttft_seconds)}</TD>
                <TD numeric>{speedText(t, item.median.decode_tokens_per_second)}</TD>
                <TD numeric>{speedText(t, item.median.prompt_tokens_per_second)}</TD>
              </TR>
            </Fragment>
          ))}
        </TBody>
      </Table>
    </div>
  );
}

/** The saved runs, newest first. Each line names the machine and the settings of its speed. */
function History({ results, keep }: { readonly results: readonly BenchSummary[]; readonly keep: number }) {
  const t = useT();
  if (results.length === 0) {
    return <EmptyState title={t("bench.noResults")} />;
  }
  return (
    <div className={styles.result}>
      <Table caption={t("bench.table.history")} showCaption>
        <THead>
          <TR>
            <TH>{t("bench.col.date")}</TH>
            <TH>{t("bench.col.run")}</TH>
            <TH>{t("bench.col.model")}</TH>
            <TH>{t("bench.col.engine")}</TH>
            <TH>{t("bench.col.settings")}</TH>
            <TH>{t("bench.col.machine")}</TH>
            <TH>{t("bench.col.state")}</TH>
            <TH numeric>{t("bench.col.medianDecode")}</TH>
          </TR>
        </THead>
        <TBody>
          {results.map((result) => (
            <TR key={result.id}>
              <TD>{formatDate(new Date(result.started_at)) ?? t("reading.none")}</TD>
              <TD mono>{result.id}</TD>
              <TH scope="row">{result.target.model_name || result.target.model}</TH>
              <TD>{engineText(result.target)}</TD>
              <TD>{settingsText(t, result.target)}</TD>
              <TD>{machineText(t, result.machine)}</TD>
              <TD>{stateText(t, result.state)}</TD>
              <TD numeric>{speedText(t, result.decode_tokens_per_second)}</TD>
            </TR>
          ))}
        </TBody>
      </Table>
      <p className={styles.quiet}>{t("bench.keep", { keep })}</p>
    </div>
  );
}

/** The mark of two results from different machines or setups, with the values that differ and the older-result line. */
function MachineMark({ comparison }: { readonly comparison: MachineComparison }) {
  const t = useT();
  return (
    <>
      {comparison.kind !== "same" ? (
        <Notice
          kind={comparison.kind === "machine" ? "caution" : "info"}
          title={t(comparison.kind === "machine" ? "bench.compare.otherMachine" : "bench.compare.otherSetup")}
        >
          <p>{t("bench.compare.differs")}</p>
          <ul className={styles.differences}>
            {comparison.differences.map((difference) => (
              <li key={difference.label}>
                {t("bench.compare.difference", {
                  label: difference.label,
                  first: difference.first,
                  second: difference.second,
                })}
              </li>
            ))}
          </ul>
        </Notice>
      ) : null}
      {comparison.incomplete ? <p className={styles.quiet}>{t("bench.compare.notRecorded")}</p> : null}
    </>
  );
}

/** The medians of two runs, case by case. */
function CompareTable({ a, b }: { readonly a: BenchRun; readonly b: BenchRun }) {
  const t = useT();
  const metric = (key: "bench.col.ttft" | "bench.col.decode" | "bench.col.prompt", side: "first" | "second"): string =>
    t(side === "first" ? "bench.col.first" : "bench.col.second", { metric: t(key) });
  return (
    <div className={styles.result}>
      <p className={styles.measured}>{t("bench.compare.firstLine", { line: measuredOn(t, a) })}</p>
      <p className={styles.measured}>{t("bench.compare.secondLine", { line: measuredOn(t, b) })}</p>
      <MachineMark comparison={machineDifferences(t, a.machine, b.machine)} />
      <Table caption={t("bench.table.compare")} showCaption>
        <THead>
          <TR>
            <TH>{t("bench.col.case")}</TH>
            <TH numeric>{metric("bench.col.decode", "first")}</TH>
            <TH numeric>{metric("bench.col.decode", "second")}</TH>
            <TH numeric>{metric("bench.col.ttft", "first")}</TH>
            <TH numeric>{metric("bench.col.ttft", "second")}</TH>
            <TH numeric>{metric("bench.col.prompt", "first")}</TH>
            <TH numeric>{metric("bench.col.prompt", "second")}</TH>
          </TR>
        </THead>
        <TBody>
          {compareRows(a, b).map((row) => {
            const item = row.a ?? row.b;
            return (
              <TR key={row.id}>
                <TH scope="row">{item ? caseLabel(t, item) : row.id}</TH>
                <TD numeric>{speedText(t, row.a?.median.decode_tokens_per_second)}</TD>
                <TD numeric>{speedText(t, row.b?.median.decode_tokens_per_second)}</TD>
                <TD numeric>{secondsText(t, row.a?.median.ttft_seconds)}</TD>
                <TD numeric>{secondsText(t, row.b?.median.ttft_seconds)}</TD>
                <TD numeric>{speedText(t, row.a?.median.prompt_tokens_per_second)}</TD>
                <TD numeric>{speedText(t, row.b?.median.prompt_tokens_per_second)}</TD>
              </TR>
            );
          })}
        </TBody>
      </Table>
    </div>
  );
}

/**
 * The Bench page: what would be measured and a start, the live progress
 * with a cancel, the last result, the history, and two results side by
 * side. The page holds up without the bench service.
 */
export function Bench() {
  const t = useT();
  const list = useBenchList();
  const fleet = useFleet();
  const start = useStartBench();
  const cancel = useCancelBench();
  const [pickA, setPickA] = useState("");
  const [pickB, setPickB] = useState("");
  const lastId = list.data?.results[0]?.id ?? null;
  const last = useBenchRun(lastId);
  const runA = useBenchRun(pickA === "" ? null : pickA);
  const runB = useBenchRun(pickB === "" ? null : pickB);

  if (list.isError && isNotAvailable(list.error)) {
    return (
      <div className={styles.bench}>
        <Notice kind="info" title={t("bench.notAvailable.title")}>
          {t("bench.notAvailable.body")}
        </Notice>
      </div>
    );
  }
  if (list.isError) {
    return (
      <div className={styles.bench}>
        <Notice
          kind="failure"
          title={t("bench.readFailed")}
          actions={
            <Button size="small" onClick={() => void list.refetch()}>
              {t("action.tryAgain")}
            </Button>
          }
        >
          {messageOf(t, list.error)}
        </Notice>
      </div>
    );
  }
  if (list.data === undefined) {
    return (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("bench.reading")}
      </p>
    );
  }

  const { running, results, keep } = list.data;
  const ready = readyInstance(fleet.data?.instances ?? []);
  const options = [
    { value: "", label: t("bench.compare.choose") },
    ...results.map((result) => ({ value: result.id, label: choiceLabel(t, result) })),
  ];

  // A run that has ended but is still being saved is held by the bench. Its
  // progress is not shown and it cannot be cancelled, so only a line says so.
  let startPart: ReactNode;
  if (running && running.state === BenchRunning) {
    startPart = (
      <div className={styles.actions}>
        <p role="status" aria-label={t("bench.progress.label")}>
          <Spinner size={16} /> {progressText(t, running)}
        </p>
        <Button busy={cancel.isPending} onClick={() => cancel.mutate(running.id)}>
          {t("action.cancelBench")}
        </Button>
      </div>
    );
  } else if (running) {
    startPart = (
      <p className={styles.quiet} role="status">
        <Spinner size={16} /> {t("bench.saving")}
      </p>
    );
  } else if (ready) {
    startPart = (
      <div className={styles.actions}>
        <p className={styles.measured}>{t("bench.willMeasure", { model: ready.model_name || ready.model, engine: ready.engine_name })}</p>
        <Button variant="primary" busy={start.isPending} onClick={() => start.mutate()}>
          {t("action.startBench")}
        </Button>
      </div>
    );
  } else {
    startPart = (
      <EmptyState
        title={t("bench.nothingLoaded.title")}
        action={<Link href="/models">{t("bench.nothingLoaded.link")}</Link>}
      >
        {t("bench.nothingLoaded.body")}
      </EmptyState>
    );
  }

  let lastPart: ReactNode;
  if (lastId === null) {
    lastPart = <EmptyState title={t("bench.noResults")} />;
  } else if (last.data) {
    lastPart = <RunResult run={last.data} />;
  } else if (last.isError) {
    lastPart = (
      <Notice kind="failure" title={t("bench.readFailed")}>
        {messageOf(t, last.error)}
      </Notice>
    );
  } else {
    lastPart = <Spinner size={16} label={t("bench.reading")} />;
  }

  return (
    <div className={styles.bench}>
      <Section title={t("bench.section.start")}>
        {startPart}
        {start.isError ? (
          <Notice kind="failure" live title={t("bench.startFailed")}>
            {messageOf(t, start.error)}
          </Notice>
        ) : null}
        {cancel.isError ? (
          <Notice kind="failure" live title={t("bench.cancelFailed")}>
            {messageOf(t, cancel.error)}
          </Notice>
        ) : null}
      </Section>
      <Section title={t("bench.section.last")}>{lastPart}</Section>
      <Section title={t("bench.section.history")}>
        <History results={results} keep={keep} />
      </Section>
      <Section title={t("bench.section.compare")}>
        {results.length < 2 ? (
          <p className={styles.quiet}>{t("bench.compare.needTwo")}</p>
        ) : (
          <div className={styles.result}>
            <div className={styles.picks}>
              <Select label={t("bench.compare.first")} options={options} value={pickA} onChange={(e) => setPickA(e.target.value)} />
              <Select label={t("bench.compare.second")} options={options} value={pickB} onChange={(e) => setPickB(e.target.value)} />
            </div>
            {runA.data && runB.data ? <CompareTable a={runA.data} b={runB.data} /> : null}
          </div>
        )}
      </Section>
      <Section title={t("bench.section.report")}>
        <DeviceReport results={results} />
      </Section>
    </div>
  );
}
