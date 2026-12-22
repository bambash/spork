import { Fragment, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";

import type { Instance, Model } from "../../api/types.gen";
import { useT } from "../../strings";
import { Badge, Status } from "../../ui/Badge";
import { cx } from "../../ui/cx";
import { formatAmount } from "../../ui/format";
import { IconChevronRight } from "../../ui/icons";
import { TextField } from "../../ui/TextField";
import { labelWord } from "./fit";
import { isDraft, isOther } from "./fleet";
import { activeInstanceOf, factParts, FILTER_ABOVE, matchesModel, orderModels } from "./list";
import { stateView } from "./InstanceTicket";
import styles from "./ModelList.module.css";

export interface ModelListProps {
  /** The models in the order of the daemon. */
  readonly models: readonly Model[];
  /** The instances of the fleet, or an empty list while they are not known. */
  readonly instances: readonly Instance[];
  /** The ID of the open row, or null. */
  readonly openId: string | null;
  /** Opens the row of the model, or closes it when it is open. */
  readonly onToggle: (model: Model) => void;
  /** Closes the open row. */
  readonly onClose: () => void;
  /** The body of the open row. */
  readonly renderBody: (model: Model) => ReactNode;
  /** The accessible name of the list. */
  readonly label: string;
  /** Shows the filter field when the list is long. Default: true. */
  readonly filter?: boolean | undefined;
  /** The fit label of a model, or null when the model has none. Default: no labels. */
  readonly fitOf?: ((model: Model) => string | null) | undefined;
}

interface ModelRowProps {
  readonly model: Model;
  readonly instance: Instance | null;
  readonly open: boolean;
  readonly buttonRef: (element: HTMLButtonElement | null) => void;
  readonly onToggle: () => void;
  readonly onEscape: () => void;
  /** The fit label of the model, or null. */
  readonly fit: string | null;
  readonly children: ReactNode;
}

// The labels that read as a quiet fact at the end of the facts line. The other
// labels are drawn in the badges, as a status.
const quietFits: readonly string[] = ["fits", "streams_from_disk"];

// One model: a button that opens the row, and the body of the open row.
function ModelRow({ model, instance, open, buttonRef, onToggle, onEscape, fit, children }: ModelRowProps) {
  const t = useT();
  const buttonId = useId();
  const bodyId = useId();
  const view = instance === null ? undefined : stateView[instance.state];
  const quiet = fit !== null && quietFits.includes(fit);
  const parts = quiet ? [...factParts(t, model), labelWord(t, fit)] : factParts(t, model);
  // A label that is not quiet is a status: tight is a caution, will_not_fit a failure, any other label is neutral.
  const fitTone = fit === null || quiet ? null : fit === "tight" ? "caution" : fit === "will_not_fit" ? "failure" : "neutral";
  const draft = isDraft(model);
  const other = isOther(model);
  return (
    <li
      className={cx(styles.row, open && styles.open)}
      onKeyDown={(event) => {
        if (!open || event.key !== "Escape" || event.defaultPrevented) {
          return;
        }
        // Escape closes the row only from its button or a button of its action row, never from a field.
        const target = event.target as Element;
        const onRowControl =
          target.id === buttonId || (target instanceof HTMLButtonElement && target.closest("[data-row-actions]") !== null);
        if (onRowControl) {
          event.preventDefault();
          onEscape();
        }
      }}
    >
      <button
        ref={buttonRef}
        id={buttonId}
        type="button"
        className={styles.trigger}
        aria-expanded={open}
        aria-controls={bodyId}
        onClick={onToggle}
      >
        <span className={styles.head}>
          <span className={styles.name}>{model.name}</span>
          {view !== undefined || model.demo || draft || other || fitTone !== null ? (
            <span className={styles.badges}>
              {view !== undefined ? <Status tone={view.tone}>{t(view.text)}</Status> : null}
              {fit !== null && fitTone !== null ? (
                <span className={styles.fitBadge}>
                  <Status tone={fitTone}>{labelWord(t, fit)}</Status>
                </span>
              ) : null}
              {model.demo ? <Badge>{t("serve.demo")}</Badge> : null}
              {draft ? <Badge>{t("models.draft.badge")}</Badge> : null}
              {other ? <Badge>{t("models.other.badge")}</Badge> : null}
            </span>
          ) : null}
        </span>
        <span className={styles.facts}>
          {parts.map((part, index) => (
            <Fragment key={index}>
              {index > 0 ? (
                <span className={styles.separator} aria-hidden="true">
                  ·
                </span>
              ) : null}
              <span className={styles.fact}>{part}</span>
            </Fragment>
          ))}
          {draft ? <span className={styles.note}>{t("models.draft.note")}</span> : null}
          {other ? <span className={styles.note}>{t("models.other.note")}</span> : null}
        </span>
        <IconChevronRight size={20} className={styles.chevron} />
      </button>
      <div id={bodyId} role="region" aria-labelledby={buttonId} className={styles.body} hidden={!open}>
        {children}
      </div>
    </li>
  );
}

/**
 * The list of models that opens in place. One row shows a model and its
 * facts. The open row holds the body that the caller renders for the model.
 */
export function ModelList({
  models,
  instances,
  openId,
  onToggle,
  onClose,
  renderBody,
  label,
  filter = true,
  fitOf,
}: ModelListProps) {
  const t = useT();
  const [query, setQuery] = useState("");
  const filtering = filter && models.length > FILTER_ABOVE;
  const ordered = orderModels(models, instances);
  // The open row stays while it is open, so typing in the filter never drops its edits.
  const shown = filtering ? ordered.filter((m) => m.id === openId || matchesModel(m, query)) : ordered;
  const buttons = useRef(new Map<string, HTMLButtonElement>());
  const lastOpen = useRef<string | null>(openId);

  useLayoutEffect(() => {
    const before = lastOpen.current;
    lastOpen.current = openId;
    if (openId !== null) {
      const button = buttons.current.get(openId);
      // A row above that closes moves this one: keep it in view.
      if (button !== undefined && typeof button.scrollIntoView === "function") {
        button.scrollIntoView({ block: "nearest" });
      }
      return;
    }
    if (before === null) {
      return;
    }
    // The body of the row that closed held the focus: the focus goes back to its row.
    const active = document.activeElement;
    if (active === null || active === document.body || !active.isConnected) {
      buttons.current.get(before)?.focus();
    }
  }, [openId]);

  const onEscape = (model: Model) => {
    // The focus moves first, so it never falls to the body.
    buttons.current.get(model.id)?.focus();
    onClose();
  };

  if (shown.length === 0 && !filtering) {
    return null;
  }

  return (
    <>
      {filtering ? (
        <div className={styles.filter}>
          <TextField
            type="search"
            label={t("serve.filter.label")}
            hint={t("serve.filter.hint")}
            value={query}
            onChange={(event) => setQuery(event.currentTarget.value)}
            autoComplete="off"
            spellCheck={false}
          />
          <p className={styles.quiet} aria-live="polite">
            {t("models.count", { shown: formatAmount(shown.length), total: formatAmount(models.length) })}
          </p>
        </div>
      ) : null}
      {shown.length === 0 ? (
        <p className={styles.quiet}>{t("serve.filter.none")}</p>
      ) : (
        <ul className={styles.list} aria-label={label}>
          {shown.map((model) => (
            <ModelRow
              key={model.id}
              model={model}
              instance={activeInstanceOf(instances, model.id)}
              open={model.id === openId}
              buttonRef={(element) => {
                if (element === null) {
                  buttons.current.delete(model.id);
                } else {
                  buttons.current.set(model.id, element);
                }
              }}
              onToggle={() => onToggle(model)}
              onEscape={() => onEscape(model)}
              fit={fitOf === undefined ? null : fitOf(model)}
            >
              {model.id === openId ? renderBody(model) : null}
            </ModelRow>
          ))}
        </ul>
      )}
    </>
  );
}
