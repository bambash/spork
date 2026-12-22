import { useRef, useState } from "react";

import { Badge, Status } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { Dialog } from "../../ui/Dialog";
import { EmptyState } from "../../ui/EmptyState";
import { LeaderList } from "../../ui/LeaderList";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import { Tabs } from "../../ui/Tabs";
import { TextField } from "../../ui/TextField";
import styles from "./Gallery.module.css";
import { Group, Specimen, Specimens } from "./Specimen";

function Labels() {
  return (
    <>
      <Group title="Badge" note="A small label for a kind, a format or a count. The text carries the meaning.">
        <Specimens>
          <Specimen label="Neutral">
            <Badge>GGUF</Badge>
            <Badge>3</Badge>
          </Specimen>
          <Specimen label="Good">
            <Badge tone="good">Fits</Badge>
          </Specimen>
          <Specimen label="Caution">
            <Badge tone="caution">Tight fit</Badge>
          </Specimen>
          <Specimen label="Failure">
            <Badge tone="failure">Too large</Badge>
          </Specimen>
          <Specimen label="Information">
            <Badge tone="info">Update</Badge>
          </Specimen>
        </Specimens>
      </Group>
      <Group
        title="Status label"
        note="An icon with its own outline, and a word. The colour is on the icon only, so the label reads the same in greyscale."
      >
        <Specimens>
          <Specimen label="Good">
            <Status tone="good">Ready</Status>
          </Specimen>
          <Specimen label="Live">
            <Status tone="live">Generating</Status>
          </Specimen>
          <Specimen label="Waiting">
            <Status tone="waiting">Loading</Status>
          </Specimen>
          <Specimen label="Caution">
            <Status tone="caution">Memory is tight</Status>
          </Specimen>
          <Specimen label="Failure">
            <Status tone="failure">Failed</Status>
          </Specimen>
          <Specimen label="Information">
            <Status tone="info">Update available</Status>
          </Specimen>
          <Specimen label="Neutral">
            <Status tone="neutral">Stopped</Status>
          </Specimen>
        </Specimens>
      </Group>
    </>
  );
}

function Surfaces() {
  return (
    <>
      <Group title="Card" note="Cards hold one distinct item. Pages use ruled sections, not card grids. Cards do not nest.">
        <div className={styles.cards}>
          <Card>
            <p>A card without a heading holds one thing.</p>
          </Card>
          <Card title="sample-chat-12b" aside={<Badge>GGUF</Badge>}>
            <LeaderList
              unknownText="Not known yet"
              items={[
                { label: "Size on disk", value: "8.6 GB" },
                { label: "Context window", value: "32,768 tokens" },
                { label: "Last used", value: null },
              ]}
            />
          </Card>
        </div>
      </Group>
      <Group title="Leader list" note="Leader lists show name, dots, and value. Unknown values show a dash.">
        <div className={styles.leaders}>
          <LeaderList
            unknownText="Not known yet"
            items={[
              { label: "Engine", value: "sample-engine 1.4.2" },
              { label: "Format", value: "GGUF" },
              { label: "Speed", value: "41.2 tok/s" },
              { label: "Time to first token", value: "180 ms" },
              { label: "Power", value: null },
            ]}
          />
        </div>
      </Group>
      <Group title="Empty state" note="Empty states give the fact, expected content, and next step. They never invent data. Flavoured titles use serif italic.">
        <Specimens>
          <Specimen label="Literal">
            <EmptyState title="Nothing is loaded." action={<Link href="/models">Open Models</Link>}>
              A loaded model appears here with its status and its memory.
            </EmptyState>
          </Specimen>
          <Specimen label="Flavoured">
            <EmptyState voice title="The pantry is bare">
              No model is on this machine yet.
            </EmptyState>
          </Specimen>
        </Specimens>
      </Group>
    </>
  );
}

interface SampleModel {
  readonly name: string;
  readonly format: string;
  readonly size: string;
  readonly context: string;
  readonly speed: string;
}

const sampleModels: readonly SampleModel[] = [
  { name: "sample-chat-12b", format: "GGUF", size: "8.6", context: "32,768", speed: "41.2" },
  { name: "sample-code-7b", format: "GGUF", size: "5.1", context: "65,536", speed: "63.8" },
  { name: "sample-vision-4b", format: "Pack", size: "3.4", context: "8,192", speed: "88.0" },
  { name: "sample-embed-small", format: "GGUF", size: "0.3", context: "512", speed: "–" },
];

function ModelRows({ current }: { readonly current?: string }) {
  return sampleModels.map((model) => (
    <TR key={model.name} current={model.name === current}>
      <TH scope="row">{model.name}</TH>
      <TD>
        <Badge>{model.format}</Badge>
      </TD>
      <TD numeric>{model.size}</TD>
      <TD numeric>{model.context}</TD>
      <TD numeric>{model.speed}</TD>
    </TR>
  ));
}

