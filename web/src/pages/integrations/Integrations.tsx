import { IntegrationNotFound, type Integration } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Disclosure } from "../../ui/Disclosure";
import { EmptyState } from "../../ui/EmptyState";
import { Link } from "../../ui/Link";
import { formatAmount } from "../../ui/format";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { isNotAvailable, readyInstance, useFleet } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import { IntegrationCard } from "./IntegrationCard";
import { useIntegrations } from "./integrationData";
import styles from "./Integrations.module.css";

/** One card of an agent, in its list. */
function Cards({ items, readOnly }: { readonly items: readonly Integration[]; readonly readOnly: boolean }) {
  return (
    <ul className={styles.cards}>
      {items.map((integration) => (
        <li key={integration.id}>
          <IntegrationCard integration={integration} readOnly={readOnly} />
        </li>
      ))}
    </ul>
  );
}

/**
 * The Integrations page: one card for each tool that Spork can point at the
 * gateway. The agents that are on this machine come first. The agents that
 * Spork did not find sit in a closed disclosure with their count. The page
 * holds up without the integrations service.
 */
export function Integrations() {
  const t = useT();
  const list = useIntegrations();
  const fleet = useFleet();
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
  const found = data.integrations.filter((integration) => integration.state !== IntegrationNotFound);
  const notFound = data.integrations.filter((integration) => integration.state === IntegrationNotFound);
  // Shown only once the fleet has answered, so the line never claims a state it does not know.
  const noReady = fleet.data !== undefined && readyInstance(fleet.data.instances) === null;
  return (
    <div className={styles.page}>
      <p>{t("integrations.intro")}</p>
      {data.read_only ? (
        <Notice kind="info" title={t("integrations.readOnly.title")}>
          {t("integrations.readOnly.body")}
        </Notice>
      ) : null}
      {data.gateway_url ? <p className={styles.quiet}>{t("integrations.gateway", { url: data.gateway_url })}</p> : null}
      {noReady ? (
        <p className={styles.quiet}>
          {t("integrations.noModel")} <Link href="/models">{t("action.openModels")}</Link>
        </p>
      ) : null}
      {data.integrations.length === 0 ? <EmptyState title={t("integrations.empty")} /> : null}
      <Cards items={found} readOnly={data.read_only} />
      {notFound.length > 0 ? (
        <Disclosure
          variant="section"
          label={t("integrations.notFound.title", { count: formatAmount(notFound.length) })}
          lazy
        >
          <Cards items={notFound} readOnly={data.read_only} />
        </Disclosure>
      ) : null}
    </div>
  );
}
