import { useT } from "../../strings";
import { formatSpeed } from "./usageData";
import styles from "./ReplySpeed.module.css";

/**
 * A reply speed in tokens per second, or None when there is none. The number
 * and the unit are two boxes that do not break inside, so a narrow tile breaks
 * only between them.
 */
export function ReplySpeed({ speed }: { readonly speed: number | null }) {
  const t = useT();
  if (speed === null) {
    return <>{t("usage.cell.none")}</>;
  }
  return (
    <>
      <span className={styles.amount}>{formatSpeed(speed)}</span> <span className={styles.unit}>{t("unit.tokensPerSecond")}</span>
    </>
  );
}
