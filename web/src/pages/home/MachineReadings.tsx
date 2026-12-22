import type { ReactNode } from "react";

import type { Vitals } from "../../api/types.gen";
import { useT } from "../../strings";
import { Disclosure } from "../../ui/Disclosure";
import { Meter } from "../../ui/Meter";
import { Plate, PlateBar } from "../../ui/Plate";
import { Section } from "../../ui/Section";
import { commitCharge, gpuMemory, onLinux, windowsRam, type UsedOfTotal } from "../../vitals/vitalsData";
import { VitalsReadings } from "./VitalsReadings";
import styles from "./MachineReadings.module.css";

/**
 * The memory, from the last vitals sample: one bar for the GPU memory and one
 * for Windows RAM, each with what is in use, and the commit charge against
 * the commit limit. A bar without a reading says so and never shows zero.
 */
function MemoryPlate({ sample }: { readonly sample: Vitals | null }) {
  const t = useT();
  const inUse = t("home.plate.inUse");
  const bar = (reading: UsedOfTotal | null) =>
    reading === null
      ? { limit: null }
      : { limit: reading.total, segments: [{ id: "used", label: inUse, bytes: reading.used }] };
  const commit = commitCharge(sample);
  // Linux gives no commit limit in the modes that do not enforce one. Then
  // there is no bar to draw, and the hint says so.
  const noCommit = sample !== null && onLinux([sample]) && sample.memory.commit_limit_bytes === null;
  return (
    <Section title={t("home.plate.title")}>
      <Plate label={t("home.plate.title")}>
        <PlateBar label={t("home.plate.gpu")} {...bar(gpuMemory(sample))} />
        <PlateBar label={t("home.plate.ram")} {...bar(windowsRam(sample))} />
      </Plate>
      {noCommit ? null : (
        <Meter label={t("home.plate.commit")} value={commit?.used ?? null} max={commit?.total ?? 0} />
      )}
      <p className={styles.hint}>{t(noCommit ? "home.plate.hintNoCommit" : "home.plate.hint")}</p>
    </Section>
  );
}

/**
 * The machine readings, closed until a person opens them: the memory plate
 * and the vitals. The content mounts on the first open, so a closed part reads
 * nothing into the page. The sections inside keep the level of two.
 */
export function MachineReadings({ samples }: { readonly samples: readonly Vitals[] }): ReactNode {
  const t = useT();
  const latest = samples[samples.length - 1] ?? null;
  return (
    <Disclosure variant="inline" label={t("home.machine.title")} lazy>
      <div className={styles.body}>
        <MemoryPlate sample={latest} />
        <Section title={t("home.vitals.title")}>
          <VitalsReadings samples={samples} />
        </Section>
      </div>
    </Disclosure>
  );
}
