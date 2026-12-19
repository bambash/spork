import { ApiError } from "../../api/errors";
import { InstanceReady, type FleetPolicy, type Instance } from "../../api/types.gen";
import { useT } from "../../strings";
import { Notice } from "../../ui/Notice";
import { Select, type SelectOption } from "../../ui/Select";
import { Switch } from "../../ui/Switch";
import {
  formatClockTime,
  idleChoices,
  isNotAvailable,
  isPinned,
  useFleetPolicy,
  useSetFleetPolicy,
  withPin,
} from "./fleet";
import styles from "./UnloadRules.module.css";

/** Props of the unload rules. */
export interface UnloadRulesProps {
  /** The instance that holds the engine now, or null. */
  readonly instance: Instance | null;
}

/**
 * The rules by which Spork unloads a model by itself: the idle time for
 * every model, and the pin of the running model. Each change is saved at
 * once. For a ready model it says when it unloads and when it was last used.
 */
export function UnloadRules({ instance }: UnloadRulesProps) {
  const t = useT();
  const policy = useFleetPolicy();
  const save = useSetFleetPolicy();

  if (policy.isPending || (policy.isError && isNotAvailable(policy.error))) {
    return null;
  }
  if (policy.isError) {
    return <p className={styles.quiet}>{t("serve.rules.failed")}</p>;
  }
  const current = policy.data;
  const minutes = current.idle_unload_minutes;
  const pinned = instance !== null && isPinned(current, instance.model);
  const options: SelectOption[] = idleChoices(minutes).map((value) => ({
    value: String(value),
    label: value === 0 ? t("serve.rules.never") : t("serve.rules.after", { minutes: value }),
  }));
  const change = (next: FleetPolicy): void => {
    save.reset();
    save.mutate(next);
  };

  let status: string | null = null;
  if (instance !== null && instance.state === InstanceReady) {
    const parts: string[] = [];
    if (pinned) {
      parts.push(t("serve.rules.pinned"));
    } else if (minutes > 0) {
      parts.push(t("serve.rules.unloadsAfter", { minutes }));
    }
    const used = formatClockTime(instance.last_used_at);
    parts.push(used === null ? t("serve.rules.notUsed") : t("serve.rules.lastUsed", { time: used }));
    status = parts.join(" ");
  }
  const failure =
    save.error instanceof ApiError ? save.error.message : t("request.unknownError");

  return (
    <div className={styles.rules}>
      <h3 className={styles.title}>{t("serve.rules.title")}</h3>
      {status !== null ? <p className={styles.quiet}>{status}</p> : null}
      <Select
        label={t("serve.rules.idle")}
        hint={t("serve.rules.idleHint")}
        options={options}
        value={String(minutes)}
        disabled={save.isPending}
        onChange={(event) => change({ ...current, idle_unload_minutes: Number(event.target.value) })}
      />
      {instance !== null ? (
        <Switch
          label={t("serve.rules.pin", { model: instance.model_name })}
          hint={t("serve.rules.pinHint")}
          checked={pinned}
          disabled={save.isPending}
          onChange={(event) => change(withPin(current, instance.model, event.target.checked))}
        />
      ) : null}
      {save.isError ? (
        <Notice kind="failure" live title={t("serve.rules.saveFailed")} onDismiss={() => save.reset()}>
          {failure}
        </Notice>
      ) : null}
    </div>
  );
}
