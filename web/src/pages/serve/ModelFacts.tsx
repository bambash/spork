import { useState, type FormEvent, type ReactNode } from "react";

import { FactFieldAlias, FactFieldMaxOutputTokens, FactFieldReasoningLevels, type ModelFacts } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Checkbox } from "../../ui/Checkbox";
import { Disclosure } from "../../ui/Disclosure";
import { LeaderList } from "../../ui/LeaderList";
import { Notice } from "../../ui/Notice";
import { Segmented, type SegmentedOption } from "../../ui/Segmented";
import { Spinner } from "../../ui/Spinner";
import { TextField } from "../../ui/TextField";
import {
  REASONING_LEVELS,
  contextText,
  detectedKey,
  factField,
  factsDraft,
  factsRequest,
  levelKey,
  maxOutputHint,
  maxOutputPlaceholder,
  replyIsDefaultOverOwner,
  replyText,
  toggleLevel,
  type Choice,
  type FactsDraft,
} from "./facts";
import { useClearModelFacts, useModelFacts, useSaveModelFacts } from "./fleet";
import styles from "./SettingsPanel.module.css";

/** Props of the facts panel. */
export interface ModelFactsPanelProps {
  /** The ID of the model. */
  readonly model: string;
  /** Returns the text of an error, for people. */
  readonly describeError: (error: unknown) => string;
}

interface FactsFormProps {
  readonly facts: ModelFacts;
  readonly describeError: (error: unknown) => string;
}

/** What the form says after a save or a clear. */
type Outcome = "saved" | "cleared" | null;