function Tables() {
  return (
    <Group
      title="Table"
      note="Dense, with numbers in the data face and tabular figures. The unit is in the column head. A table wider than the page scrolls inside its own box."
    >
      <Table caption="Sample models" showCaption>
        <THead>
          <TR>
            <TH>Model</TH>
            <TH>Format</TH>
            <TH numeric>Size, GB</TH>
            <TH numeric>Context, tokens</TH>
            <TH numeric>Speed, tok/s</TH>
          </TR>
        </THead>
        <TBody>
          <ModelRows current="sample-code-7b" />
        </TBody>
        <TBody data-demo="hover">
          <TR>
            <TH scope="row">A row under the pointer</TH>
            <TD>
              <Badge>GGUF</Badge>
            </TD>
            <TD numeric>12.9</TD>
            <TD numeric>131,072</TD>
            <TD numeric>22.5</TD>
          </TR>
        </TBody>
      </Table>
      <Table caption="Sample downloads" showCaption stack>
        <THead>
          <TR>
            <TH>Model</TH>
            <TH>State</TH>
            <TH>Actions</TH>
          </TR>
        </THead>
        <TBody>
          <TR>
            <TH scope="row">sample-code-7b</TH>
            <TD label="State">
              <Badge>Downloading</Badge>
            </TD>
            <TD label="Actions">
              <Button size="small" variant="quiet" aria-label="Cancel sample-code-7b">
                Cancel
              </Button>
            </TD>
          </TR>
        </TBody>
      </Table>
    </Group>
  );
}

function TabSets() {
  return (
    <Group title="Tabs" note="Views of one thing, one at a time. The arrow keys, Home and End move between tabs.">
      <Tabs
        label="Sample model"
        tabs={[
          {
            id: "details",
            label: "Details",
            content: <p>The first tab is open. Press the arrow keys to move.</p>,
          },
          { id: "recipe", label: "Recipe", content: <p>Model launch settings.</p> },
          { id: "logs", label: "Logs", content: <p>The engine log.</p> },
          { id: "bench", label: "Benchmarks", content: <p>No runs yet.</p>, disabled: true },
        ]}
      />
    </Group>
  );
}

function Notices() {
  const [dismissed, setDismissed] = useState(false);
  return (
    <Group
      title="Notice"
      note="Notices start with the fact. Add the cause and next step. Errors do not joke."
    >
      <div className={styles.notices}>
        <Notice kind="success" title="The download finished.">
          sample-chat-12b is in the library. The file hash matches.
        </Notice>
        <Notice
          kind="caution"
          title="Memory is tight."
          actions={<Button size="small">Open Models</Button>}
        >
          1.2 GB spare. A longer context uses more memory.
        </Notice>
        <Notice
          kind="failure"
          title="The model did not load."
          actions={
            <>
              <Button size="small">Open the log</Button>
              <Button size="small" variant="quiet">
                Copy the command
              </Button>
            </>
          }
        >
          The engine stopped after 4 seconds with exit code 1. The last line of its log names a
          missing file.
        </Notice>
        {dismissed ? (
          <Button size="small" variant="quiet" onClick={() => setDismissed(false)}>
            Show the notice again
          </Button>
        ) : (
          <Notice
            kind="info"
            title="An engine update is ready."
            onDismiss={() => setDismissed(true)}
          >
            Install sample-engine 1.4.3. The running version stays until the next load.
          </Notice>
        )}
      </div>
    </Group>
  );
}

function Dialogs() {
  const [open, setOpen] = useState<"dialog" | "confirm" | null>(null);
  const alias = useRef<HTMLInputElement>(null);
  const keep = useRef<HTMLButtonElement>(null);
  const close = (): void => setOpen(null);
  return (
    <Group
      title="Dialog"
      note="Use a dialog only for a required answer. Focus starts on the first field or safe action. Tab stays inside the dialog. Escape closes it. Focus returns to the opener."
    >
      <Specimens>
        <Specimen label="Dialog">
          <Button onClick={() => setOpen("dialog")}>Rename the model</Button>
        </Specimen>
        <Specimen label="Confirmation">
          <Button variant="destructive" onClick={() => setOpen("confirm")}>
            Remove the model
          </Button>
        </Specimen>
      </Specimens>
      <Dialog
        open={open === "dialog"}
        onClose={close}
        title="Rename the model"
        initialFocus={alias}
        actions={
          <>
            <Button onClick={close}>Cancel</Button>
            <Button variant="primary" onClick={close}>
              Rename
            </Button>
          </>
        }
      >
        <TextField
          ref={alias}
          label="Alias"
          defaultValue="sample-chat"
          hint="Clients ask for the model by this name."
        />
      </Dialog>
      <Dialog
        open={open === "confirm"}
        onClose={close}
        kind="confirm"
        title="Remove sample-chat-12b?"
        initialFocus={keep}
        actions={
          <>
            <Button ref={keep} onClick={close}>
              Keep
            </Button>
            <Button variant="destructive" onClick={close}>
              Remove
            </Button>
          </>
        }
      >
        <p>Delete 8.6 GB from the models folder. Download the model again to restore it.</p>
      </Dialog>
    </Group>
  );
}

/** Labels, surfaces, tables, tabs, notices and dialogs. */
export function Display() {
  return (
    <>
      <Section id="labels" title="Labels">
        <Labels />
      </Section>
      <Section id="surfaces" title="Surfaces and lists">
        <Surfaces />
      </Section>
      <Section id="tables" title="Tables and tabs">
        <Tables />
        <TabSets />
      </Section>
      <Section id="notices" title="Notices and dialogs">
        <Notices />
        <Dialogs />
      </Section>
    </>
  );
}
