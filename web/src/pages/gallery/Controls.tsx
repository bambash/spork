import { useState } from "react";

import { Button, IconButton, type ButtonVariant } from "../../ui/Button";
import { Checkbox } from "../../ui/Checkbox";
import { Disclosure } from "../../ui/Disclosure";
import { IconCopy, IconDownload, IconLoad, IconMore, IconUndo } from "../../ui/icons";
import { Link } from "../../ui/Link";
import { Section } from "../../ui/Section";
import { Segmented } from "../../ui/Segmented";
import { Select } from "../../ui/Select";
import { Spinner } from "../../ui/Spinner";
import { Switch } from "../../ui/Switch";
import { TextField } from "../../ui/TextField";
import { Tooltip } from "../../ui/Tooltip";
import { Group, Matrix, Specimen, Specimens, controlStates, type MatrixRow } from "./Specimen";

const buttonLabels: Readonly<Record<ButtonVariant, string>> = {
  primary: "Load",
  plain: "Download",
  quiet: "Details",
  destructive: "Remove",
};

const buttonNotes: Readonly<Record<ButtonVariant, string>> = {
  primary: "Primary",
  plain: "Plain",
  quiet: "Quiet",
  destructive: "Destructive",
};

const buttonRows: readonly MatrixRow[] = (
  ["primary", "plain", "quiet", "destructive"] as const
).map((variant) => ({
  label: buttonNotes[variant],
  render: (state) => (
    <Button variant={variant} disabled={state === "disabled"} busy={state === "busy"}>
      {buttonLabels[variant]}
    </Button>
  ),
}));

function Buttons() {
  return (
    <>
      <Group
        title="Button"
        note="Use a literal verb for each label. Keep one primary button per view. Use ink for it and reserve copper for emphasis."
      >
        <Matrix
          caption="Buttons: every variant in every state"
          columns={[...controlStates, { id: "busy", label: "Busy" }]}
          rows={buttonRows}
        />
      </Group>
      <Group title="Sizes and icons">
        <Specimens>
          <Specimen label="Small">
            <Button size="small" variant="primary">
              Load
            </Button>
            <Button size="small">Download</Button>
            <Button size="small" variant="quiet">
              Details
            </Button>
            <Button size="small" variant="destructive">
              Remove
            </Button>
          </Specimen>
          <Specimen label="With an icon">
            <Button variant="primary" icon={<IconLoad />}>
              Load
            </Button>
            <Button icon={<IconDownload />}>Download</Button>
            <Button variant="quiet" icon={<IconUndo />}>
              Undo
            </Button>
          </Specimen>
          <Specimen label="Icon only, named by a tooltip">
            <IconButton label="Copy the path">
              <IconCopy />
            </IconButton>
            <IconButton label="More actions" variant="quiet">
              <IconMore />
            </IconButton>
            <IconButton label="Copy the path" size="small">
              <IconCopy size={16} />
            </IconButton>
          </Specimen>
          <Specimen label="Spinner">
            <Spinner label="Working" />
          </Specimen>
        </Specimens>
      </Group>
      <Group title="Link" note="A link is underlined, so it never depends on colour alone.">
        <Specimens>
          <Specimen label="Rest">
            <Link href="/models">Open Models</Link>
          </Specimen>
          <Specimen label="Hover" demo="hover">
            <Link href="/models">Open Models</Link>
          </Specimen>
          <Specimen label="Focus" demo="focus">
            <Link href="/models">Open Models</Link>
          </Specimen>
          <Specimen label="Active" demo="active">
            <Link href="/models">Open Models</Link>
          </Specimen>
          <Specimen label="External">
            <Link href="https://example.com/model-card" external>
              Model card
            </Link>
          </Specimen>
        </Specimens>
      </Group>
      <Group title="Tooltip" note="A few words on hover and on focus. Escape hides it. It never holds the only copy of a fact.">
        <Specimens>
          <Specimen label="Hover or focus the button">
            <Tooltip text="Copy the model start command">
              <Button icon={<IconCopy />}>Copy the command</Button>
            </Tooltip>
          </Specimen>
        </Specimens>
      </Group>
    </>
  );
}

const quantOptions = [
  { value: "q4", label: "Q4_K_M, 7.4 GB" },
  { value: "q5", label: "Q5_K_M, 8.6 GB" },
  { value: "q8", label: "Q8_0, 12.9 GB" },
];

// One option that the user cannot pick. The select itself stays in use.
const quantOptionsOneOff = quantOptions.map((option) =>
  option.value === "q8" ? { ...option, disabled: true } : option,
);

