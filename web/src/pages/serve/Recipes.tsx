// The recipes of a model: the named sets of launch settings that the owner
// saved, with Load, Edit and Delete for each, and the box that saves the
// settings of the form as a new recipe. It sits at the end of Advanced
// settings, so it shows nothing until that section is open.

import { useEffect, useRef, useState, type KeyboardEvent } from "react";

import { ApiError } from "../../api/errors";
import {
  CodeRecipeInvalid,
  SettingSourceDefaultContext,
  type LaunchRecipe,
  type ModelSettingsResponse,
} from "../../api/types.gen";
import { useT, type Translate } from "../../strings";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { Disclosure } from "../../ui/Disclosure";
import { formatAmount } from "../../ui/format";
import { LeaderList } from "../../ui/LeaderList";
import { Notice } from "../../ui/Notice";
import { TextField } from "../../ui/TextField";
import { isRecipeGone, useDeleteRecipe, useSaveRecipe } from "./fleet";
import { RequestName } from "./RequestName";
import { plainLabel } from "./settingWords";
import { fieldErrors, sourcedText, valueText, type PlannedValue, type StartOptions } from "./settings";
import styles from "./Recipes.module.css";

/** Props of the recipes of a model. */
export interface RecipesProps {
  readonly settings: ModelSettingsResponse;
  /** The name of the model that the page shows. Load names it for people. */
  readonly modelName: string;
  /** The settings that a recipe saved now would hold, each with its source: the box of the form. */
  readonly holds: readonly PlannedValue[];
  /** The settings that a recipe saves from the form, or null while a field holds text that is no number. */
  readonly readOptions: () => StartOptions | null;
  /** Takes the settings of a recipe into the form. It loads and saves nothing. */
  readonly onEdit: (recipe: LaunchRecipe) => void;
  /** Loads the model with the recipe of this name. Without it, a row shows no Load. */
  readonly onLoad?: ((name: string) => void) | undefined;
  /** The name of the recipe that a loaded instance of this model holds, or null. */
  readonly loaded: string | null;
  /** True while a load of this model runs, or while the form saves or clears its settings. */
  readonly busy: boolean;
  /** True while a load of another model runs: Load is off. */
  readonly locked: boolean;
  readonly describeError: (error: unknown) => string;
}

// The last outcome of a save or a delete. A save shows it under its button, and a delete above the list.
type Outcome =
  | { readonly kind: "empty" }
  | { readonly kind: "saved"; readonly name: string }
  | { readonly kind: "deleted"; readonly name: string }
  | { readonly kind: "alreadyDeleted"; readonly name: string };

// The settings that one recipe holds, in the order of the settings of the model. A key that the model
// does not know keeps its name.
function recipeItems(t: Translate, settings: ModelSettingsResponse, recipe: LaunchRecipe): { key: string; label: string; value: string }[] {
  const known = settings.settings
    .filter((setting) => setting.key in recipe.options)
    .map((setting) => ({
      key: setting.key,
      label: plainLabel(t, settings, setting),
      value: valueText(t, recipe.options[setting.key], setting.unit),
    }));
  const unknown = Object.keys(recipe.options)
    .filter((key) => !settings.settings.some((setting) => setting.key === key))
    .map((key) => ({ key, label: key, value: valueText(t, recipe.options[key]) }));
  return [...known, ...unknown];
}

/**
 * The recipes of a model, and the box that saves the form as a recipe. The
 * name field is inside the form of the load, so Enter in it saves and never
 * loads.
 */
