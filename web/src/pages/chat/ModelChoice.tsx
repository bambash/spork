import { InstanceReady, type Instance } from "../../api/types.gen";
import { useT } from "../../strings";
import { Select } from "../../ui/Select";
import { readyInstance } from "../serve/fleet";

/**
 * The model that gets the next message. The chosen model wins while it is
 * ready. Else the ready model with the name of the last reply, so a reloaded
 * conversation keeps its model. Else the first ready model.
 */
export function chooseTarget(
  instances: readonly Instance[],
  chosen: string | null,
  lastModel: string,
): Instance | null {
  const ready = instances.filter((instance) => instance.state === InstanceReady);
  const picked = chosen === null ? undefined : ready.find((instance) => instance.served_name === chosen);
  if (picked !== undefined) {
    return picked;
  }
  const same = lastModel === "" ? undefined : ready.find((instance) => instance.model_name === lastModel);
  return same ?? readyInstance(ready);
}

/** Props of the choice of a model. */
export interface ModelChoiceProps {
  /** The ready models, two or more. */
  readonly choices: readonly Instance[];
  /** The model that gets the next message. */
  readonly value: string;
  /** Off while a reply streams, so the model of a reply does not change under it. */
  readonly disabled: boolean;
  readonly onChoose: (servedName: string) => void;
}

/** The select of the model. The page shows it only when a choice exists. */
export function ModelChoice({ choices, value, disabled, onChoose }: ModelChoiceProps) {
  const t = useT();
  return (
    <Select
      label={t("chat.model.label")}
      hideLabel
      value={value}
      disabled={disabled}
      options={choices.map((instance) => ({ value: instance.served_name, label: instance.model_name }))}
      onChange={(event) => onChoose(event.target.value)}
    />
  );
}
