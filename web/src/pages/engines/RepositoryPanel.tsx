import { useRef, useState, type FormEvent, type ReactNode, type Ref } from "react";

import {
  EngineRepoAccepted,
  EngineRepoNotAccepted,
  type Engine,
  type EngineRepository,
  type EngineRepositoryRequest,
} from "../../api/types.gen";
import { useT } from "../../strings";
import { Badge, Status } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { LeaderList, type LeaderItem } from "../../ui/LeaderList";
import { Notice } from "../../ui/Notice";
import { Segmented } from "../../ui/Segmented";
import { Spinner } from "../../ui/Spinner";
import { TextField } from "../../ui/TextField";
import { messageOf } from "../serve/Serve";
import { isLocalRefusal } from "../settings/workbench";
import styles from "./Engines.module.css";
import {
  chosenSource,
  fieldErrorOf,
  isDefaultRepository,
  sourceChoiceLabel,
  trustLabel,
  trustTextKey,
  useEngineRepository,
  useSaveEngineRepository,
} from "./repoData";

/** Props of the repository of one engine. */
export interface RepositoryPanelProps {
  readonly engine: Engine;
}

/** The control that sent the last save, so its result shows beside it. */
type Action = "repo" | "accept" | "withdraw";

/** What the acceptance dialog showed when it opened. */
interface AcceptAsk {
  readonly saved: string;
  readonly effective: string;
}

/**
 * The repository of one engine and its controls. A session of this machine
 * changes the repository, accepts a repository that Spork cannot verify
 * after a plain statement of what that means, and takes the acceptance
 * back. A session of another device sees the state and why it cannot change
 * it.
 */