export function Recipes({
  settings,
  modelName,
  holds,
  readOptions,
  onEdit,
  onLoad,
  loaded,
  busy,
  locked,
  describeError,
}: RecipesProps) {
  const t = useT();
  const recipes = settings.recipes ?? [];
  const model = settings.model;
  const [name, setName] = useState("");
  const [asking, setAsking] = useState<string | null>(null);
  const [outcome, setOutcome] = useState<Outcome | null>(null);
  const save = useSaveRecipe();
  const remove = useDeleteRecipe();
  const keep = useRef<HTMLButtonElement>(null);
  const section = useRef<HTMLDivElement>(null);
  const saveSays = useRef<HTMLDivElement>(null);
  // The recipe whose delete the person confirmed, until its row is gone.
  const leaving = useRef<string | null>(null);
  const target = name.trim();
  const replaces = target !== "" && recipes.some((recipe) => recipe.name === target);
  const saveRefusal = save.isError ? save.error : null;
  const nameRefused = saveRefusal instanceof ApiError && saveRefusal.code === CodeRecipeInvalid;
  const saveRefused = saveRefusal !== null && !nameRefused;
  const fields = saveRefused ? Object.entries(fieldErrors(saveRefusal)) : [];
  // A recipe that is gone already is no refusal: the person has what they asked for.
  const deleteRefusal = remove.isError && !isRecipeGone(remove.error) ? remove.error : null;
  // "Settings for this load" lists the full context when a load adds it. The recipe does not hold it.
  const addsFullContext =
    holds.length > 0 &&
    !holds.some((entry) => entry.key === settings.context_key) &&
    settings.effective.some((entry) => entry.key === settings.context_key && entry.source === SettingSourceDefaultContext);
  const saveAnswered = saveRefused || outcome?.kind === "saved" || outcome?.kind === "empty";

  // The row of a deleted recipe takes the focus with it. The focus then goes to the button of the section,
  // which is there with and without recipes, and the result shows below it. Only a delete of this section
  // moves the focus: a list that is read again does not, and neither does a focus that the person moved.
  const rows = settings.recipes;
  useEffect(() => {
    const gone = leaving.current;
    if (gone === null || asking !== null || (rows ?? []).some((recipe) => recipe.name === gone)) {
      return;
    }
    leaving.current = null;
    const active = document.activeElement;
    if (active === null || active === document.body) {
      section.current?.querySelector("button")?.focus();
    }
  }, [asking, rows]);

  // The button can be at the lower edge of the window, with its answer below that edge. "nearest" does not
  // move the page when the answer is in sight. jsdom has no scrollIntoView.
  useEffect(() => {
    const place = saveSays.current;
    if (!saveAnswered || place === null || typeof place.scrollIntoView !== "function") {
      return;
    }
    place.scrollIntoView({ block: "nearest", behavior: "auto" });
  }, [saveAnswered, outcome]);

  const onSave = (): void => {
    // An older refusal of a delete does not stay on the page after a save. A delete that is still
    // pending keeps its answer: its refusal shows in its row when it comes.
    if (!remove.isPending) {
      remove.reset();
    }
    if (busy || save.isPending || target === "") {
      return;
    }
    const options = readOptions();
    if (options === null) {
      return;
    }
    if (Object.keys(options).length === 0) {
      // An older refusal of a save does not stay on the page under the new caution.
      save.reset();
      setOutcome({ kind: "empty" });
      return;
    }
    setOutcome(null);
    save.mutate({ model, name: target, options }, { onSuccess: () => setOutcome({ kind: "saved", name: target }) });
  };

  // Enter saves the recipe. The field sits in the form of the load, which would otherwise load the model.
  const onNameKeyDown = (event: KeyboardEvent<HTMLInputElement>): void => {
    if (event.key === "Enter") {
      event.preventDefault();
      onSave();
    }
  };

  const edit = (recipe: LaunchRecipe): void => {
    setName(recipe.name);
    setOutcome(null);
    save.reset();
    onEdit(recipe);
  };

  const onDelete = (): void => {
    if (asking === null || remove.isPending) {
      return;
    }
    // An older answer of a save does not stay on the page after a delete. A save that is still
    // pending keeps its answer: its refusal or its success shows when it comes.
    if (!save.isPending) {
      save.reset();
    }
    setOutcome(null);
    const gone = asking;
    leaving.current = gone;
    remove.mutate(
      { model, name: gone },
      {
        onSuccess: () => setOutcome({ kind: "deleted", name: gone }),
        onError: (error) => {
          if (isRecipeGone(error)) {
            setOutcome({ kind: "alreadyDeleted", name: gone });
            return;
          }
          leaving.current = null;
        },
        // The person can close this question and open the one of another recipe while the delete runs.
        onSettled: () => setAsking((open) => (open === gone ? null : open)),
      },
    );
  };

  return (
    <>
      <div ref={section}>
        <Disclosure label={t("serve.recipes.title")} aside={recipes.length === 0 ? null : formatAmount(recipes.length)}>
          <p className={styles.help}>{t("serve.recipes.help")}</p>
          {/* The region is on the page before its text, so that a screen reader reads the text. */}
          <div className={styles.deleteSays} aria-live="polite">
            {outcome?.kind === "deleted" ? (
              <Notice kind="success" title={t("serve.recipes.deleted", { name: outcome.name })} />
            ) : outcome?.kind === "alreadyDeleted" ? (
              <Notice kind="info" title={t("serve.recipes.alreadyDeleted", { name: outcome.name })} />
            ) : null}
          </div>
          {recipes.length > 0 ? (
            <ul className={styles.list}>
              {recipes.map((recipe) => (
                <li key={recipe.name} className={styles.recipe}>
                  <div className={styles.top}>
                    <strong className={styles.name}>{recipe.name}</strong>
                    {loaded === recipe.name ? <Badge tone="good">{t("models.state.loaded")}</Badge> : null}
                  </div>
                  <ul className={styles.what}>
                    {recipeItems(t, settings, recipe).map((item) => (
                      <li key={item.key}>
                        {item.label} <span className={styles.value}>{item.value}</span>
                      </li>
                    ))}
                  </ul>
                  <RequestName model={model} fallback={null} recipe={recipe.name} />
                  <div className={styles.actions}>
                    {onLoad === undefined ? null : (
                      <Button
                        size="small"
                        variant="plain"
                        disabled={busy || locked}
                        aria-label={t("serve.recipes.load", { model: modelName, name: recipe.name })}
                        onClick={() => onLoad(recipe.name)}
                      >
                        {t("action.load")}
                      </Button>
                    )}
                    <Button
                      size="small"
                      variant="quiet"
                      disabled={busy}
                      aria-label={t("serve.recipes.edit", { name: recipe.name })}
                      onClick={() => edit(recipe)}
                    >
                      {t("action.edit")}
                    </Button>
                    <Button
                      size="small"
                      variant="quiet"
                      disabled={busy}
                      aria-label={t("serve.recipes.delete", { name: recipe.name })}
                      onClick={() => setAsking(recipe.name)}
                    >
                      {t("models.delete")}
                    </Button>
                  </div>
                  {deleteRefusal !== null && remove.variables?.name === recipe.name ? (
                    <Notice kind="failure" live title={t("serve.recipes.failed")}>
                      {describeError(deleteRefusal)}
                    </Notice>
                  ) : null}
                </li>
              ))}
            </ul>
          ) : null}
          <div className={styles.add}>
            <TextField
              label={t("serve.recipes.name")}
              hint={t("serve.recipes.nameHint")}
              error={nameRefused ? describeError(saveRefusal) : undefined}
              mono
              autoComplete="off"
              spellCheck={false}
              value={name}
              onChange={(event) => {
                if (save.isError) {
                  save.reset();
                }
                setName(event.currentTarget.value);
              }}
              onKeyDown={onNameKeyDown}
            />
            {replaces ? <p className={styles.quiet}>{t("serve.recipes.replaces", { name: target })}</p> : null}
            <div>
              <Button variant="plain" busy={save.isPending} disabled={busy || save.isPending || target === ""} onClick={onSave}>
                {t("serve.recipes.save")}
              </Button>
            </div>
            <div ref={saveSays}>
              <div aria-live="polite">
                {outcome?.kind === "saved" ? (
                  <Notice kind="success" title={t("serve.recipes.saved", { name: outcome.name })} />
                ) : null}
              </div>
              {saveRefused ? (
                <Notice kind="failure" live title={t("serve.recipes.failed")}>
                  {describeError(saveRefusal)}
                  {fields.length === 0 ? null : (
                    <ul>
                      {fields.map(([key, message]) => (
                        <li key={key}>{t("serve.settings.problem", { key, message })}</li>
                      ))}
                    </ul>
                  )}
                </Notice>
              ) : outcome?.kind === "empty" ? (
                <Notice kind="caution" live title={t("serve.recipes.empty")} />
              ) : null}
            </div>
          </div>
          <section className={styles.holds}>
            <p className={styles.holdsTitle}>{t("serve.recipes.holds")}</p>
            {holds.length === 0 ? (
              <p className={styles.quiet}>{t("serve.recipes.empty")}</p>
            ) : (
              <LeaderList
                items={holds.map((entry) => {
                  const setting = settings.settings.find((candidate) => candidate.key === entry.key);
                  return {
                    label:
                      setting === undefined ? (
                        entry.key
                      ) : (
                        <>
                          {plainLabel(t, settings, setting)} <span className={styles.code}>{entry.key}</span>
                        </>
                      ),
                    value: sourcedText(t, entry.value, setting?.unit ?? "", entry.source),
                  };
                })}
                unknownText={t("reading.none")}
              />
            )}
            {addsFullContext ? <p className={styles.quiet}>{t("serve.recipes.fullContext")}</p> : null}
            <p className={styles.quiet}>{t("serve.recipes.holdsWhy")}</p>
          </section>
        </Disclosure>
      </div>
      {asking === null ? null : (
        <Dialog
          open
          kind="confirm"
          onClose={() => setAsking(null)}
          title={t("serve.recipes.confirm.title", { name: asking })}
          initialFocus={keep}
          actions={
            <>
              <Button ref={keep} onClick={() => setAsking(null)}>
                {t("serve.recipes.confirm.keep")}
              </Button>
              <Button variant="destructive" busy={remove.isPending} onClick={onDelete}>
                {t("models.delete")}
              </Button>
            </>
          }
        >
          <p>{t("serve.recipes.confirm.body")}</p>
        </Dialog>
      )}
    </>
  );
}
