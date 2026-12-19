import { useLayoutEffect, useRef } from "react";

import { Badge, Status } from "../../ui/Badge";
import { Button, IconButton } from "../../ui/Button";
import { Checkbox } from "../../ui/Checkbox";
import { contrastPairs, measurePair } from "../../ui/contrast";
import { IconCaution, IconCopy, IconLoad, IconSuccess, IconUndo } from "../../ui/icons";
import { Link } from "../../ui/Link";
import { PilotLight } from "../../ui/PilotLight";
import { Section } from "../../ui/Section";
import { Switch } from "../../ui/Switch";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import tokensCss from "../../ui/tokens.css?raw";
import { colorTokenMap, parseCustomProperties } from "../../ui/tokens";
import styles from "./Gallery.module.css";
import { Group } from "./Specimen";

const colorTokens = colorTokenMap(tokensCss);
const properties = parseCustomProperties(tokensCss);

// What each colour is for. A token without a note still shows in the table.
const colorNotes: Readonly<Record<string, string>> = {
  "--paper": "The page.",
  "--surface": "Cards, tickets, fields and dialogs.",
  "--ink": "Text, the mark, the primary button.",
  "--ink-2": "Secondary text.",
  "--rule": "Hairlines that only divide.",
  "--copper": "The spark, the pilot light, one emphasis per view. Never a status.",
  "--basil": "Good. Always with a word or an icon.",
  "--saffron": "Caution. An icon or an edge, never text.",
  "--beet": "Failure, and actions that remove.",
  "--slate": "Information and links.",
  "--pass": "The steel band of the pass.",
  "--ink-3": "Disabled text and marks.",
  "--rule-strong": "The edge of a control. 3 to 1 on every ground.",
  "--rule-heavy": "The rules that structure a page, and the chosen tab.",
  "--focus": "The focus ring.",
  "--hatch": "The lines of the print fills.",
  "--primary": "The fill of the primary button and of a control that is on.",
  "--primary-hover": "The primary fill under the pointer.",
  "--on-primary": "Text and marks on the primary fill.",
  "--basil-wash": "The ground of a notice or a badge: good.",
  "--saffron-wash": "The ground of a notice or a badge: caution.",
  "--beet-wash": "The ground of a notice or a badge: failure.",
  "--slate-wash": "The ground of a notice or a badge: information.",
  "--hover": "Laid over any ground under the pointer.",
  "--press": "Laid over any ground while pressed, or chosen.",
  "--scrim": "Behind a dialog.",
  "--shadow-color": "The shadow of a raised surface.",
};

function Colours() {
  return (
    <Group
      note="Every colour is one token with two values: Linen and Cast iron. The swatch shows the theme in use."
    >
      <Table caption="Colour tokens">
        <THead>
          <TR>
            <TH>Token</TH>
            <TH>Linen</TH>
            <TH>Cast iron</TH>
            <TH>Use</TH>
          </TR>
        </THead>
        <TBody>
          {[...colorTokens.values()].map((token) => (
            <TR key={token.name}>
              <TH scope="row">
                <span className={styles.tokenName}>
                  <span className={styles.swatch} style={{ background: `var(${token.name})` }} />
                  <code>{token.name}</code>
                </span>
              </TH>
              <TD mono>{token.linen.css}</TD>
              <TD mono>{token.castIron.css}</TD>
              <TD className={styles.wrap}>{colorNotes[token.name] ?? ""}</TD>
            </TR>
          ))}
        </TBody>
      </Table>
    </Group>
  );
}

const fills = [
  ["--fill-hatch", "Reserved memory."],
  ["--fill-cross", "Locked memory."],
  ["--fill-dots", "Memory that another program holds."],
] as const;

function Fills() {
  return (
    <Group title="Print fills" note="Texture comes from print, not from a second colour.">
      <ul className={styles.fills}>
        {fills.map(([name, note]) => (
          <li key={name} className={styles.fill}>
            <span className={styles.fillSwatch} style={{ background: `var(${name})` }} />
            <code>{name}</code>
            <span className={styles.muted}>{note}</span>
          </li>
        ))}
      </ul>
    </Group>
  );
}

function Ratio({ value, min }: { readonly value: number; readonly min: number }) {
  const pass = value >= min;
  return (
    <span className={styles.ratio}>
      {pass ? (
        <IconSuccess size={14} label="Passes" className={styles.ratioPass} />
      ) : (
        <IconCaution size={14} label="Fails" className={styles.ratioFail} />
      )}
      {value.toFixed(2)}
    </span>
  );
}

