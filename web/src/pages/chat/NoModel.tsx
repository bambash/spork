import type { UseQueryResult } from "@tanstack/react-query";

import type { FleetResponse } from "../../api/types.gen";
import { useT } from "../../strings";
import { EmptyState } from "../../ui/EmptyState";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { isNotAvailable, loadingInstance } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import { Button } from "../../ui/Button";
import styles from "./Chat.module.css";

/** Props of the notes that say why nothing can be sent. */
export interface NoModelProps {
  readonly fleet: UseQueryResult<FleetResponse>;
}

/** Why nothing can be sent, as a page: the state of the fleet read, and the next step. */
export function NoModel({ fleet }: NoModelProps) {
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
  const instances = fleet.data?.instances ?? [];
  if (loadingInstance(instances)) {
    return (
      <EmptyState title={t("chat.loading.title")} action={<Link href="/models">{t("action.openModels")}</Link>}>
        {t("chat.loading.hint")}
      </EmptyState>
    );
  }
  return (
    <EmptyState title={t("chat.none.title")} action={<Link href="/models">{t("action.openModels")}</Link>}>
      {t("chat.none.hint")}
    </EmptyState>
  );
}

/** The line above the message box of a conversation that nothing can be sent to. It shows nothing while the fleet is read. */
export function NoModelLine({ fleet }: NoModelProps) {
  const t = useT();
  if (fleet.isPending) {
    return null;
  }
  let text: string;
  if (fleet.isError) {
    text = isNotAvailable(fleet.error) ? t("serve.notAvailable.title") : t("chat.fleetFailed");
  } else if (loadingInstance(fleet.data?.instances ?? [])) {
    text = t("chat.loading.title");
  } else {
    text = t("chat.none.title");
  }
  return (
    <p className={styles.quiet}>
      {text} <Link href="/models">{t("action.openModels")}</Link>
    </p>
  );
}
