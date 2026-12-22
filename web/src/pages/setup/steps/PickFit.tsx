import {
  type FitListEntry,
  FitLabelFits,
  FitLabelStreams,
  FitLabelTight,
  FitLabelWillNotFit,
  FitUnavailableMachineSettling,
  FitUnavailableNoIdleReading,
} from "../../../api/types.gen";
import { useT } from "../../../strings";
import { Status } from "../../../ui/Badge";
import { labelWord } from "../../serve/fit";
import styles from "../Setup.module.css";

/**
 * The fit line of the primary pick, in the words of the load step. While the
 * read is pending the line says that Spork checks the pick. A pick with no
 * label and no reason shows nothing. The line never blocks the download.
 * A tight pick names the GPU memory in `largerThan` when its download is
 * larger than that memory.
 */
export function PickFit({
  entry,
  checking,
  largerThan,
}: {
  readonly entry: FitListEntry | undefined;
  readonly checking: boolean;
  /** The GPU memory as text, when the download is larger than it. Otherwise null. */
  readonly largerThan: string | null;
}) {
  const t = useT();
  if (entry === undefined) {
    return checking ? <p className={styles.quiet}>{t("setup.model.fit.checking")}</p> : null;
  }
  switch (entry.label) {
    case FitLabelFits:
      return <p className={styles.quiet}>{t("setup.model.fit.fits", { label: labelWord(t, FitLabelFits) })}</p>;
    case FitLabelStreams:
      return <p className={styles.quiet}>{t("setup.model.fit.streams", { label: labelWord(t, FitLabelStreams) })}</p>;
    case FitLabelTight:
      return (
        <>
          <p className={styles.text}>
            <Status tone="caution">{labelWord(t, FitLabelTight)}</Status>
          </p>
          <p className={styles.quiet}>
            {largerThan === null ? t("setup.model.fit.tight") : t("setup.model.fit.tightLarger", { gpu: largerThan })}
          </p>
        </>
      );
    case FitLabelWillNotFit:
      return (
        <>
          <p className={styles.text}>
            <Status tone="failure">{labelWord(t, FitLabelWillNotFit)}</Status>
          </p>
          <p className={styles.quiet}>{t("setup.model.fit.willNotFit")}</p>
        </>
      );
  }
  switch (entry.unavailable) {
    case FitUnavailableMachineSettling:
      return <p className={styles.quiet}>{t("setup.model.fit.settling")}</p>;
    case FitUnavailableNoIdleReading:
      return <p className={styles.quiet}>{t("serve.fit.unavailable.noIdleReading")}</p>;
    default:
      return null;
  }
}