function Contrast() {
  return (
    <Group
      note="Every pair that is used together, measured from the tokens. Text needs 4.5 to 1. The edge of a control, an icon and the focus ring need 3 to 1. A test fails the build when a pair falls short."
    >
      <Table caption="Contrast of every colour pair, in both themes">
        <THead>
          <TR>
            <TH>In front</TH>
            <TH>Behind</TH>
            <TH>Use</TH>
            <TH numeric>Needs</TH>
            <TH numeric>Linen</TH>
            <TH numeric>Cast iron</TH>
          </TR>
        </THead>
        <TBody>
          {contrastPairs.map((pair) => {
            const key = `${pair.fg} ${pair.bg.join(" ")} ${pair.min}`;
            return (
              <TR key={key}>
                <TD mono>{pair.fg}</TD>
                <TD mono>{pair.bg.join(" over ")}</TD>
                <TD className={styles.wrap}>{pair.use}</TD>
                <TD numeric>{pair.min}</TD>
                <TD numeric>
                  <Ratio value={measurePair(colorTokens, pair, "linen")} min={pair.min} />
                </TD>
                <TD numeric>
                  <Ratio value={measurePair(colorTokens, pair, "cast-iron")} min={pair.min} />
                </TD>
              </TR>
            );
          })}
        </TBody>
      </Table>
    </Group>
  );
}

interface TypeRowProps {
  /** The `font` token of the role. */
  readonly token: string;
  /** When the role is used. */
  readonly use: string;
  readonly children: string;
}

function TypeRow({ token, use, children }: TypeRowProps) {
  const sample = useRef<HTMLParagraphElement>(null);
  const spec = useRef<HTMLSpanElement>(null);

  // The numbers come from the browser, so they are the ones that render.
  useLayoutEffect(() => {
    if (!sample.current || !spec.current) {
      return;
    }
    const style = getComputedStyle(sample.current);
    const face = style.fontFamily.split(",")[0]?.replaceAll('"', "").trim() ?? "";
    const slant = style.fontStyle === "italic" ? " italic" : "";
    spec.current.textContent = `${face} ${style.fontWeight}${slant}, ${style.fontSize} on ${style.lineHeight}`;
  });

  return (
    <div className={styles.typeRow}>
      <div className={styles.typeMeta}>
        <code>{token}</code>
        <span ref={spec} className={styles.muted} />
        <span className={styles.muted}>{use}</span>
      </div>
      <p ref={sample} className={styles.typeSample} style={{ font: `var(${token})` }}>
        {children}
      </p>
    </div>
  );
}

// Each row is a line of text with controls and labels on it. The first child
// of a row draws the hairline at the baseline of the row.
function OnTheLine() {
  return (
    <Group
      title="On the line"
      note="A control or a label beside text sits on the baseline of that text, with an icon or without one. The hairline is the baseline."
    >
      <div className={styles.lines}>
        <div className={styles.line}>
          <span className={styles.lineRule} />
          <span>Beside a sentence</span>
          <Button icon={<IconLoad />}>Load</Button>
          <Button>Download</Button>
          <Button size="small" icon={<IconUndo size={16} />}>
            Undo
          </Button>
          <IconButton label="Copy the path">
            <IconCopy />
          </IconButton>
          <Link href="/models">Open Models</Link>
        </div>
        <div className={styles.line}>
          <span className={styles.lineRule} />
          <span>Beside a sentence</span>
          <Status tone="good">Ready</Status>
          <Status tone="live">Generating</Status>
          <Badge>GGUF</Badge>
          <PilotLight active={false} showLabel />
          <span className={styles.lineData}>19.6 GB</span>
        </div>
        <div className={styles.line}>
          <span className={styles.lineRule} />
          <span>Beside a sentence</span>
          <Switch label="Keep the model loaded" />
          <Checkbox label="Vision" defaultChecked />
        </div>
      </div>
    </Group>
  );
}

