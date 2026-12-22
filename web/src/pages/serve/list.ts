import type { Instance, Model } from "../../api/types.gen";
import type { Translate } from "../../strings";
import { formatAmount, sizeText } from "../../ui/format";
import { canLoad, isActive } from "./fleet";

/** The list shows its filter when it holds more models than this. */
export const FILTER_ABOVE = 8;

/** Returns the active instance of the model, the newest first, or null. */
export function activeInstanceOf(instances: readonly Instance[], model: string): Instance | null {
  return instances.find((instance) => instance.model === model && isActive(instance)) ?? null;
}

/**
 * Returns the models with an active instance first, then the other models,
 * then the drafts and the files of an unknown type. Each part keeps the order
 * of the daemon.
 */
export function orderModels(models: readonly Model[], instances: readonly Instance[]): Model[] {
  const loadable = models.filter(canLoad);
  const active = loadable.filter((model) => activeInstanceOf(instances, model.id) !== null);
  const rest = loadable.filter((model) => activeInstanceOf(instances, model.id) === null);
  return [...active, ...rest, ...models.filter((model) => !canLoad(model))];
}

/** Reports whether the name, the engine or the format holds the text, in any case. An empty text matches every model. */
export function matchesModel(model: Model, text: string): boolean {
  const needle = text.trim().toLowerCase();
  if (needle === "") {
    return true;
  }
  return [model.name, model.engine, model.format].some((value) => value.toLowerCase().includes(needle));
}

/** Returns the short facts of a closed row: engine, format, size and context. It leaves out a fact that is not known. */
export function factParts(t: Translate, model: Model): string[] {
  // A file of an unknown type has no engine, so its engine is left out.
  const parts = [model.engine, model.format.toUpperCase()].filter((part) => part !== "");
  const size = sizeText(t, model.size_bytes);
  if (size !== null) {
    parts.push(size);
  }
  if (model.context_length > 0) {
    parts.push(t("serve.context.tokens", { amount: formatAmount(model.context_length) }));
  }
  return parts;
}