// The form. It starts from what the owner set, once. Save replaces what the
// owner set and Clear removes it; neither changes a launch setting.
function FactsForm({ facts, describeError }: FactsFormProps) {
  const t = useT();
  const save = useSaveModelFacts();
  const clear = useClearModelFacts();
  const [draft, setDraft] = useState<FactsDraft>(() => factsDraft(facts));
  const [notNumber, setNotNumber] = useState(false);
  const [outcome, setOutcome] = useState<Outcome>(null);

  const change = (next: Partial<FactsDraft>): void => {
    // A refusal of the last save belongs to the old values: it leaves with the edit.
    if (save.isError) {
      save.reset();
    }
    setOutcome(null);
    setDraft((old) => ({ ...old, ...next }));
  };

  const onSave = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (save.isPending) {
      return;
    }
    const request = factsRequest(draft);
    setNotNumber(request === null);
    if (request === null) {
      return;
    }
    clear.reset();
    setOutcome(null);
    save.mutate({ model: facts.model, facts: request }, { onSuccess: () => setOutcome("saved") });
  };

  const onClear = (): void => {
    if (clear.isPending) {
      return;
    }
    save.reset();
    setOutcome(null);
    clear.mutate(facts.model, {
      onSuccess: (answer) => {
        setDraft(factsDraft(answer));
        setNotNumber(false);
        setOutcome("cleared");
      },
    });
  };

  const field = save.isError ? factField(save.error) : null;
  const atField = field === FactFieldAlias || field === FactFieldMaxOutputTokens || field === FactFieldReasoningLevels;
  // The refusal of a short name is the sentence of the API, which names the model that has the name.
  const aliasError = field === FactFieldAlias ? describeError(save.error) : undefined;
  let maxError: string | undefined;
  if (notNumber) {
    maxError = t("serve.facts.notANumber");
  } else if (field === FactFieldMaxOutputTokens) {
    maxError = describeError(save.error);
  }
  const levelsError = field === FactFieldReasoningLevels ? describeError(save.error) : undefined;
  const failed: unknown = save.isError && !atField ? save.error : clear.isError ? clear.error : null;
  const { owner } = facts;
  const hasOwner =
    (owner.alias ?? "") !== "" ||
    owner.max_output_tokens !== null ||
    owner.vision !== null ||
    owner.reasoning !== null ||
    owner.reasoning_levels.length > 0;
  const choices = (detected: boolean | null): SegmentedOption<Choice>[] => [
    { value: "detected", label: t(detectedKey(detected)) },
    { value: "yes", label: t("serve.facts.yes") },
    { value: "no", label: t("serve.facts.no") },
  ];

  return (
    <form className={styles.form} onSubmit={onSave} noValidate>
      <LeaderList
        items={[
          { label: t("serve.facts.context"), value: contextText(t, facts) },
          { label: t("serve.facts.reply"), value: replyText(t, facts) },
        ]}
        unknownText={t("reading.none")}
      />
      <TextField
        label={t("serve.facts.alias")}
        hint={t("serve.facts.alias.hint")}
        error={aliasError}
        mono
        autoCapitalize="none"
        autoComplete="off"
        spellCheck={false}
        value={draft.alias}
        onChange={(event) => change({ alias: event.currentTarget.value })}
      />
      <TextField
        label={t("serve.facts.maxOutput")}
        hint={maxOutputHint(t, facts)}
        error={maxError}
        mono
        inputMode="numeric"
        suffix={t("serve.facts.tokens")}
        placeholder={maxOutputPlaceholder(facts)}
        value={draft.maxOutput}
        onChange={(event) => change({ maxOutput: event.currentTarget.value })}
      />
      {replyIsDefaultOverOwner(facts) ? <p className={styles.quiet}>{t("serve.facts.replyDefaultNote")}</p> : null}
      <Segmented<Choice>
        label={t("serve.facts.vision")}
        options={choices(facts.vision_detected)}
        value={draft.vision}
        onChange={(vision) => change({ vision })}
      />
      <Segmented<Choice>
        label={t("serve.facts.reasoning")}
        options={choices(null)}
        value={draft.reasoning}
        // Levels go only with Reasons set to Yes: switching it away drops them.
        onChange={(reasoning) => change({ reasoning, levels: reasoning === "yes" ? draft.levels : [] })}
      />
      {draft.reasoning === "yes" ? (
        <fieldset className={styles.group}>
          <legend className={styles.legend}>{t("serve.facts.levels")}</legend>
          <p className={styles.quiet}>{t("serve.facts.levels.hint")}</p>
          {REASONING_LEVELS.map((level) => (
            <Checkbox
              key={level}
              label={t(levelKey(level))}
              checked={draft.levels.includes(level)}
              onChange={(event) => change({ levels: toggleLevel(draft.levels, level, event.currentTarget.checked) })}
            />
          ))}
          {levelsError !== undefined ? <Notice kind="failure" live title={levelsError} /> : null}
        </fieldset>
      ) : null}
      {outcome === "saved" ? <Notice kind="success" live title={t("serve.facts.saved")} /> : null}
      {outcome === "cleared" ? <Notice kind="success" live title={t("serve.facts.cleared")} /> : null}
      {failed !== null ? (
        <Notice kind="failure" live title={t("serve.facts.saveFailed")}>
          {describeError(failed)}
        </Notice>
      ) : null}
      <div className={styles.actions}>
        {hasOwner ? (
          <Button variant="quiet" busy={clear.isPending} disabled={save.isPending} onClick={onClear}>
            {t("serve.facts.clear")}
          </Button>
        ) : null}
        <Button type="submit" busy={save.isPending} disabled={clear.isPending}>
          {t("serve.facts.save")}
        </Button>
      </div>
    </form>
  );
}

/**
 * What the model list of the gateway tells clients about one model: the
 * context that a request gets, with where it comes from, and the longest
 * reply, images and reasoning, which the owner sets or leaves to what Spork
 * detects. It saves and clears them, and changes no launch setting.
 */
export function ModelFactsPanel({ model, describeError }: ModelFactsPanelProps) {
  const t = useT();
  // The query runs at the first open only: a closed section sends no request.
  return (
    <Disclosure label={t("serve.facts.title")} description={t("serve.facts.intro")} lazy>
      <ModelFactsBody model={model} describeError={describeError} />
    </Disclosure>
  );
}

// The facts of one model, read when the section first opens.
function ModelFactsBody({ model, describeError }: ModelFactsPanelProps) {
  const t = useT();
  const query = useModelFacts(model);
  let body: ReactNode;
  if (query.isError) {
    body = (
      <Notice kind="failure" title={t("serve.facts.failed")}>
        {describeError(query.error)}
      </Notice>
    );
  } else if (query.data === undefined) {
    body = (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("serve.facts.reading")}
      </p>
    );
  } else {
    body = <FactsForm key={query.data.model} facts={query.data} describeError={describeError} />;
  }
  return <div className={styles.plan}>{body}</div>;
}
