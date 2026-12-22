import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type FormEvent,
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
} from "react";

import { useT } from "../../strings";
import { Button, IconButton } from "../../ui/Button";
import { IconChevronDown, IconFailure, IconModel, IconSend, IconSettings, IconStop } from "../../ui/icons";
import { Switch } from "../../ui/Switch";
import { TextArea } from "../../ui/TextArea";
import type { ConversationSettings } from "../../api/types.gen";
import { BoxPanel } from "./BoxPanel";
import { draftOf, readDraft, type SettingsDraft, type SettingsProblems } from "./chatSettings";
import type { ModelRow } from "./ModelChoice";
import { SettingsPanel } from "./SettingsPanel";
import styles from "./MessageBox.module.css";

/** Props of the message box. */
export interface MessageBoxProps {
  readonly inputRef: RefObject<HTMLTextAreaElement | null>;
  /** The text of the box. It belongs to the page, not to the conversation. */
  readonly draft: string;
  readonly onDraftChange: (draft: string) => void;
  /** False when the box cannot send: no model is ready, or the page cannot write. */
  readonly canSend: boolean;
  readonly streaming: boolean;
  /** True while a message waits for its model. The text is then read-only, and Stop ends the wait. */
  readonly waiting: boolean;
  /** True while a question covers the box. The time of the guard on Stop starts when it closes. */
  readonly asking: boolean;
  /** Sends the draft. Enter and the send button call it. */
  readonly onSubmit: () => void;
  readonly onStop: () => void;
  /** Draws the model list in the panel. The page mounts it only while the panel is open, and gives it the choice. */
  readonly picker: (onChoose: (row: ModelRow) => void) => ReactNode;
  /**
   * The model that gets the next message, named on the button. A null name shows the button that asks for a
   * choice. True in `loading` while a load is that model: the button then shows the name and is off.
   */
  readonly named: { readonly name: string | null; readonly loading: boolean };
  /** The ID of the line above the box. A waiting box describes itself by it. */
  readonly lineId: string;
  readonly onChooseModel: (row: ModelRow) => void;
  /** The settings of the conversation, as the daemon holds them. */
  readonly settings: ConversationSettings;
  /** Gets the settings when the panel closes with values that read. */
  readonly onSettings: (settings: ConversationSettings) => void;
  /** True when the chosen model can answer without thinking. The switch shows only then. */
  readonly thinkingSwitch: boolean;
  /** True while the box holds the last message for a change. */
  readonly editing: boolean;
  /** Ends the edit and leaves the message as it was. */
  readonly onCancelEdit: () => void;
}

/**
 * The time in milliseconds after a Stop in which a pointer click on Send does nothing. The second click of a
 * double click lands on the button that the first click turned into Send. A desktop double click is about
 * 500 ms, so a later click is a click of its own.
 */
export const STOP_DOUBLE_CLICK_MS = 500;

/**
 * The time in milliseconds after a send in which the second press of a fast pair does nothing on Stop: the second
 * click of a double click, or a second Enter or Space on the button. A single pointer press still stops. It is the
 * time of a double click on Send, the same value as the Cancel of the Models page.
 */
export const STOP_AFTER_SEND_MS = 500;

// The panel that is open above the box. One at a time.
type OpenPanel = "model" | "settings" | null;

// The text of the fields that do not read. The other fields are left out, so they follow the settings.
function badText(draft: SettingsDraft, problems: SettingsProblems): Partial<SettingsDraft> | null {
  const kept: Partial<SettingsDraft> = {
    ...(problems.instructions ? { instructions: draft.instructions } : {}),
    ...(problems.temperature ? { temperature: draft.temperature } : {}),
    ...(problems.maxTokens ? { maxTokens: draft.maxTokens } : {}),
  };
  return Object.keys(kept).length > 0 ? kept : null;
}

/**
 * The list of the panel. The page draws it with the choice it is given. A component, so the choice is a
 * prop, and the box's render calls no function that reads its refs.
 */
function PanelList({
  draw,
  onChoose,
}: {
  readonly draw: (onChoose: (row: ModelRow) => void) => ReactNode;
  readonly onChoose: (row: ModelRow) => void;
}) {
  return <>{draw(onChoose)}</>;
}

/**
 * The message box: the text, and a row under it with the settings, the model
 * and the send button. A panel opens above the box, so the box keeps its place
 * at the bottom of the window.
 */
