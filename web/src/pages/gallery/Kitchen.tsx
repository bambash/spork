import { Pass } from "../../shell/Pass";
import { Status } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { GradeCard } from "../../ui/GradeCard";
import { Meter } from "../../ui/Meter";
import { PilotLight } from "../../ui/PilotLight";
import { Plate, PlateBar } from "../../ui/Plate";
import { Section } from "../../ui/Section";
import { Ticket } from "../../ui/Ticket";
import styles from "./Gallery.module.css";
import { Group, Specimen, Specimens } from "./Specimen";

// The components take whole bytes. These two write a sample size in the unit
// that a reader thinks in.
const gb = (amount: number): number => Math.round(amount * 2 ** 30);
const mb = (amount: number): number => Math.round(amount * 2 ** 20);

function Passes() {
  return (
    <>
      <Group
        title="The pass"
        note="The strip at the top of the window that shows what is being served, on every page. Tickets hang on it. The pilot light at its end moves only while tokens are generated."
      >
        <Specimens>
          <Specimen label="Nothing loaded" wide>
            <div className={styles.band}>
              <Pass />
            </div>
          </Specimen>
          <Specimen label="Two models loaded, one generating" wide>
            <div className={styles.band}>
              <Pass generating>
                <Ticket
                  compact
                  number="014"
                  title="sample-chat-12b"
                  status={<Status tone="live">Generating</Status>}
                />
                <Ticket
                  compact
                  number="015"
                  title="sample-code-7b"
                  status={<Status tone="good">Ready</Status>}
                />
              </Pass>
            </div>
          </Specimen>
          <Specimen label="Two models load: one engine reports a value, one does not" wide>
            <div className={styles.band}>
              <Pass>
                <Ticket
                  compact
                  number="016"
                  title="sample-vision-4b"
                  status={<Status tone="waiting">Loading</Status>}
                  progress={0.42}
                />
                <Ticket
                  compact
                  number="017"
                  title="sample-embed-small"
                  status={<Status tone="waiting">Loading</Status>}
                  progress={null}
                />
              </Pass>
            </div>
          </Specimen>
          <Specimen label="A long name is cut. It takes the focus, and a tooltip shows all of it" wide>
            <div className={styles.band}>
              <Pass>
                <Ticket
                  compact
                  number="013"
                  title="sample-chat-30b-with-a-long-name-and-a-longer-variant-q8"
                  status={<Status tone="good">Ready</Status>}
                />
              </Pass>
            </div>
          </Specimen>
        </Specimens>
      </Group>
      <Group title="Pilot light" note="A small copper flame. At rest it is an empty outline. With reduced motion the lit flame stands still.">
        <Specimens>
          <Specimen label="At rest">
            <PilotLight active={false} showLabel />
          </Specimen>
          <Specimen label="Generating">
            <PilotLight active showLabel />
          </Specimen>
          <Specimen label="On the pass">
            <span className={styles.onPass}>
              <PilotLight active={false} />
              <PilotLight active />
            </span>
          </Specimen>
        </Specimens>
      </Group>
    </>
  );
}

function Tickets() {
  return (
    <Group
      title="Ticket"
      note="A real order: a loaded model or a request. A perforated top edge, a number in the data face, a short status. The shape is for orders only. A ticket takes its memory in bytes and shows it in MB or GB. A ticket that loads shows its progress: a thin bar and the percentage, or an empty dashed bar when the engine reports no value."
    >
      <div className={styles.tickets}>
        <Ticket
          number="014"
          time="12 min"
          title="sample-chat-12b"
          detail="sample-engine, GGUF, 32,768 tokens"
          status={<Status tone="live">Generating</Status>}
          bytes={gb(19.6)}
        >
          <Button size="small">Unload</Button>
          <Button size="small" variant="quiet">
            Details
          </Button>
        </Ticket>
        <Ticket
          number="015"
          time="3 min"
          title="sample-code-7b"
          detail="sample-engine, GGUF, 65,536 tokens"
          status={<Status tone="good">Ready</Status>}
          bytes={gb(8.2)}
        >
          <Button size="small">Unload</Button>
          <Button size="small" variant="quiet">
            Details
          </Button>
        </Ticket>
        <Ticket
          number="016"
          time="now"
          title="sample-vision-4b"
          detail="sample-engine, Pack"
          status={<Status tone="waiting">Loading</Status>}
          bytes={gb(3.4)}
          progress={0.42}
        >
          <Button size="small">Stop</Button>
        </Ticket>
        <Ticket
          number="017"
          time="now"
          title="sample-embed-small"
          detail="sample-engine, GGUF"
          status={<Status tone="waiting">Loading</Status>}
          bytes={mb(310)}
          progress={null}
        >
          <Button size="small">Stop</Button>
        </Ticket>
        <Ticket
          number="013"
          time="41 min"
          title="sample-chat-30b-with-a-long-name-q8"
          detail="sample-engine, GGUF"
          status={<Status tone="failure">Failed</Status>}
        >
          <Button size="small">Open the log</Button>
        </Ticket>
      </div>
    </Group>
  );
}

