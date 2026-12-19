import { useT } from "../strings";
import { cx } from "./cx";
import { ICON_GRID, iconStroke } from "./iconStroke";
import styles from "./PilotLight.module.css";

/** Props of the pilot light. */
export interface PilotLightProps {
  /** True while tokens are generated. The flame moves only then. */
  readonly active: boolean;
  /** Shows the state as a word beside the flame. A screen reader always gets it. */
  readonly showLabel?: boolean;
  /** The size of the flame in CSS pixels. */
  readonly size?: number;
  readonly className?: string | undefined;
}

const FLAME =
  "M10 17.5a5.25 5.25 0 0 1-5.25-5.25c0-2.9 2.1-4.2 2.6-6.55 1.3 1.05 1.85 2.1 2.1 3.15 " +
  "1.05-1.85 1.3-4.2.55-6.6 2.9 1.85 5.25 5.5 5.25 10A5.25 5.25 0 0 1 10 17.5Z";

// The hollow core of the lit flame. With the even-odd rule it is a hole, so
// the flame needs no knowledge of the colour behind it.
const CORE =
  "M10 15.75a2.2 2.2 0 0 1-2.2-2.2c0-1.4 1.25-2.05 2.2-3.55.95 1.5 2.2 2.15 2.2 3.55" +
  "a2.2 2.2 0 0 1-2.2 2.2Z";

/**
 * The pilot light (docs/brand.md 3.3): a small copper flame that moves only
 * while tokens are generated. At rest it is an empty outline. The state is
 * the shape and a word, never the colour alone. With reduced motion the lit
 * flame stands still.
 */
export function PilotLight({ active, showLabel = false, size = 18, className }: PilotLightProps) {
  const t = useT();
  const label = t(active ? "pilot.active" : "pilot.idle");
  return (
    <span className={cx(styles.pilot, active && styles.active, className)}>
      <svg
        width={size}
        height={size}
        viewBox={`0 0 ${ICON_GRID} ${ICON_GRID}`}
        className={styles.flame}
        aria-hidden="true"
        focusable="false"
      >
        {active ? (
          <path className={styles.lit} fillRule="evenodd" d={`${FLAME}${CORE}`} />
        ) : (
          <path className={styles.rest} strokeWidth={iconStroke(size)} d={FLAME} />
        )}
      </svg>
      <span className={showLabel ? styles.label : "visually-hidden"}>{label}</span>
    </span>
  );
}
