import {
  MachineFolderHome,
  MachineFolderModels,
  VitalsPowerAC,
  VitalsPowerBattery,
  type Vitals,
  type VitalsDisk,
} from "../../api/types.gen";
import { useT, type StringKey, type Translate } from "../../strings";
import { EmptyState } from "../../ui/EmptyState";
import { formatAmount, formatPercent, sizeText } from "../../ui/format";
import { Spark } from "../../ui/spark/Spark";
import { sparkRange, sparkTop } from "../../ui/spark/sparkLine";
import { seriesOf, VITALS_MAX_GAP_MS, VITALS_WINDOW_MS } from "../../vitals/vitalsData";
import styles from "./VitalsReadings.module.css";

/** A reading with a history line. */
interface LineReading {
  readonly id: string;
  readonly label: string;
  readonly pick: (sample: Vitals) => number | null;
  /** The text of a value with its unit, or null for a value that cannot be right. */
  readonly show: (value: number) => string | null;
  /** The value at the top of the line. Left out, the line scales to its highest reading. */
  readonly top?: number;
}

function percentText(value: number): string | null {
  return Number.isFinite(value) && value >= 0 ? formatPercent(value / 100) : null;
}

function unitText(t: Translate, unit: StringKey): (value: number) => string | null {
  return (value) =>
    Number.isFinite(value) && value >= 0 ? t("amount.unit", { amount: formatAmount(value), unit: t(unit) }) : null;
}

function diskText(t: Translate, disk: VitalsDisk): string | null {
  const free = sizeText(t, disk.free_bytes);
  const total = sizeText(t, disk.total_bytes);
  return free !== null && total !== null ? t("home.vitals.diskFree", { free, total }) : null;
}

function powerText(t: Translate, power: Vitals["power"]): string | null {
  if (power.source === VitalsPowerAC) {
    return t("home.vitals.powerAc");
  }
  if (power.source === VitalsPowerBattery) {
    const charge = power.battery_percent;
    return charge === null
      ? t("home.vitals.powerBattery")
      : t("home.vitals.powerBatteryCharge", { percent: formatPercent(charge / 100) });
  }
  return null;
}

/** Props of the vitals list. */
export interface VitalsReadingsProps {
  /** The samples of the last ten minutes, oldest first. */
  readonly samples: readonly Vitals[];
}

/**
 * The vitals of the machine: GPU use, temperature and power, and CPU use,
 * each with its last value and a history line of ten minutes; then the free
 * space of each disk and the power source. Each line has its range in words,
 * so a screen reader and a print in greyscale get the same facts. A value
 * without a reading says so and never shows as zero.
 */
export function VitalsReadings({ samples }: VitalsReadingsProps) {
  const t = useT();
  const latest = samples[samples.length - 1];
  if (latest === undefined) {
    return <EmptyState title={t("home.vitals.empty")}>{t("home.vitals.hint")}</EmptyState>;
  }
  const none = t("reading.none");
  const end = Date.parse(latest.at);
  const start = end - VITALS_WINDOW_MS;
  const lines: readonly LineReading[] = [
    {
      id: "gpu-use",
      label: t("home.vitals.gpuUse"),
      pick: (s) => s.gpu.utilization_percent,
      show: percentText,
      top: 100,
    },
    {
      id: "gpu-temperature",
      label: t("home.vitals.gpuTemp"),
      pick: (s) => s.gpu.temperature_celsius,
      show: unitText(t, "unit.celsius"),
    },
    {
      id: "gpu-power",
      label: t("home.vitals.gpuPower"),
      pick: (s) => s.gpu.power_watts,
      show: unitText(t, "unit.watts"),
    },
    {
      id: "cpu-use",
      label: t("home.vitals.cpuUse"),
      pick: (s) => s.cpu_use_percent,
      show: percentText,
      top: 100,
    },
  ];
  // The disk of the home folder is always there. Without a reading it still has its row.
  const disks: readonly VitalsDisk[] =
    latest.disks.length > 0 ? latest.disks : [{ role: MachineFolderHome, free_bytes: null, total_bytes: null }];

  return (
    <dl className={styles.readings}>
      {lines.map((line) => {
        const points = seriesOf(samples, line.pick);
        const range = sparkRange(points);
        const value = line.pick(latest);
        return (
          <div key={line.id} className={styles.row}>
            <dt className={styles.label}>{line.label}</dt>
            <dd className={styles.value}>{(value === null ? null : line.show(value)) ?? none}</dd>
            <dd className={styles.history}>
              <Spark
                points={points}
                start={start}
                end={end}
                top={sparkTop(points, line.top)}
                maxGapMs={VITALS_MAX_GAP_MS}
              />
              <span className={styles.range}>
                {range
                  ? t("home.vitals.range", { low: line.show(range.low) ?? none, high: line.show(range.high) ?? none })
                  : t("home.vitals.noHistory")}
              </span>
            </dd>
          </div>
        );
      })}
      {disks.map((disk) => (
        <div key={disk.role} className={styles.row}>
          <dt className={styles.label}>
            {t(disk.role === MachineFolderModels ? "home.vitals.diskModels" : "home.vitals.diskHome")}
          </dt>
          <dd className={styles.value}>{diskText(t, disk) ?? none}</dd>
        </div>
      ))}
      <div className={styles.row}>
        <dt className={styles.label}>{t("home.vitals.power")}</dt>
        <dd className={styles.value}>{powerText(t, latest.power) ?? none}</dd>
      </div>
    </dl>
  );
}
