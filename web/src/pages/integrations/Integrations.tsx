import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { EmptyState } from "../../ui/EmptyState";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { isNotAvailable } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import { IntegrationCard } from "./IntegrationCard";
import { useIntegrations } from "./integrationData";
import styles from "./Integrations.module.css";

/**
 * The Integrations page: one card for each tool that Spork can point at the
 * gateway. The page holds up without the integrations service.
 */
export function Integrations() {
  const t = useT();
  const list = useIntegrations();
  if (list.isError && isNotAvailable(list.error)) {
    return (
      <div className={styles.page}>
        <Notice kind="info" title={t("integrations.notAvailable.title")}>
          {t("integrations.notAvailable.body")}
        </Notice>
      </div>
    );
  }
  if (list.isError) {
    return (
      <div className={styles.page}>
        <Notice kind="failure" title={t("integrations.readFailed")}
          actions={<Button size="small" onClick={() => void list.refetch()}>{t("action.tryAgain")}</Button>}>
          {messageOf(t, list.error)}
        </Notice>
      </div>
    );
  }
  const data = list.data;
  if (data === undefined) {
    return (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("integrations.reading")}
      </p>
    );
  }
  return (
    <div className={styles.page}>
      <p>{t("integrations.intro")}</p>
      {data.read_only ? (
        <Notice kind="info" title={t("integrations.readOnly.title")}>
          {t("integrations.readOnly.body")}
        </Notice>
      ) : null}
      {data.gateway_url ? <p className={styles.quiet}>{t("integrations.gateway", { url: data.gateway_url })}</p> : null}
      {data.integrations.length === 0 ? <EmptyState title={t("integrations.empty")} /> : null}
      <ul className={styles.cards}>
        {data.integrations.map((integration) => (
          <li key={integration.id}>
            <IntegrationCard integration={integration} readOnly={data.read_only} />
          </li>
        ))}
      </ul>
    </div>
  );
}
