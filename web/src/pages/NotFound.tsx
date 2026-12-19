import { useT } from "../strings";
import { EmptyState } from "../ui/EmptyState";
import { Link } from "../ui/Link";

/** The page for an address that matches no route. It is literal: an error never jokes. */
export function NotFound() {
  const t = useT();
  return (
    <EmptyState
      title={t("notfound.body")}
      action={<Link href="/">{t("action.backHome")}</Link>}
    />
  );
}