function Plates() {
  return (
    <>
      <Group
        title="The plate"
        note="Memory, as a plate: one bar for each limit, drawn like a ruler. A model has to fit under every bar. Hatching marks reserved memory, cross-hatching locked memory, dots memory that another program holds. The list under each bar says the same thing in words, and names the kind of each fill. Every amount is a count of bytes: the bar shows each one in MB or GB."
      >
        <div className={styles.plates}>
          <Plate label="Memory">
            <PlateBar
              label="GPU memory share"
              limit={gb(64)}
              segments={[
                { id: "chat", label: "sample-chat-12b", bytes: gb(19.6) },
                { id: "code", label: "sample-code-7b", bytes: gb(8.2) },
                { id: "context", label: "Context", bytes: gb(6), fill: "reserved" },
                { id: "other", label: "Desktop and browser", bytes: gb(4.5), fill: "other" },
              ]}
            />
            <PlateBar
              label="Windows RAM"
              limit={gb(32)}
              segments={[
                { id: "system", label: "Windows and programs", bytes: gb(11.2), fill: "other" },
                { id: "locked", label: "Weights of sample-chat-12b", bytes: gb(6.5), fill: "locked" },
                { id: "engine", label: "sample-engine", bytes: gb(2.1) },
                { id: "embed", label: "sample-embed-small", bytes: mb(310) },
              ]}
            />
          </Plate>
        </div>
      </Group>
      <Group
        title="Over the limit, without a reading, and not read yet"
        note="An amount that is missing or cannot be right says so in its row. The sum is then the least the true sum can be, and it says so."
      >
        <div className={styles.plates}>
          <Plate label="Memory, other states">
            <PlateBar
              label="GPU memory share"
              limit={gb(16)}
              segments={[
                { id: "chat", label: "sample-chat-12b", bytes: gb(12.9) },
                { id: "context", label: "Context", bytes: gb(6), fill: "reserved" },
              ]}
            />
            <PlateBar
              label="Windows RAM"
              limit={gb(32)}
              segments={[
                { id: "chat", label: "sample-chat-12b", bytes: gb(12.9) },
                { id: "other", label: "Windows and programs", bytes: null, fill: "other" },
              ]}
            />
            <PlateBar label="Page file" limit={null} />
          </Plate>
        </div>
      </Group>
      <Group
        title="Meter"
        note="One value against one reference. Each number has its unit. Without a unit the two numbers are bytes, and the meter shows each one in MB or GB."
      >
        <div className={styles.meters}>
          <Meter label="Download" value={gb(3.2)} max={gb(8.6)} note="sample-chat-12b" />
          <Meter
            label="Page file"
            value={gb(41)}
            max={gb(48)}
            tone="caution"
            note="Windows is close to the limit of the page file."
          />
          <Meter
            label="Disk"
            value={gb(498)}
            max={gb(512)}
            tone="failure"
            note="A download of 8.6 GB does not fit."
          />
          <Meter label="Cache" value={mb(310)} max={gb(2)} note="A size below 1 GB shows in MB." />
          <Meter label="Power" value={41} max={140} unit="W" note="A value that is not a size names its unit." />
          <Meter
            label="Windows RAM"
            value={null}
            max={gb(32)}
            note="A value that is not read yet shows no number."
          />
        </div>
      </Group>
    </>
  );
}

function Grades() {
  return (
    <Group
      note="The result of the Doctor: a framed card with a large serif letter and the date, like the inspection notice in a restaurant window. The grade is a prompt to look, not a score, so the letter is ink."
    >
      <Specimens>
        <Specimen label="A">
          <GradeCard grade="A" date={new Date(2026, 2, 14)} />
        </Specimen>
        <Specimen label="B">
          <GradeCard grade="B" date={new Date(2026, 2, 14)} />
        </Specimen>
        <Specimen label="C">
          <GradeCard grade="C" date={new Date(2026, 2, 14)} />
        </Specimen>
        <Specimen label="Not run yet">
          <GradeCard grade={null} />
        </Specimen>
      </Specimens>
    </Group>
  );
}

/** The pieces that belong to Spork alone. */
export function Kitchen() {
  return (
    <>
      <Section id="pass" title="The pass and tickets">
        <Passes />
        <Tickets />
      </Section>
      <Section id="plate" title="The plate and meters">
        <Plates />
      </Section>
      <Section id="grade" title="Grade card">
        <Grades />
      </Section>
    </>
  );
}
