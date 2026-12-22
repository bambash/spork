import { useCallback, useEffect, useId, useRef, useState, type FormEvent, type KeyboardEvent, type RefObject } from "react";

import { useT } from "../../strings";
import { Button, IconButton } from "../../ui/Button";
import { IconChevronDown, IconModel, IconSend, IconStop } from "../../ui/icons";
import { TextArea } from "../../ui/TextArea";
import { BoxPanel } from "./BoxPanel";
import { ModelList, type ModelRow } from "./ModelChoice";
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
  /** Sends the draft. Enter and the send button call it. */
  readonly onSubmit: () => void;
  readonly onStop: () => void;
  /** The rows of the model list. The one that is chosen names the model on the button. */
  readonly models: readonly ModelRow[];
  readonly onChooseModel: (id: string) => void;
}

// The panel that is open above the box. PR 2 adds the settings panel here.
type OpenPanel = "model" | null;

/**
 * The message box: the text, and a row under it with the model and the send
 * button. The model list opens as a panel above the box, so the box keeps its
 * place at the bottom of the window.
 */
export function MessageBox({
  inputRef,
  draft,
  onDraftChange,
  canSend,
  streaming,
  onSubmit,
  onStop,
  models,
  onChooseModel,
}: MessageBoxProps) {
  const t = useT();
  const hintId = useId();
  const panelId = useId();
  const modelButton = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState<OpenPanel>(null);
  const current = models.find((row) => row.chosen);

  // The list closes when a reply starts, or when no model can be chosen: the button is then off or gone.
  if (open === "model" && (streaming || current === undefined)) {
    setOpen(null);
  }

  // Closes the open panel. The button gets the focus when the person asked for it, such as with Escape.
  const closePanel = useCallback((returnFocus: boolean): void => {
    setOpen(null);
    if (returnFocus) {
      modelButton.current?.focus();
    }
  }, []);

  // A row that had the focus can go while the list is open, such as when its model unloads. The focus
  // then falls to the page, so it goes to the checked row, else to the first row.
  useEffect(() => {
    if (open !== "model") {
      return;
    }
    const list = document.getElementById(panelId);
    const active = document.activeElement;
    if (list === null || list.contains(active) || (active !== null && active !== document.body)) {
      return;
    }
    (list.querySelector<HTMLElement>('[aria-checked="true"]') ?? list.querySelector<HTMLElement>('[role="menuitemradio"]'))?.focus({
      preventScroll: true,
    });
  }, [models, open, panelId]);

  const toggleModels = (): void => {
    if (open === "model") {
      closePanel(true);
    } else {
      setOpen("model");
    }
  };

  // A choice closes the list and gives the focus back to the button. The page then changes the model.
  const chooseModel = (id: string): void => {
    closePanel(true);
    onChooseModel(id);
  };

  // Enter sends, and Shift+Enter makes a new line. An Enter that ends the
  // composition of an input method sends nothing.
  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>): void => {
    if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
      event.preventDefault();
      onSubmit();
    }
  };

  // Escape stops a reply that runs. It works wherever the focus is in the form,
  // also on the button: an open tooltip would take the key first, so the button has none while it streams.
  const onFormKeyDown = (event: KeyboardEvent<HTMLFormElement>): void => {
    if (event.key === "Escape" && streaming) {
      event.preventDefault();
      onStop();
    }
  };

  const onFormSubmit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    onSubmit();
  };

  return (
    <div className={styles.composer}>
      {/* The panel comes before the form, so Tab from its last control goes to the box. Enter in it sends nothing. */}
      {open === "model" ? (
        <BoxPanel id={panelId} label={t("chat.model.label")} role="menu" side="end" trigger={modelButton} onClose={closePanel}>
          <ModelList rows={models} onChoose={chooseModel} />
        </BoxPanel>
      ) : null}
      <form onSubmit={onFormSubmit} onKeyDown={onFormKeyDown}>
        <TextArea
          ref={inputRef}
          className={styles.field}
          label={t("chat.input.label")}
          hideLabel
          placeholder={t("chat.input.placeholder")}
          aria-describedby={hintId}
          rows={1}
          value={draft}
          onChange={(event) => onDraftChange(event.target.value)}
          onKeyDown={onKeyDown}
          bar={
            <>
              {current === undefined ? null : (
                <Button
                  ref={modelButton}
                  size="small"
                  variant="quiet"
                  className={styles.model}
                  disabled={streaming}
                  icon={<IconModel size={16} />}
                  title={current.name}
                  aria-label={t("chat.model.button", { name: current.name })}
                  aria-haspopup="menu"
                  aria-expanded={open === "model"}
                  aria-controls={open === "model" ? panelId : undefined}
                  onClick={toggleModels}
                >
                  <span className={styles.name}>{current.name}</span>
                  <IconChevronDown size={16} />
                </Button>
              )}
              <div className={styles.send}>
                {/* One button for both: the focus stays on it from Send to Stop and back. */}
                {streaming ? (
                  <IconButton label={t("action.stop")} variant="primary" type="button" hideTooltip onClick={onStop}>
                    <IconStop />
                  </IconButton>
                ) : (
                  <IconButton label={t("action.send")} variant="primary" type="submit" disabled={!canSend}>
                    <IconSend />
                  </IconButton>
                )}
              </div>
            </>
          }
        />
        <p id={hintId} className={styles.hint}>
          {t("chat.input.hint")}
        </p>
      </form>
    </div>
  );
}
