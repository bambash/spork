import type { SporkUpdate } from "../api/types.gen";
import { useT } from "../strings";
import { Link } from "../ui/Link";
import { releaseLink } from "./sporkRelease";

/** Props of the link to a newer release. */
export interface SporkUpdateLinkProps {
  readonly update: SporkUpdate;
  readonly className?: string | undefined;
}

/**
 * The text of a newer release of Spork, beside the version that runs. It is a
 * link to the release page when the daemon names a safe address, and plain
 * text otherwise.
 */
export function SporkUpdateLink({ update, className }: SporkUpdateLinkProps) {
  const t = useT();
  const text = t("notify.sporkUpdate.title", { version: update.version });
  const href = releaseLink(update.url);
  if (href === null) {
    return <span className={className}>{text}</span>;
  }
  return (
    <Link href={href} external className={className}>
      {text}
    </Link>
  );
}
