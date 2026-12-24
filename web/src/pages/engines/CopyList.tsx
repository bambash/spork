import { useRef, useState } from "react";

import { EngineHealthBroken, type Engine, type EngineInstallation } from "../../api/types.gen";
import { useT } from "../../strings";
import { Badge, Status } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { LeaderList } from "../../ui/LeaderList";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { messageOf } from "../serve/Serve";
import { canRun, healthLabel, keptAsDefault, useCheckCopy, useMakeDefault, useRemoveCopy } from "./engineData";
import styles from "./Engines.module.css";

/** Props of the list of the copies of one engine. */
export interface CopyListProps {
  readonly engine: Engine;
  /** The daemon has the routes of the copies, so each copy shows its actions. */
  readonly actions: boolean;
}

/**
 * The copies of one engine that Spork knows, each with its health, version
 * and problems, and the actions: make it the default, check it again, and
 * remove it from Spork. A removal asks first and says what is deleted. The
 * default copy that Spork installed has no remove button while it can run,
 * and a line says what to do.
 */
export function CopyList({ engine, actions }: CopyListProps) {
  const t = useT();
  const makeDefault = useMakeDefault();
  const check = useCheckCopy();
  const remove = useRemoveCopy();
  const [removing, setRemoving] = useState<EngineInstallation | null>(null);
  const keep = useRef<HTMLButtonElement>(null);

  if (engine.installations.length === 0) {
    return null;
  }

  const closeRemove = (): void => {
    setRemoving(null);
    remove.reset();
  };
  const failure = makeDefault.isError ? makeDefault.error : check.isError ? check.error : null;
  const dismiss = (): void => {
    makeDefault.reset();
    check.reset();
  };

  return (
    <div className={styles.copies}>
      <p className={styles.quiet}>{t("engines.copies.title")}</p>
      <ul className={styles.copyList} aria-label={t("engines.copies.list", { engine: engine.name })}>
        {engine.installations.map((copy) => {
          const health = healthLabel(copy.health);
          const ref = { engineId: engine.id, copyId: copy.id };
          const checking = check.isPending && check.variables?.copyId === copy.id;
          return (
            <li key={copy.id} className={styles.copy}>
              <span className={styles.aside}>
                <Status tone={health.tone}>{t(health.key)}</Status>
                {copy.default ? <Badge tone="info">{t("engines.copy.default")}</Badge> : null}
              </span>
              <LeaderList
                items={[
                  { label: t("engines.fact.folder"), value: <span className={styles.path}>{copy.folder}</span> },
                  { label: t("engines.fact.version"), value: copy.version === "" ? null : copy.version },
                ]}
                unknownText={t("engines.unknown")}
              />
              {copy.problems.map((problem, index) => (
                <p key={`${index}:${problem.code}`} className={styles.text}>
                  {problem.message}
                </p>
              ))}
              {actions ? (
                <div className={styles.actions}>
                  {copy.default ? null : (
                    <Button
                      size="small"
                      disabled={copy.health === EngineHealthBroken}
                      busy={makeDefault.isPending && makeDefault.variables?.copyId === copy.id}
                      aria-label={t("engines.copy.makeDefault.named", { folder: copy.folder })}
                      onClick={() => {
                        check.reset();
                        makeDefault.mutate(ref);
                      }}
                    >
                      {t("engines.copy.makeDefault")}
                    </Button>
                  )}
                  <Button
                    size="small"
                    disabled={check.isPending && !checking}
                    busy={checking}
                    aria-label={t("engines.copy.check.named", { folder: copy.folder })}
                    onClick={() => {
                      makeDefault.reset();
                      check.mutate(ref);
                    }}
                  >
                    {t("engines.copy.check")}
                  </Button>
                  {keptAsDefault(copy) ? null : (
                    <Button
                      size="small"
                      variant="quiet"
                      aria-label={t("engines.copy.remove.named", { folder: copy.folder })}
                      onClick={() => {
                        remove.reset();
                        setRemoving(copy);
                      }}
                    >
                      {t("engines.copy.remove")}
                    </Button>
                  )}
                </div>
              ) : null}
              {actions && keptAsDefault(copy) ? (
                <p className={styles.quiet}>
                  {t(
                    engine.installations.some((other) => other.id !== copy.id && canRun(other))
                      ? "engines.copy.remove.isDefault"
                      : "engines.copy.remove.isOnlyOne",
                  )}
                </p>
              ) : null}
              {checking ? (
                <p className={styles.quiet} role="status">
                  <Spinner size={16} /> {t("engines.copy.checking")}
                </p>
              ) : null}
            </li>
          );
        })}
      </ul>
      {failure !== null ? (
        <Notice kind="failure" live title={t("engines.copy.actionFailed")} onDismiss={dismiss}>
          {messageOf(t, failure)}
        </Notice>
      ) : null}
      {removing !== null ? (
        <Dialog
          open
          onClose={closeRemove}
          kind="confirm"
          title={t("engines.copy.remove.title", { engine: engine.name })}
          initialFocus={keep}
          actions={
            <>
              <Button ref={keep} onClick={closeRemove}>
                {t("engines.copy.remove.keep")}
              </Button>
              <Button
                variant="destructive"
                busy={remove.isPending}
                onClick={() =>
                  remove.mutate({ engineId: engine.id, copyId: removing.id }, { onSuccess: () => setRemoving(null) })
                }
              >
                {t("engines.copy.remove")}
              </Button>
            </>
          }
        >
          <p className={styles.text}>
            {removing.adopted
              ? t("engines.copy.remove.body", { folder: removing.folder })
              : removing.version === ""
                ? t("engines.copy.remove.bodyManagedNoVersion", { folder: removing.folder })
                : t("engines.copy.remove.bodyManaged", { version: removing.version, folder: removing.folder })}
          </p>
          {removing.adopted ? null : (
            <p className={styles.text}>
              {engine.installations.length === 1
                ? t("engines.copy.remove.onlyCopy", { engine: engine.name })
                : t("engines.copy.remove.othersStay")}
            </p>
          )}
          {remove.isError ? (
            <Notice kind="failure" live title={t("engines.copy.remove.failed")}>
              {messageOf(t, remove.error)}
            </Notice>
          ) : null}
        </Dialog>
      ) : null}
    </div>
  );
}
