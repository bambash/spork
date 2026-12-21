import { Link } from "wouter";

import { useT, type Translate } from "../strings";
import { formatPercent, sizeText } from "../ui/format";
import { gpuMemory, useCurrentSample, useVitalsHistory, windowsRam, type UsedOfTotal } from "../vitals/vitalsData";
import styles from "./Machine.module.css";

/** Props of the machine readings. */
export interface MachineProps {
  /**
   * "bar" is the group at the end of the pass. "stack" is the group in the
   * menu drawer, one reading on each line.
   */
  readonly layout?: "bar" | "stack";
  /** Runs when the person follows the link, so the drawer can close. */
  readonly onNavigate?: () => void;
}

// The text of an amount in use against its total, as Home words a limit, or
// null when there is no reading.
function memoryText(t: Translate, reading: UsedOfTotal | null): string | null {
  if (reading === null) {
    return null;
  }
  const used = sizeText(t, reading.used);
  const total = sizeText(t, reading.total);
  return used !== null && total !== null ? t("meter.value", { value: used, max: total }) : null;
}

// The text of the GPU use, as Home words it, or null when there is no reading.
function utilizationText(percent: number | null): string | null {
  return percent !== null && Number.isFinite(percent) && percent >= 0 ? formatPercent(percent / 100) : null;
}

/**
 * The machine readings: the GPU memory, the Windows RAM and the GPU use, from
 * the newest current vitals sample. The whole group is one link to Home, where
 * the charts are.
 *
 * The group has no live region. The values change every two seconds, and a
 * screen reader would read each change. The name of the link holds all three
 * readings in words, whatever the layout shows. A reading without a value
 * shows a dash and "no reading" in the name, never zero. A sample that is not
 * current shows no reading at all.
 */
export function Machine({ layout = "bar", onNavigate }: MachineProps) {
  const t = useT();
  const history = useVitalsHistory();
  const current = useCurrentSample(history.samples[history.samples.length - 1] ?? null, history.updatedAt);

  const memory = memoryText(t, gpuMemory(current));
  const ram = memoryText(t, windowsRam(current));
  const gpu = utilizationText(current?.gpu.utilization_percent ?? null);
  const none = memory === null && ram === null && gpu === null;

  const part = (label: string, value: string | null): string =>
    t("machine.part", { label, value: value ?? t("machine.noneWords") });
  const name = none
    ? t("machine.nameNone")
    : t("machine.name", {
        memory: part(t("machine.gpuMemory"), memory),
        ram: part(t("machine.ram"), ram),
        gpu: part(t("machine.gpuUse"), gpu),
      });

  const reading = (key: "memory" | "ram" | "gpu", label: string, value: string | null) => (
    <span key={key} data-reading={key} className={styles.reading}>
      <span className={styles.label}>{label}</span>
      <span className={styles.value}>{value ?? "—"}</span>
    </span>
  );

  const stacked = layout === "stack";
  return (
    <Link
      href="/"
      className={stacked ? `${styles.machine} ${styles.stack}` : `${styles.machine} ${styles.bar}`}
      aria-label={name}
      onClick={onNavigate}
    >
      {/* A visible word for the focus, when no reading shows. The name of the link holds the words. */}
      {stacked ? null : (
        <span className={styles.focusLabel} aria-hidden="true">
          {t("machine.label")}
        </span>
      )}
      <span className={styles.readings}>
        {none ? (
          <span className={styles.none}>{t("machine.none")}</span>
        ) : (
          [
            reading("memory", t("machine.gpuMemory"), memory),
            reading("ram", t("machine.ram"), ram),
            reading("gpu", t("machine.gpuUse"), gpu),
          ]
        )}
      </span>
    </Link>
  );
}
