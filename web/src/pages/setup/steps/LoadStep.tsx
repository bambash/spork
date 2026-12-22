import type { StepId, SetupFacts } from "../setupData";
import { loadOrder } from "../setupData";
import { useT } from "../../../strings";
import { Button } from "../../../ui/Button";
import { Link } from "../../../ui/Link";
import { Notice } from "../../../ui/Notice";
import { Status } from "../../../ui/Badge";
import { labelWord, labelsOf, useEngineChecks, useFitList } from "../../serve/fit";
import { isActive, useLoadModel } from "../../serve/fleet";
import { FailureAdvice } from "../../serve/FailureAdvice";
import { InstanceTicket } from "../../serve/InstanceTicket";
import { messageOf } from "../../serve/Serve";
import styles from "../Setup.module.css";

// The labels that read as a quiet fact, as on the Serve list. The others read as a status.
const quietFits: readonly string[] = ["fits", "streams_from_disk"];

/**
 * The fit label of the model to load, in the words of the Serve page. A fit is
 * advice: it never blocks the load. No label, or a label this page does not
 * know, shows nothing.
 */
function LoadFit({ label }: { readonly label: string | null }) {
  const t = useT();
  if (label === null) {
    return null;
  }
  if (quietFits.includes(label)) {
    return <p className={styles.quiet}>{labelWord(t, label)}</p>;
  }
  const tone = label === "tight" ? "caution" : label === "will_not_fit" ? "failure" : null;
  if (tone === null) {
    return null;
  }
  return (
    <>
      <p className={styles.text}>
        <Status tone={tone}>{labelWord(t, label)}</Status>
      </p>
      <p className={styles.quiet}>{t(label === "tight" ? "serve.fit.line.tight" : "serve.fit.besideLoad")}</p>
    </>
  );
}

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
  // The fit of the model to load. A failed or pending read, or a list without the model, gives no label.
  const fitList = useFitList(target === null ? undefined : [target.id], facts.instances.some(isActive));
  useEngineChecks(facts.served, fitList.data);
  const fit = target === null ? null : (labelsOf(fitList.data).get(target.id) ?? null);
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
          <Link href="/models">{t("action.openModels")}</Link>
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
      <LoadFit label={fit} />
      <div className={styles.actions}>
        <Button variant="primary" busy={load.isPending} disabled={load.isSuccess} onClick={start}>
          {t("setup.load.named", { model: target.name })}
        </Button>
      </div>
      <p className={styles.quiet}>
        <Link href="/models">{t("setup.load.choose")}</Link>
      </p>
    </>
  );
}
