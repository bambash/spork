import * as icons from "../../ui/icons";
import type { Icon } from "../../ui/icons";
import { Mark, Wordmark } from "../../ui/Mark";
import { Section } from "../../ui/Section";
import styles from "./Gallery.module.css";
import { Group, Specimen, Specimens } from "./Specimen";

const markSizes = [16, 20, 24, 32, 48, 96];

function Marks() {
  return (
    <>
      <Group
        note="A spork from above, tilted 20 degrees: a spoon bowl with two notches cut into its tip, and a four-point spark off the tip of one tine. The spork is ink. The spark is copper. Up to 24 pixels the small drawing is used: a wider bowl, wider notches and a larger spark."
      >
        <Specimens>
          {markSizes.map((size) => (
            <Specimen key={size} label={`${size} px`}>
              <Mark size={size} />
            </Specimen>
          ))}
          <Specimen label="One colour">
            <Mark size={48} spark="ink" />
          </Specimen>
          <Specimen label="On the pass">
            <span className={styles.onPass}>
              <Mark size={32} />
              <Mark size={16} />
            </span>
          </Specimen>
          <Specimen label="Reversed">
            <span className={styles.onInk}>
              <Mark size={32} spark="ink" />
              <Mark size={16} spark="ink" />
            </span>
          </Specimen>
          <Specimen label="With the name">
            <span className={styles.lockup}>
              <Mark size={40} />
              <Wordmark />
            </span>
          </Specimen>
        </Specimens>
      </Group>
      <Group title="The two drawings, enlarged">
        <Specimens>
          <Specimen label="Small drawing, for 16 to 24 px">
            <span className={styles.enlarged}>
              <Mark size={160} drawing="small" />
            </span>
          </Specimen>
          <Specimen label="Large drawing">
            <span className={styles.enlarged}>
              <Mark size={160} drawing="large" />
            </span>
          </Specimen>
        </Specimens>
      </Group>
    </>
  );
}

// Every export of the icon module is an icon.
const iconList: readonly (readonly [string, Icon])[] = Object.entries(icons).sort(([a], [b]) =>
  a.localeCompare(b),
);

function Icons() {
  return (
    <Group
      note="Drawn for Spork on a 20-pixel grid: one stroke weight, round caps and joins. Each status has its own outline, so it reads without colour."
    >
      <ul className={styles.icons}>
        {iconList.map(([name, IconComponent]) => (
          <li key={name} className={styles.icon}>
            <span className={styles.iconSizes}>
              <IconComponent />
              <IconComponent size={16} />
            </span>
            <code>{name}</code>
          </li>
        ))}
      </ul>
    </Group>
  );
}

/** The mark and the icons. */
export function Brand() {
  return (
    <>
      <Section id="mark" title="Mark">
        <Marks />
      </Section>
      <Section id="icons" title="Icons">
        <Icons />
      </Section>
    </>
  );
}
