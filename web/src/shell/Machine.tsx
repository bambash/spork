import { Link } from "wouter";

import { useT, type Translate } from "../strings";
import { formatPercent, sizeText } from "../ui/format";
import { gpuMemory, useStale, useVitals, windowsRam, type UsedOfTotal } from "../vitals/vitalsData";
import styles from "./Machine.module.css";

/** Props of the machine readings. */
export interface MachineProps {
  /**
   * True in a narrow window, where the loaded models come first. Only the GPU
   * memory shows, in its short form. The name of the link still holds all three.
   */
  readonly narrow?: boolean;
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
 * The machine readings at the end of the pass: the GPU memory, the Windows
 * RAM and the GPU use, from the newest vitals sample. The whole group is one
 * link to Home, where the charts are.
 *
 * The group has no live region. The values change every two seconds, and a
 * screen reader would read each change. The name of the link holds the
 * readings in words instead. A reading without a value shows a dash and
 * "no reading" in the name, never zero. A sample older than the gap is not a
 * current reading.
 */
export function Machine({ narrow = false }: MachineProps) {
  const t = useT();
  const samples = useVitals();
  const latest = samples[samples.length - 1] ?? null;
  const stale = useStale(latest ? Date.parse(latest.at) : null);
  const current = stale ? null : latest;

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

  const reading = (key: string, label: string, value: string | null) => (
    <span key={key} className={styles.reading}>
      <span className={styles.label}>{label}</span>
      <span className={styles.value}>{value ?? "—"}</span>
    </span>
  );
  const shown = narrow
    ? [reading("memory", t("machine.gpu"), memory)]
    : [
        reading("memory", t("machine.gpuMemory"), memory),
        reading("ram", t("machine.ram"), ram),
        reading("gpu", t("machine.gpuUse"), gpu),
      ];

  return (
    <Link href="/" className={styles.machine} aria-label={name}>
      {none ? <span className={styles.none}>{t("machine.none")}</span> : shown}
    </Link>
  );
}