function Fields() {
  return (
    <>
      <Group title="Text field" note="Every field has a label. The placeholder is an example, never the label.">
        <Specimens>
          <Specimen label="Rest" field>
            <TextField label="Alias" placeholder="sample-chat" />
          </Specimen>
          <Specimen label="Filled, with a hint" field>
            <TextField
              label="Alias"
              defaultValue="sample-chat"
              hint="Clients ask for the model by this name."
            />
          </Specimen>
          <Specimen label="Hover" demo="hover" field>
            <TextField label="Alias" defaultValue="sample-chat" />
          </Specimen>
          <Specimen label="Focus" demo="focus" field>
            <TextField label="Alias" defaultValue="sample-chat" />
          </Specimen>
          <Specimen label="Invalid" field>
            <TextField
              label="Port"
              mono
              defaultValue="80000"
              error="Enter a port from 1024 to 65535."
            />
          </Specimen>
          <Specimen label="Disabled" field>
            <TextField label="Alias" defaultValue="sample-chat" disabled />
          </Specimen>
          <Specimen label="Read only" field>
            <TextField label="Folder" mono defaultValue="models/sample-chat-12b" readOnly />
          </Specimen>
          <Specimen label="Data, with a unit" field>
            <TextField label="Context window" mono defaultValue="32768" suffix="tokens" />
          </Specimen>
        </Specimens>
      </Group>
      <Group title="Select" note="The system's own select: the list, the keyboard and the screen reader behave as the user expects.">
        <Specimens>
          <Specimen label="Rest" field>
            <Select label="Variant" options={quantOptions} defaultValue="q5" />
          </Specimen>
          <Specimen label="Hover" demo="hover" field>
            <Select label="Variant" options={quantOptions} defaultValue="q5" />
          </Specimen>
          <Specimen label="Focus" demo="focus" field>
            <Select label="Variant" options={quantOptions} defaultValue="q5" />
          </Specimen>
          <Specimen label="Invalid" field>
            <Select
              label="Variant"
              options={quantOptions}
              defaultValue="q8"
              error="Variant exceeds the GPU memory share."
            />
          </Specimen>
          <Specimen label="One option disabled" field>
            <Select label="Variant" options={quantOptionsOneOff} defaultValue="q5" />
          </Specimen>
          <Specimen label="Disabled" field>
            <Select label="Variant" options={quantOptions} defaultValue="q5" disabled />
          </Specimen>
        </Specimens>
      </Group>
    </>
  );
}

type Density = "comfortable" | "compact" | "dense";

const densityOptions: readonly { value: Density; label: string }[] = [
  { value: "comfortable", label: "Comfortable" },
  { value: "compact", label: "Compact" },
  { value: "dense", label: "Dense" },
];

function SegmentedDemo({
  size,
  disabled,
}: {
  readonly size?: "medium" | "small";
  readonly disabled?: boolean;
}) {
  const [density, setDensity] = useState<Density>("compact");
  return (
    <Segmented
      label="Rows"
      options={densityOptions}
      value={density}
      onChange={setDensity}
      size={size ?? "medium"}
      disabled={disabled ?? false}
    />
  );
}

function Choices() {
  return (
    <>
      <Group title="Switch" note="A setting that takes effect at once. The thumb moves, so the state never depends on colour alone.">
        <Specimens>
          <Specimen label="Off">
            <Switch label="Keep the model loaded" />
          </Specimen>
          <Specimen label="On">
            <Switch label="Keep the model loaded" defaultChecked />
          </Specimen>
          <Specimen label="Hover" demo="hover">
            <Switch label="Keep the model loaded" />
            <Switch label="Keep the model loaded" defaultChecked />
          </Specimen>
          <Specimen label="Focus" demo="focus">
            <Switch label="Keep the model loaded" defaultChecked />
          </Specimen>
          <Specimen label="Disabled">
            <Switch label="Keep the model loaded" disabled />
            <Switch label="Keep the model loaded" disabled defaultChecked />
          </Specimen>
          <Specimen label="With a hint">
            <Switch
              label="Plain speech"
              hint="Shows the literal twin of every flavoured line."
              defaultChecked
            />
          </Specimen>
        </Specimens>
      </Group>
      <Group title="Checkbox">
        <Specimens>
          <Specimen label="Off">
            <Checkbox label="Vision" />
          </Specimen>
          <Specimen label="On">
            <Checkbox label="Vision" defaultChecked />
          </Specimen>
          <Specimen label="Mixed">
            <Checkbox label="All variants" indeterminate />
          </Specimen>
          <Specimen label="Hover" demo="hover">
            <Checkbox label="Vision" />
            <Checkbox label="Vision" defaultChecked />
          </Specimen>
          <Specimen label="Focus" demo="focus">
            <Checkbox label="Vision" defaultChecked />
          </Specimen>
          <Specimen label="Disabled">
            <Checkbox label="Vision" disabled />
            <Checkbox label="Vision" disabled defaultChecked />
          </Specimen>
          <Specimen label="With a hint">
            <Checkbox label="Pin" hint="A pinned model is never unloaded to make room." />
          </Specimen>
        </Specimens>
      </Group>
      <Group title="Segmented choice" note="One of two to four options that are all in sight. The arrow keys move the choice.">
        <Specimens>
          <Specimen label="Rest">
            <SegmentedDemo />
          </Specimen>
          <Specimen label="Small">
            <SegmentedDemo size="small" />
          </Specimen>
          <Specimen label="Hover" demo="hover">
            <SegmentedDemo />
          </Specimen>
          <Specimen label="Focus" demo="focus">
            <SegmentedDemo />
          </Specimen>
          <Specimen label="Disabled">
            <SegmentedDemo disabled />
          </Specimen>
        </Specimens>
      </Group>
    </>
  );
}

/** The controls: buttons, links, fields and choices. */
function Disclosures() {
  return (
    <Group title="Disclosure" note="A section that a person opens. A problem inside opens it, and the button counts it.">
      <Specimens>
        <Specimen label="Closed">
          <Disclosure label="Advanced settings" description="Every engine setting, one step away.">
            <p>The settings sit here.</p>
          </Disclosure>
        </Specimen>
        <Specimen label="Open">
          <Disclosure label="Advanced settings" defaultOpen>
            <p>The settings sit here.</p>
          </Disclosure>
        </Specimen>
        <Specimen label="With a problem">
          <Disclosure label="Advanced settings" problems={1}>
            <p>The setting that the engine refused sits here.</p>
          </Disclosure>
        </Specimen>
      </Specimens>
    </Group>
  );
}

export function Controls() {
  return (
    <>
      <Section id="buttons" title="Buttons and links">
        <Buttons />
      </Section>
      <Section id="disclosure" title="Disclosure">
        <Disclosures />
      </Section>
      <Section id="fields" title="Fields">
        <Fields />
      </Section>
      <Section id="choices" title="Choices">
        <Choices />
      </Section>
    </>
  );
}
