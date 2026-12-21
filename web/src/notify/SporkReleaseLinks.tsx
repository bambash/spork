import { useT } from "../strings";
import { Link } from "../ui/Link";
import type { ActionProps } from "./kinds";
import { releaseLink } from "./sporkRelease";

/** The link of the notice of a newer release of Spork to its release page. It installs nothing. */
export function SporkReleaseLinks({ entry }: ActionProps) {
  const t = useT();
  const href = releaseLink(entry.params["url"]);
  if (href === null) {
    return null;
  }
  return (
    <Link href={href} external>
      {t("notify.sporkUpdate.release")}
    </Link>
  );
}