export function MessageBox({
  inputRef,
  draft,
  onDraftChange,
  canSend,
  streaming,
  waiting,
  asking,
  onSubmit,
  onStop,
  picker,
  named,
  lineId,
  onChooseModel,
  settings,
  onSettings,
  thinkingSwitch,
  editing,
  onCancelEdit,
}: MessageBoxProps) {
  const t = useT();
  const hintId = useId();
  const thinkingHintId = useId();
  const panelId = useId();
  const settingsId = useId();
  const modelButton = useRef<HTMLButtonElement>(null);
  const settingsButton = useRef<HTMLButtonElement>(null);
  // When the last Stop was pressed, from Date.now(), or null. A Send click soon after it may be a double click.
  const stoppedAt = useRef<number | null>(null);
  // When the button became Stop, or when the question over it closed, from Date.now(), or null.
  const sentAt = useRef<number | null>(null);
  const [open, setOpen] = useState<OpenPanel>(null);
  // The text that the panel keeps: all fields while it is open, and after a close only the fields that
  // do not read. Every other field shows the settings of the conversation, which can change elsewhere.
  const [edit, setEdit] = useState<Partial<SettingsDraft> | null>(null);
  // A reply that runs and a message that waits both keep the box in place: Stop is shown, and nothing can change.
  const busy = streaming || waiting;
  // The second press of a fast pair lands on Stop: after a press on Send, and after the button of a question.
  useLayoutEffect(() => {
    if (busy && !asking) {
      sentAt.current = Date.now();
    }
  }, [busy, asking]);
  const base = draftOf(settings);
  const shown: SettingsDraft = {
    instructions: edit?.instructions ?? base.instructions,
    temperature: edit?.temperature ?? base.temperature,
    maxTokens: edit?.maxTokens ?? base.maxTokens,
  };
  const { problems } = readDraft(shown, settings);
  const problem = Object.keys(problems).length > 0;

  // The list closes when a reply starts, or while a load runs: the button is then off. The focus goes to the
  // box then, because the button of the model has no focus while it is off.
  const listEnds = open === "model" && (busy || named.loading);
  if (listEnds) {
    setOpen(null);
  }
  // The list was open at the last commit and a load or a reply has now taken its button: the focus goes to the box.
  const listWasOpen = useRef(false);
  useEffect(() => {
    if (listWasOpen.current && (busy || named.loading)) {
      inputRef.current?.focus({ preventScroll: true });
    }
    listWasOpen.current = open === "model";
  });

  // Closes the list. The button gets the focus when the person asked for it, such as with Escape.
  const closeModels = useCallback((returnFocus: boolean): void => {
    setOpen(null);
    if (returnFocus) {
      modelButton.current?.focus();
    }
  }, []);

  // Closes the settings. The button gets the focus when the person asked for it.
  const closeSettings = useCallback((returnFocus: boolean): void => {
    setOpen(null);
    if (returnFocus) {
      settingsButton.current?.focus();
    }
  }, []);

  // The latest values for the apply below. The panel leaves from a listener that is set once, so it reads them here.
  const latest = useRef({ shown, settings, onSettings });
  useLayoutEffect(() => {
    latest.current = { shown, settings, onSettings };
  });

  // Every close of the settings panel comes here. The values that read apply. A field that does not read
  // keeps the value in force, and only its text stays in the panel for the next opening.
  const apply = useCallback((): void => {
    const { shown: text, settings: inForce, onSettings: send } = latest.current;
    const result = readDraft(text, inForce);
    send(result.settings);
    setEdit(badText(text, result.problems));
  }, []);

  const settingsOpen = open === "settings";
  // The values apply when the panel leaves, whatever closes it: Escape, a press outside, the focus, the button,
  // or the list that opens in its place.
  useEffect(() => {
    if (!settingsOpen) {
      return;
    }
    return apply;
  }, [settingsOpen, apply]);

  const toggleModels = (): void => {
    if (open === "model") {
      closeModels(true);
    } else {
      setOpen("model");
    }
  };

  const toggleSettings = (): void => {
    if (open === "settings") {
      closeSettings(true);
    } else {
      setOpen("settings");
    }
  };

  // A choice closes the list and gives the focus back to the button. The page then changes the model.
  const chooseModel = (row: ModelRow): void => {
    closeModels(true);
    onChooseModel(row);
  };

  // Enter sends, and Shift+Enter makes a new line. An Enter that ends the
  // composition of an input method sends nothing.
  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>): void => {
    if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
      event.preventDefault();
      onSubmit();
    }
  };

  // Escape stops a reply that runs, and it cancels an edit. It works wherever the focus is in the form,
  // also on the button: an open tooltip would take the key first, so the button has none.
  const onFormKeyDown = (event: KeyboardEvent<HTMLFormElement>): void => {
    if (event.key === "Escape" && busy) {
      event.preventDefault();
      onStop();
    } else if (event.key === "Escape" && editing && !event.nativeEvent.isComposing) {
      event.preventDefault();
      onCancelEdit();
    }
  };

  const onFormSubmit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    onSubmit();
  };

  return (
    <div className={styles.composer}>
      {/* The panels come before the form, so Tab from their last control goes to the box. Enter in them sends nothing. */}
      {open === "model" ? (
        <BoxPanel id={panelId} label={t("chat.model.label")} role="menu" side="end" trigger={modelButton} onClose={closeModels}>
          <PanelList draw={picker} onChoose={chooseModel} />
        </BoxPanel>
      ) : null}
      {settingsOpen ? (
        <BoxPanel id={settingsId} label={t("chat.settings.label")} role="dialog" side="start" trigger={settingsButton} onClose={closeSettings}>
          <SettingsPanel draft={shown} problems={problems} onChange={setEdit} />
        </BoxPanel>
      ) : null}
      <form onSubmit={onFormSubmit} onKeyDown={onFormKeyDown}>
        {editing ? (
          <div className={styles.editing}>
            <p>{t("chat.edit.label")}</p>
            <Button size="small" variant="quiet" disabled={waiting} onClick={onCancelEdit}>
              {t("action.cancel")}
            </Button>
          </div>
        ) : null}
        <TextArea
          ref={inputRef}
          className={styles.field}
          label={t(editing ? "chat.edit.label" : "chat.input.label")}
          hideLabel
          placeholder={t("chat.input.placeholder")}
          aria-describedby={waiting ? lineId : hintId}
          rows={1}
          value={draft}
          readOnly={waiting}
          onChange={(event) => onDraftChange(event.target.value)}
          onKeyDown={onKeyDown}
          bar={
            <>
              <Button
                ref={settingsButton}
                size="small"
                variant="quiet"
                className={styles.settings}
                icon={problem ? <IconFailure size={16} /> : <IconSettings size={16} />}
                aria-label={problem ? t("chat.settings.problem") : undefined}
                aria-haspopup="dialog"
                aria-expanded={settingsOpen}
                aria-controls={settingsOpen ? settingsId : undefined}
                onClick={toggleSettings}
              >
                <span className={styles.settingsName}>{t("chat.settings")}</span>
              </Button>
              {/* The switch is disabled while a reply runs. Enter on it must not submit the form. */}
              {thinkingSwitch ? (
                <>
                  <Switch
                    className={styles.thinking}
                    label={t("chat.thinking.switch")}
                    aria-describedby={thinkingHintId}
                    checked={!settings.thinking_off}
                    disabled={busy}
                    onChange={(event) => onSettings({ ...settings, thinking_off: !event.target.checked })}
                    onKeyDown={(event) => {
                      if (event.key === "Enter") {
                        event.preventDefault();
                      }
                    }}
                  />
                  <span id={thinkingHintId} className="visually-hidden">
                    {t("chat.thinking.switch.hint")}
                  </span>
                </>
              ) : null}
              <Button
                ref={modelButton}
                size="small"
                variant="quiet"
                className={styles.model}
                disabled={busy || named.loading}
                icon={<IconModel size={16} className={styles.modelIcon} />}
                title={named.name ?? t("chat.model.none")}
                aria-label={named.name === null ? t("chat.model.none") : t("chat.model.button", { name: named.name })}
                aria-haspopup="menu"
                aria-expanded={open === "model"}
                aria-controls={open === "model" ? panelId : undefined}
                onClick={toggleModels}
              >
                <span className={styles.name}>{named.name ?? t("chat.model.none")}</span>
                <IconChevronDown size={16} />
              </Button>
              <div className={styles.send}>
                {/* One button for both: the focus stays on it from Send to Stop and back. */}
                {busy ? (
                  <IconButton
                    label={t("action.stop")}
                    variant="primary"
                    type="button"
                    hideTooltip
                    onKeyDown={(event) => {
                      // A held Enter repeats for as long as it is down, past any time limit. The key that sent the
                      // message is still down then, so its repeats are not a press of Stop.
                      if (event.repeat && event.key === "Enter") {
                        event.preventDefault();
                      }
                    }}
                    onClick={(event) => {
                      // The button turns into Send while the state changes, and a default action would submit the form.
                      event.preventDefault();
                      // The second press of a fast pair on Send lands here. It does nothing, as the second press of
                      // a Cancel on the Models page does. Escape is not a press of this button, so it still stops at once.
                      // The browser counts the presses of a pointer: the second click of a double click has detail 2, and
                      // a press of Enter or Space has detail 0. Only a single pointer press (detail 1) is a press of its
                      // own, so only that one stops within the time.
                      if (event.detail !== 1 && sentAt.current !== null && Date.now() - sentAt.current < STOP_AFTER_SEND_MS) {
                        // A third click of the same run of clicks comes later than the time allows. The time
                        // starts again at each click of the run, so the whole run does nothing.
                        if (event.detail > 1) {
                          sentAt.current = Date.now();
                        }
                        return;
                      }
                      stoppedAt.current = Date.now();
                      onStop();
                    }}
                  >
                    <IconStop />
                  </IconButton>
                ) : (
                  <IconButton
                    label={t("action.send")}
                    variant="primary"
                    type="submit"
                    disabled={!canSend}
                    hideTooltip
                    onClick={(event) => {
                      // The second click of a double click on Stop lands on Send. A pointer click (detail is 0 for
                      // Enter and Space) within the double-click time of a Stop does not send.
                      const afterStop = stoppedAt.current !== null && Date.now() - stoppedAt.current < STOP_DOUBLE_CLICK_MS;
                      if (afterStop && event.detail > 0) {
                        event.preventDefault();
                      }
                    }}
                  >
                    <IconSend />
                  </IconButton>
                )}
              </div>
            </>
          }
        />
        <p id={hintId} className={styles.hint}>
          {t(editing ? "chat.edit.hint" : "chat.input.hint")}
        </p>
      </form>
    </div>
  );
}
