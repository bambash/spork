import { useId, useRef, type KeyboardEvent, type ReactNode } from "react";

import { InstanceReady, type Instance, type Model } from "../../api/types.gen";
import { cx } from "../../ui/cx";
import { IconCheck } from "../../ui/icons";
import { canLoad, loadingInstance } from "../serve/fleet";
import styles from "./ModelChoice.module.css";

/** The model that the person chose in this conversation. */
export interface ChosenModel {
  /** The ID of the model, as Model.id. */
  readonly id: string;
  /** The model, when it was not loaded at the choice. A send then loads it. Null for a loaded model. */
  readonly load: Model | null;
}

/** What gets the next message. */
export type ChatChoice =
  | { readonly kind: "ready" | "loading"; readonly instance: Instance }
  | { readonly kind: "load"; readonly model: Model }
  | { readonly kind: "none" };

/**
 * The choice of the model that gets the next message. The first rule that
 * holds decides:
 *
 * 1. A load that runs takes the message: a loaded model takes no request while
 *    another one loads.
 * 2. The chosen model, when it is ready. A chosen model that was not loaded at
 *    its choice starts a load.
 * 3. A ready model: the one with the name of the model of the last message, else the first.
 *    A stored conversation of another model never starts a load by itself.
 * 4. Nothing is ready: the model of the last message, else the newest model that
 *    answered before, else the only loadable model.
 */
export function chooseTarget(
  instances: readonly Instance[],
  chosen: ChosenModel | null,
  lastModel: string,
  models: readonly Model[] | undefined,
): ChatChoice {
  const loading = loadingInstance(instances);
  if (loading !== null) {
    return { kind: "loading", instance: loading };
  }
  const ready = instances.filter((instance) => instance.state === InstanceReady);
  const picked = chosen === null ? undefined : ready.find((instance) => instance.model === chosen.id);
  if (picked !== undefined) {
    return { kind: "ready", instance: picked };
  }
  if (chosen?.load) {
    return { kind: "load", model: chosen.load };
  }
  const target = readyTarget(instances, null, lastModel);
  if (target !== null) {
    return { kind: "ready", instance: target };
  }
  const model = modelToLoad(instances, lastModel, models);
  return model === null ? { kind: "none" } : { kind: "load", model };
}

/**
 * The ready model that gets a message when no load runs: the chosen model when
 * it is ready, else the model of the last message, else the first ready model.
 * The page also names it while a load runs, so the box keeps its name.
 */
export function readyTarget(instances: readonly Instance[], chosen: ChosenModel | null, lastModel: string): Instance | null {
  const ready = instances.filter((instance) => instance.state === InstanceReady);
  const picked = chosen === null ? undefined : ready.find((instance) => instance.model === chosen.id);
  if (picked !== undefined) {
    return picked;
  }
  const same = lastModel === "" ? undefined : ready.find((instance) => instance.model_name === lastModel);
  return same ?? ready[0] ?? null;
}

/**
 * The model that a message loads when nothing is ready: the one whose name is
 * the name of the model of the last message, else the newest model that answered before and
 * is still in the library, else the only loadable model. Null for none.
 */
function modelToLoad(instances: readonly Instance[], lastModel: string, models: readonly Model[] | undefined): Model | null {
  if (models === undefined) {
    return null;
  }
  const loadable = models.filter(canLoad);
  const named = lastModel === "" ? [] : loadable.filter((model) => model.name === lastModel);
  if (named.length === 1) {
    return named[0] ?? null;
  }
  const answered = instances.find(
    (instance) => instance.ready_at !== null && loadable.some((model) => model.id === instance.model),
  );
  if (answered !== undefined) {
    return loadable.find((model) => model.id === answered.model) ?? null;
  }
  return loadable.length === 1 ? (loadable[0] ?? null) : null;
}

/** The name that the box shows for a choice, or null for none. */
export function choiceName(choice: ChatChoice): string | null {
  switch (choice.kind) {
    case "ready":
    case "loading":
      return choice.instance.model_name;
    case "load":
      return choice.model.name;
    default:
      return null;
  }
}

