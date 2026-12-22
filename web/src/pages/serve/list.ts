import type { Instance, Model } from "../../api/types.gen";
import { canLoad, isActive } from "./fleet";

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
