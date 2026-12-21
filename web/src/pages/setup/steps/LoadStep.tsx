import type { StepId, SetupFacts } from "../setupData";
import { loadOrder } from "../setupData";
import { useT } from "../../../strings";
import { Button } from "../../../ui/Button";
import { Link } from "../../../ui/Link";
import { Notice } from "../../../ui/Notice";
import { useLoadModel } from "../../serve/fleet";
import { FailureAdvice } from "../../serve/FailureAdvice";
import { InstanceTicket } from "../../serve/InstanceTicket";
import { messageOf } from "../../serve/Serve";
import styles from "../Setup.module.css";

/**
 * The load step. It loads the model with its daemon defaults: the request
 * sends the model alone, so no setting is shown here. A failed load shows the
 * daemon's advice, and the Serve page keeps the full controls.
 */
export function LoadStep({ facts, onDo }: { readonly facts: SetupFacts; readonly onDo: (id: StepId) => void }) {
  const t = useT();
  const load = useLoadModel();
  const first = loadOrder(facts.served, facts.instances)[0] ?? null;
  // A model with no name shows its ID, so the button never reads "Load " alone.
  const target = first === null ? null : { ...first, name: first.name === "" ? first.id : first.name };
  const start = (): void => {
    if (target !== null) {
      load.mutate({ model: target.id });
    }
  };

  if (facts.workingEngine === null) {
    return (
      <>
        <p className={styles.quiet}>{t("setup.load.noEngine")}</p>
        <div className={styles.actions}>
          <Button onClick={() => onDo("engine")}>{t("setup.do")}</Button>
        </div>
      </>
    );
  }
  if (facts.loading !== null) {
    return <InstanceTicket instance={facts.loading} />;
  }
  if (facts.failed !== null) {
    return (
      <FailureAdvice
        instance={facts.failed}
        live={load.isPending || load.isSuccess}
        primary
        loadPending={load.isPending}
        onLoadAgain={target === null ? undefined : start}
        log={null}
      />
    );
  }
  if (load.isError) {
    return (
      <>
        <Notice kind="failure" live title={t("setup.load.failed")}>
          {messageOf(t, load.error)}
        </Notice>
        <div className={styles.actions}>
          <Button onClick={start} busy={load.isPending}>
            {t("action.tryAgain")}
          </Button>
          <Link href="/serve">{t("action.openServe")}</Link>
        </div>
      </>
    );
  }
  if (target === null) {
    return (
      <>
        <p className={styles.quiet}>{t("setup.load.noModel")}</p>
        <div className={styles.actions}>
          <Button onClick={() => onDo("model")}>{t("setup.do")}</Button>
        </div>
      </>
    );
  }
  return (
    <>
      <p className={styles.text}>{target.name}</p>
      <div className={styles.actions}>
        <Button variant="primary" busy={load.isPending} disabled={load.isSuccess} onClick={start}>
          {t("setup.load.named", { model: target.name })}
        </Button>
      </div>
      <p className={styles.quiet}>
        <Link href="/serve">{t("setup.load.choose")}</Link>
      </p>
    </>
  );
}