/** One row of the model list. */
export interface ModelRow {
  /** The model ID, as Model.id. */
  readonly id: string;
  /** The name that the person reads. */
  readonly name: string;
  /** True for the model that gets the next message. */
  readonly chosen: boolean;
  /** The badge, or null. */
  readonly badge: string | null;
  /** The facts of the row: the state of a load, the size and the fit label. */
  readonly facts: readonly string[];
  /** Why the row cannot be chosen, or null when it can. */
  readonly blocked: string | null;
  /** True while another load holds the engine. The line of the list says why. */
  readonly locked: boolean;
  /** The model to load when the row is chosen, or null for a model that is loaded or loads. */
  readonly load: Model | null;
}

/** Props of the model list. */
export interface ModelListProps {
  readonly rows: readonly ModelRow[];
  /** The line of the whole list, or null. Each row names it. */
  readonly line: string | null;
  /** Gets the row that was chosen. It is not called for a row that cannot be chosen. */
  readonly onChoose: (row: ModelRow) => void;
  /** What stands between the line and the rows. An item in it takes part in the arrows, as the first item. */
  readonly before?: ReactNode;
  /** The link and the lines of a read that is pending or failed. */
  readonly children?: ReactNode;
}

// The rows of a list, in order: the model rows and the links, as a menu has them.
function itemsOf(list: HTMLElement | null): HTMLElement[] {
  return list === null ? [] : Array.from(list.querySelectorAll<HTMLElement>('[role="menuitemradio"], [role="menuitem"]'));
}

/**
 * The rows of the model list. The arrows move between the rows and the links,
 * Home and End go to the ends, as in a menu. Escape is handled by the panel.
 */
export function ModelList({ rows, line, onChoose, before, children }: ModelListProps) {
  const list = useRef<HTMLDivElement>(null);
  const lineId = useId();

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>): void => {
    const all = itemsOf(list.current);
    const index = all.indexOf(document.activeElement as HTMLElement);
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
      {line === null || line === "" ? null : (
        <p id={lineId} className={styles.line}>
          {line}
        </p>
      )}
      {before}
      {rows.map((row) => (
        <ModelOption key={row.id} row={row} groupLine={line === null || line === "" ? undefined : lineId} onChoose={onChoose} />
      ))}
      {children}
    </div>
  );
}

/** One row of the list. A row that cannot be chosen is announced as off, with its reason, and does nothing when pressed. */
function ModelOption({
  row,
  groupLine,
  onChoose,
}: {
  readonly row: ModelRow;
  readonly groupLine: string | undefined;
  readonly onChoose: (row: ModelRow) => void;
}) {
  const nameId = useId();
  const factsId = useId();
  const reasonId = useId();
  const off = row.blocked !== null;
  const describedBy = [row.facts.length > 0 ? factsId : null, off ? reasonId : null, groupLine ?? null]
    .filter((id): id is string => id !== null)
    .join(" ");
  return (
    <button
      type="button"
      role="menuitemradio"
      aria-checked={row.chosen}
      aria-disabled={off || undefined}
      aria-labelledby={nameId}
      aria-describedby={describedBy === "" ? undefined : describedBy}
      tabIndex={-1}
      className={cx(styles.row, off && styles.off)}
      onClick={() => {
        if (!off) {
          onChoose(row);
        }
      }}
    >
      <span className={styles.head}>
        <span id={nameId} className={styles.name}>
          {row.name}
        </span>
        {row.badge === null ? null : <span className={styles.badge}>{row.badge}</span>}
        {row.chosen ? <IconCheck size={16} /> : null}
      </span>
      {row.facts.length === 0 ? null : (
        <span id={factsId} className={styles.facts}>
          {row.facts.join(" · ")}
        </span>
      )}
      {row.blocked === null ? null : (
        <span id={reasonId} className={styles.reason}>
          {row.blocked}
        </span>
      )}
    </button>
  );
}
