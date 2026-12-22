import { useRef, type KeyboardEvent } from "react";

import { InstanceReady, type Instance } from "../../api/types.gen";
import { IconCheck } from "../../ui/icons";
import { loadingInstance, readyInstance } from "../serve/fleet";
import styles from "./ModelChoice.module.css";

/** The model that the person chose in this conversation. */
export interface ChosenModel {
  /** The ID of the model, as Instance.model. */
  readonly id: string;
}

/** What gets the next message. */
export type ChatChoice = { readonly kind: "ready" | "loading"; readonly instance: Instance } | { readonly kind: "none" };

/**
 * The choice of the model that gets the next message. The first rule that
 * holds decides. A load that runs comes first: a loaded model takes no request
 * while another one loads. Then the chosen model, when it is ready. Else the
 * ready model with the name of the last reply, so a reloaded conversation
 * keeps its model. Else the first ready model.
 */
export function chooseTarget(instances: readonly Instance[], chosen: ChosenModel | null, lastModel: string): ChatChoice {
  const loading = loadingInstance(instances);
  if (loading !== null) {
    return { kind: "loading", instance: loading };
  }
  const target = readyTarget(instances, chosen, lastModel);
  return target === null ? { kind: "none" } : { kind: "ready", instance: target };
}

/**
 * The ready model that gets a message when no load runs: the chosen model when
 * it is ready, else the model of the last reply, else the first ready model.
 * The page also names it while a load runs, so the box keeps its name.
 */
export function readyTarget(instances: readonly Instance[], chosen: ChosenModel | null, lastModel: string): Instance | null {
  const ready = instances.filter((instance) => instance.state === InstanceReady);
  const picked = chosen === null ? undefined : ready.find((instance) => instance.model === chosen.id);
  if (picked !== undefined) {
    return picked;
  }
  const same = lastModel === "" ? undefined : ready.find((instance) => instance.model_name === lastModel);
  return same ?? readyInstance(ready);
}

/** One choice of the model list. */
export interface ModelRow {
  /** The served name, which the request names. */
  readonly id: string;
  /** The name that the person reads. */
  readonly name: string;
  /** True for the model that gets the next message. */
  readonly chosen: boolean;
}

/**
 * The rows of the model list: the ready models in the order of the fleet. The
 * row of the target is marked. With no target there are no rows.
 */
export function modelRows(instances: readonly Instance[], target: Instance | null): readonly ModelRow[] {
  if (target === null) {
    return [];
  }
  return instances
    .filter((instance) => instance.state === InstanceReady)
    .map((instance) => ({
      id: instance.served_name,
      name: instance.model_name,
      chosen: instance.served_name === target.served_name,
    }));
}

// The rows of a list, in order.
function rowsOf(list: HTMLElement | null): HTMLButtonElement[] {
  return list === null ? [] : Array.from(list.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]'));
}

/** Props of the model list. */
export interface ModelListProps {
  readonly rows: readonly ModelRow[];
  /** Gets the served name of the row that was chosen. */
  readonly onChoose: (id: string) => void;
}

/**
 * The rows of the model list. The arrows move between the rows, Home and End
 * go to the ends, as in a menu. Escape is handled by the panel.
 */
export function ModelList({ rows, onChoose }: ModelListProps) {
  const list = useRef<HTMLDivElement>(null);

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>): void => {
    const all = rowsOf(list.current);
    const index = all.indexOf(document.activeElement as HTMLButtonElement);
    switch (event.key) {
      case "ArrowDown":
        event.preventDefault();
        all[(index + 1) % all.length]?.focus();
        break;
      case "ArrowUp":
        event.preventDefault();
        all[(index - 1 + all.length) % all.length]?.focus();
        break;
      case "Home":
        event.preventDefault();
        all[0]?.focus();
        break;
      case "End":
        event.preventDefault();
        all[all.length - 1]?.focus();
        break;
    }
  };

  return (
    <div ref={list} role="none" className={styles.list} onKeyDown={onKeyDown}>
      {rows.map((row) => (
        <button
          key={row.id}
          type="button"
          role="menuitemradio"
          aria-checked={row.chosen}
          tabIndex={-1}
          className={styles.row}
          onClick={() => onChoose(row.id)}
        >
          <span className={styles.name}>{row.name}</span>
          {row.chosen ? <IconCheck size={16} /> : null}
        </button>
      ))}
    </div>
  );
}
