import { useState } from "react";

import { ApiError } from "../../api/errors";
import { CodeBusy, type Instance, type Model } from "../../api/types.gen";
import { type Translate, useT } from "../../strings";
import { canLoad, useLoadModel, useModelSettings, type LoadRequest } from "./fleet";
import { refusalAdvice } from "./advice";
import { messageOf } from "./messages";
import type { StartOptions } from "./settings";

/** A load that the daemon refused because another instance runs. */
export function isBusy(error: unknown): boolean {
  return error instanceof ApiError && error.code === CodeBusy;
}

/** The text of a failed load: the advice of a refusal when it holds one, else the message of the daemon. */
function refusalText(t: Translate, error: unknown): string {
  const advice = refusalAdvice(error);
  if (advice === null) {
    return messageOf(t, error);
  }
  return `${advice.cause} ${t("serve.failed.nextStep")} ${advice.next_step}`;
}

/** The rows of a model list that open in place: one row is open at a time, and each load runs from its row. */
export interface ModelRows {
  /** The load of a model. Its mutation is shared by every row of the page. */
  readonly load: ReturnType<typeof useLoadModel>;
  /** The ID of the open row, or null. */
  readonly openId: string | null;
  /** The settings of the open row, or undefined while they are read. */
  readonly modelSettings: ReturnType<typeof useModelSettings>;
  /** The model whose Load runs now. */
  readonly loadingModel: string | null;
  /** The model of a failed load, or null. */
  readonly failedModel: string | null;
  /** The text of the failed load, for people, or null. */
  readonly loadText: string | null;
  /** The title of the failed load, for the page or the row. */
  readonly loadTitle: string;
  /** Opens the row of the model, or closes it when it is open. */
  readonly onToggle: (model: Model) => void;
  /** Opens the row of the model, unless it is open. A load that failed is cleared, as a toggle does. */
  readonly open: (model: Model) => void;
  /** Closes the open row. */
  readonly close: () => void;
  /** Closes the open row when it is the row of the model. */
  readonly closeIf: (modelId: string) => void;
  /**
   * Starts a load of the model. It returns at once while a load runs. The row
   * of the model closes when the load starts; another open row stays open.
   * options is undefined for a load that sends no settings.
   */
  readonly onLoad: (model: Model, options: StartOptions | undefined, onStarted?: (instance: Instance) => void) => void;
}

/**
 * The state of a model list whose rows open in place. Serve and the Models
 * page use it, so both keep the same rules: a model that leaves the list
 * clears the open row, and a load that ends closes only its own row.
 */
export function useModelRows(list: readonly Model[] | undefined): ModelRows {
  const t = useT();
  const load = useLoadModel();
  const [openId, setOpenId] = useState<string | null>(null);
  const [loadingModel, setLoadingModel] = useState<string | null>(null);
  // A draft and a file of an unknown type have no launch settings: their open row reads none.
  const openModel = openId === null ? undefined : list?.find((model) => model.id === openId);
  const modelSettings = useModelSettings(openModel !== undefined && !canLoad(openModel) ? null : openId);

  // A model that leaves the list takes its open row with it, so a model with the same ID does not open by itself.
  // The list is compared while it renders, the way React suggests for a value that depends on a previous one.
  const [seenList, setSeenList] = useState(list);
  if (list !== seenList) {
    setSeenList(list);
    if (openId !== null && list !== undefined && !list.some((model) => model.id === openId)) {
      setOpenId(null);
    }
  }

  const failedModel = load.isError ? (load.variables?.model ?? null) : null;
  // The page and the open row of a model show the same text and title for a failed load.
  // A refusal that carries advice shows its cause and its next step, in the place of the daemon's message.
  const loadText = load.isError ? (isBusy(load.error) ? t("serve.oneAtATime") : refusalText(t, load.error)) : null;
  const loadTitle = load.isError
    ? t(isBusy(load.error) ? "serve.busy.title" : load.variables?.options !== undefined ? "serve.settings.loadFailed" : "serve.failed.load")
    : "";

  const onLoad = (model: Model, options: StartOptions | undefined, onStarted?: (instance: Instance) => void): void => {
    if (load.isPending) {
      return;
    }
    load.reset();
    setLoadingModel(model.id);
    const request: LoadRequest = options === undefined ? { model: model.id } : { model: model.id, options };
    load.mutate(request, {
      onSuccess: (instance) => {
        // Only the row of this load closes: another row that the user opened meanwhile keeps its edits.
        setOpenId((old) => (old === model.id ? null : old));
        onStarted?.(instance);
      },
      onSettled: () => setLoadingModel(null),
    });
  };

  const onToggle = (model: Model): void => {
    // A reset during a load would drop the callbacks of the load.
    if (!load.isPending) {
      load.reset();
    }
    setOpenId((old) => (old === model.id ? null : model.id));
  };

  return {
    load,
    openId,
    modelSettings,
    loadingModel,
    failedModel,
    loadText,
    loadTitle,
    onToggle,
    open: (model) => {
      if (!load.isPending) {
        load.reset();
      }
      setOpenId(model.id);
    },
    close: () => setOpenId(null),
    closeIf: (modelId) => setOpenId((old) => (old === modelId ? null : old)),
    onLoad,
  };
}