function Type() {
  return (
    <>
      <Group
        title="Faces"
        note="Three faces, all shipped in the build. Fraunces speaks: titles, straplines and flavoured lines. Atkinson Hyperlegible Next works: every label, control and sentence. Atkinson Hyperlegible Mono counts: numbers, paths and IDs."
      >
        <div className={styles.faces}>
          <p className={styles.faceDisplay}>
            Fraunces <em>and its italic</em>
          </p>
          <p className={styles.faceText}>
            Atkinson Hyperlegible Next: 0O 1lI rn m 5S 8B, in three weights: regular,{" "}
            <span className={styles.weightMedium}>medium</span>,{" "}
            <span className={styles.weightStrong}>strong</span>
          </p>
          <p className={styles.faceMono}>
            Atkinson Hyperlegible Mono: 0O 1lI 19.6 GB 41.2 tok/s 0123456789
          </p>
        </div>
      </Group>
      <Group title="Scale" note="One token for each role. Use it as the value of `font`.">
        <div className={styles.typeScale}>
          <TypeRow token="--type-grade" use="The letter of the grade card.">
            A
          </TypeRow>
          <TypeRow token="--type-title" use="The page title.">
            Models
          </TypeRow>
          <TypeRow token="--type-number" use="One large figure, with its unit beside it.">
            41.2
          </TypeRow>
          <TypeRow token="--type-strapline" use="The line beside the page title.">
            The pantry
          </TypeRow>
          <TypeRow token="--type-heading" use="The heading of a section.">
            Needs attention
          </TypeRow>
          <TypeRow token="--type-lead" use="One opening sentence.">
            The library of models: families, variants, details and launch.
          </TypeRow>
          <TypeRow token="--type-subheading" use="The heading of a card, a notice or a bar.">
            GPU memory share
          </TypeRow>
          <TypeRow token="--type-label" use="Buttons and tabs.">
            Download
          </TypeRow>
          <TypeRow token="--type-body" use="Sentences.">
            A loaded model appears here with its status and its memory.
          </TypeRow>
          <TypeRow token="--type-aside" use="A flavoured word in a small place.">
            Provisions
          </TypeRow>
          <TypeRow token="--type-small" use="Hints, captions and table cells.">
            One bar for each limit. Hatching marks memory that is reserved or locked.
          </TypeRow>
          <TypeRow token="--type-data" use="Numbers, paths and IDs.">
            sample-chat-12b 19.6 GB 41.2 tok/s
          </TypeRow>
          <TypeRow token="--type-micro" use="Badges and column heads.">
            Context window
          </TypeRow>
        </div>
      </Group>
      <OnTheLine />
    </>
  );
}

function value(name: string): string {
  return properties.get(name) ?? "";
}

const spaces = [1, 2, 3, 4, 5, 6, 7, 8, 9].map((step) => `--space-${step}`);
const radii = ["--radius-control", "--radius-card", "--radius-round"];
const lines = ["--line", "--line-strong", "--line-heavy"];
const motion = ["--duration-fast", "--duration", "--duration-slow", "--ease-out", "--ease-in-out"];
const layout = ["--rail-width", "--pass-height", "--content-max", "--gutter", "--measure"];
const layers = ["--z-sticky", "--z-dropdown", "--z-dialog", "--z-tooltip"];

function TokenValues({ names }: { readonly names: readonly string[] }) {
  return (
    <dl className={styles.values}>
      {names.map((name) => (
        <div key={name} className={styles.valueRow}>
          <dt>
            <code>{name}</code>
          </dt>
          <dd>{value(name)}</dd>
        </div>
      ))}
    </dl>
  );
}

function Measures() {
  return (
    <>
      <Group title="Space" note="A 4-pixel base. Vary the steps: tight inside a group, wide between groups.">
        <ul className={styles.spaces}>
          {spaces.map((name) => (
            <li key={name} className={styles.spaceRow}>
              <code>{name}</code>
              <span className={styles.muted}>{value(name)}</span>
              <span className={styles.spaceBar} style={{ width: `var(${name})` }} />
            </li>
          ))}
        </ul>
      </Group>
      <Group title="Shape">
        <ul className={styles.shapes}>
          {radii.map((name) => (
            <li key={name} className={styles.shape}>
              <span className={styles.radius} style={{ borderRadius: `var(${name})` }} />
              <code>{name}</code>
              <span className={styles.muted}>{value(name)}</span>
            </li>
          ))}
          {lines.map((name) => (
            <li key={name} className={styles.shape}>
              <span className={styles.lineSample} style={{ borderTopWidth: `var(${name})` }} />
              <code>{name}</code>
              <span className={styles.muted}>{value(name)}</span>
            </li>
          ))}
        </ul>
      </Group>
      <div className={styles.columns}>
        <Group title="Motion" note="A change of state takes 120 to 200 ms. Reduced motion sets every duration to zero.">
          <TokenValues names={motion} />
        </Group>
        <Group title="Layout">
          <TokenValues names={layout} />
        </Group>
        <Group title="Layers">
          <TokenValues names={layers} />
        </Group>
      </div>
    </>
  );
}

/** The tokens: colour, contrast, type, space, shape, motion and layout. */
export function Foundations() {
  return (
    <>
      <Section id="colour" title="Colour">
        <Colours />
        <Fills />
      </Section>
      <Section id="contrast" title="Contrast">
        <Contrast />
      </Section>
      <Section id="type" title="Type">
        <Type />
      </Section>
      <Section id="measures" title="Measures">
        <Measures />
      </Section>
    </>
  );
}
