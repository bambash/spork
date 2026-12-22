import type { UseQueryResult } from "@tanstack/react-query";

import type { FleetResponse, ModelsResponse } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { EmptyState } from "../../ui/EmptyState";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { isNotAvailable, withoutDrafts } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import styles from "./Chat.module.css";

/** Props of the notes that say why nothing can be sent. */
export interface NoModelProps {
  readonly fleet: UseQueryResult<FleetResponse>;
  /** The models of the machine. It is read only while no model is ready or loads. */
  readonly models: UseQueryResult<ModelsResponse>;
}

/** The models that a message can load, or none while the list is not read. */
function loadableCount(models: UseQueryResult<ModelsResponse>): number {
  return models.data === undefined ? 0 : withoutDrafts(models.data.models).length;
}

/** Why nothing can be sent, as a page: the state of the fleet read, the models of the machine, and the next step. */
export function NoModel({ fleet, models }: NoModelProps) {
  const t = useT();
  if (fleet.isPending) {
    return (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("chat.checking")}
      </p>
    );
  }
  if (fleet.isError && isNotAvailable(fleet.error)) {
    return (
      <Notice kind="info" title={t("serve.notAvailable.title")}>
        {t("serve.notAvailable.body")}
      </Notice>
    );
  }
  if (fleet.isError) {
    return (
      <Notice
        kind="failure"
        title={t("chat.fleetFailed")}
        actions={
          <Button size="small" onClick={() => void fleet.refetch()}>
            {t("action.tryAgain")}
          </Button>
        }
      >
        {messageOf(t, fleet.error)}
      </Notice>
    );
  }
  if (models.isPending) {
    return (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("chat.model.reading")}
      </p>
    );
  }
  if (models.isError) {
    return (
      <EmptyState
        title={t("chat.none.title")}
        action={
          <>
            <Button size="small" onClick={() => void models.refetch()}>
              {t("action.tryAgain")}
            </Button>{" "}
            <Link href="/models">{t("action.openModels")}</Link>
          </>
        }
      >
        {t("chat.none.hint")}
      </EmptyState>
    );
  }
  return (
    <EmptyState title={t("chat.noModels.title")} action={<Link href="/models">{t("action.openModels")}</Link>}>
      {t("chat.noModels.hint")}
    </EmptyState>
  );
}

/**
 * The line above the message box of a conversation that nothing can be sent
 * to. It shows nothing while a read is pending, and nothing while a model of
 * the machine can be chosen: the box then says "Choose a model".
 */
export function NoModelLine({ fleet, models }: NoModelProps) {
  const t = useT();
  if (fleet.isPending) {
    return null;
  }
  let text: string;
  if (fleet.isError) {
    text = isNotAvailable(fleet.error) ? t("serve.notAvailable.title") : t("chat.fleetFailed");
  } else if (models.isPending || loadableCount(models) > 0) {
    return null;
  } else if (models.isError) {
    text = t("chat.none.title");
  } else {
    text = t("chat.noModels.title");
  }
  return (
    <p className={styles.quiet}>
      {text} <Link href="/models">{t("action.openModels")}</Link>
    </p>
  );
}