function RepositoryView({
  engine,
  repo,
  acceptRef,
}: {
  readonly engine: Engine;
  readonly repo: EngineRepository;
  readonly acceptRef?: Ref<HTMLButtonElement> | undefined;
}) {
  const t = useT();
  const save = useSaveEngineRepository(engine.id);
  // The text that the owner typed. Until the owner types, the field shows the saved text, so a read that changes it shows here.
  const [typed, setTyped] = useState<string | null>(null);
  const text = typed ?? repo.saved;
  const [action, setAction] = useState<Action | null>(null);
  // The repository that the acceptance dialog showed when it opened. Its confirm sends this one, not the current data.
  const [asking, setAsking] = useState<AcceptAsk | null>(null);
  const keepOff = useRef<HTMLButtonElement>(null);

  // A refusal of another device: the controls go, and the calm notice says why.
  const refused = save.isError && isLocalRefusal(save.error);
  const canChange = repo.can_change && !refused;
  const isDefault = isDefaultRepository(repo);
  const trust = trustLabel(repo.trust);
  const showTrust = repo.has_channel && repo.problem === "";
  const fieldError = action === "repo" && save.isError ? fieldErrorOf(t, save.error) : undefined;
  // With a problem, the saved text is not shown, so an empty field is a change: it returns to the default.
  const unchanged = repo.problem === "" && text.trim() === repo.saved;
  const savedName = save.data?.effective ?? repo.effective;

  const send = (next: Action, body: EngineRepositoryRequest, onSaved?: (data: EngineRepository) => void): void => {
    if (save.isPending) {
      return;
    }
    save.reset();
    setAction(next);
    save.mutate(body, { onSuccess: (data) => onSaved?.(data) });
  };

  const onSubmit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (unchanged) {
      return;
    }
    // A change of the repository always asks again: the acceptance does not move to the new one.
    send("repo", { repo: text.trim(), accept: false }, () => setTyped(null));
  };

  const facts: LeaderItem[] = [
    {
      label: t("engines.repo.follows"),
      value:
        repo.effective === "" ? null : (
          <span className={styles.aside}>
            <span className={styles.path}>{repo.effective}</span>
            {isDefault ? <Badge>{t("engines.repo.isDefault")}</Badge> : null}
          </span>
        ),
    },
  ];
  if (!isDefault) {
    facts.push({ label: t("engines.repo.default"), value: <span className={styles.path}>{repo.default}</span> });
  }
  if (showTrust) {
    facts.push({ label: t("engines.repo.trust"), value: <Status tone={trust.tone}>{t(trust.key)}</Status> });
  }

  return (
    <div className={styles.form}>
      <LeaderList items={facts} unknownText={t("engines.unknown")} />
      {repo.has_channel ? null : <p className={styles.quiet}>{t("engines.repo.noChannel", { engine: engine.name })}</p>}
      {showTrust ? <p className={styles.quiet}>{t(trustTextKey(repo.trust))}</p> : null}
      {canChange ? (
        <>
          {showTrust && repo.trust === EngineRepoNotAccepted ? (
            <div className={styles.actions}>
              <Button
                ref={acceptRef}
                size="small"
                busy={save.isPending && action === "accept"}
                onClick={() => setAsking({ saved: repo.saved, effective: repo.effective })}
              >
                {t("engines.repo.accept.open")}
              </Button>
            </div>
          ) : null}
          {showTrust && repo.trust === EngineRepoAccepted ? (
            <div className={styles.actions}>
              <Button
                size="small"
                busy={save.isPending && action === "withdraw"}
                onClick={() => send("withdraw", { repo: repo.saved, accept: false })}
              >
                {t("engines.repo.withdraw")}
              </Button>
            </div>
          ) : null}
          <form className={styles.form} onSubmit={onSubmit} noValidate>
            {repo.channels.length > 0 ? (
              <>
                <Segmented
                  label={t("engines.repo.source.title")}
                  options={repo.channels.map((choice) => ({ value: choice.id, label: sourceChoiceLabel(t, choice) }))}
                  value={chosenSource(repo, text)}
                  onChange={(id) => {
                    const choice = repo.channels.find((entry) => entry.id === id);
                    if (choice !== undefined) {
                      setTyped(choice.repository);
                    }
                  }}
                />
                <p className={styles.quiet}>{t("engines.repo.source.hint")}</p>
                {repo.problem === "" && text.trim() !== repo.saved ? (
                  <p className={styles.quiet}>{t("engines.repo.source.unsaved")}</p>
                ) : null}
              </>
            ) : null}
            <TextField
              label={t("engines.repo.field")}
              hint={t("engines.repo.field.hint", { default: repo.default })}
              error={fieldError}
              mono
              value={text}
              onChange={(event) => setTyped(event.target.value)}
              autoComplete="off"
              spellCheck={false}
            />
            <div className={styles.actions}>
              <Button type="submit" disabled={unchanged} busy={save.isPending && action === "repo"}>
                {t("engines.repo.save")}
              </Button>
            </div>
          </form>
        </>
      ) : (
        <Notice kind="info" live={refused} title={t("engines.repo.localOnly.title")}>
          {t("engines.repo.localOnly")}
        </Notice>
      )}

      {save.isSuccess && action === "repo" ? (
        <Notice kind="success" live title={t("engines.repo.saved", { repo: savedName })} />
      ) : null}
      {save.isSuccess && action === "accept" ? (
        <Notice kind="success" live title={t("engines.repo.accepted", { repo: savedName })} />
      ) : null}
      {save.isSuccess && action === "withdraw" ? (
        <Notice kind="success" live title={t("engines.repo.withdrawn", { repo: savedName })} />
      ) : null}
      {save.isError && !refused && fieldError === undefined ? (
        <Notice kind="failure" live title={t("engines.repo.saveFailed")} onDismiss={() => save.reset()}>
          {messageOf(t, save.error)}
        </Notice>
      ) : null}

      {asking !== null ? (
        <Dialog
          open
          onClose={() => setAsking(null)}
          kind="confirm"
          title={t("engines.repo.accept.title", { repo: asking.effective })}
          initialFocus={keepOff}
          actions={
            <>
              <Button ref={keepOff} onClick={() => setAsking(null)}>
                {t("engines.repo.accept.keepOff")}
              </Button>
              <Button
                variant="primary"
                onClick={() => {
                  setAsking(null);
                  send("accept", { repo: asking.saved, accept: true });
                }}
              >
                {t("engines.repo.accept.confirm")}
              </Button>
            </>
          }
        >
          <p className={styles.text}>{t("engines.repo.accept.body.check")}</p>
          <p className={styles.text}>{t("engines.repo.accept.body.runs")}</p>
          <p className={styles.text}>{t("engines.repo.accept.body.scope", { repo: asking.effective })}</p>
        </Dialog>
      ) : null}
    </div>
  );
}

/**
 * The repository that an engine follows and its controls. An engine without
 * a repository setting shows nothing. The releases sit in their own panel,
 * and a problem of the repository shows outside the details, on the card.
 */
export function RepositoryPanel({
  engine,
  acceptRef,
}: RepositoryPanelProps & { readonly acceptRef?: Ref<HTMLButtonElement> | undefined }) {
  const t = useT();
  const repo = useEngineRepository(engine.id);
  // A read that fails shows outside the details, with its Try again, on the engine card.
  if (repo.isError) {
    return null;
  }

  let body: ReactNode;
  if (repo.data === undefined) {
    body = (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("engines.repo.reading")}
      </p>
    );
  } else {
    body = <RepositoryView engine={engine} repo={repo.data} acceptRef={acceptRef} />;
  }

  return (
    <section className={styles.repository} aria-label={t("engines.repo.title")}>
      <p className={styles.quiet}>{t("engines.repo.title")}</p>
      {body}
    </section>
  );
}
