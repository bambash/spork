import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";

import { ApiProvider } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import { ModelKindDraft, RecipesMax, type LaunchRecipe, type ModelSettingsResponse } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeModel, fakeModelFacts, fakeModelSettings } from "../../test/fakeDaemon";
import { LaunchSettings, type LaunchSettingsProps } from "./SettingsPanel";
import { useModelSettings } from "./fleet";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

const long: LaunchRecipe = { name: "long", options: { context: 32768 } };
const short: LaunchRecipe = { name: "short", options: { context: 4096 } };

/** The demo model with the recipes given. Invented values. */
function withRecipes(recipes: LaunchRecipe[]): ModelSettingsResponse {
  return { ...fakeModelSettings, recipes };
}

/** The launch settings as the panel of a model gives them: read from the daemon, so a save or a delete changes them. */
function LiveSettings(props: Omit<LaunchSettingsProps, "settings">) {
  const settings = useModelSettings("demo-chat");
  return <LaunchSettings {...props} settings={settings.data} />;
}

/**
 * Renders the launch settings of the demo model and opens Advanced settings, where the recipes sit.
 * The request name of the model is coder.
 */
async function renderForm(
  settings: ModelSettingsResponse,
  overrides: Partial<Omit<LaunchSettingsProps, "settings">> = {},
  daemon = new FakeDaemon(),
) {
  daemon.modelSettings = settings;
  daemon.modelFacts = { ...fakeModelFacts, request_name: "coder" };
  current = await signedInApi(daemon);
  const props: Omit<LaunchSettingsProps, "settings"> = {
    readError: null,
    busy: false,
    problems: {},
    loadMessage: null,
    describeError: (error) => (error instanceof Error ? error.message : "unknown"),
    onLoad: vi.fn(),
    ...overrides,
  };
  render(
    <PrefsProvider>
      <ApiProvider api={current.api}>
        <LiveSettings {...props} />
      </ApiProvider>
    </PrefsProvider>,
  );
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: /^Advanced settings/ }));
  return { user, daemon };
}

/** Opens the Recipes section inside Advanced settings. */
async function openRecipes(user: ReturnType<typeof userEvent.setup>): Promise<void> {
  await user.click(await screen.findByRole("button", { name: /^Recipes/ }));
}

/** Changes the context field of the form, which the recipe then keeps. */
async function changeContext(user: ReturnType<typeof userEvent.setup>, value: string): Promise<void> {
  const field = screen.getByRole("textbox", { name: /^Context/ });
  await user.clear(field);
  await user.type(field, value);
}

/** Opens the confirmation of the delete of a recipe, and confirms it. */
async function confirmDelete(user: ReturnType<typeof userEvent.setup>, name: string): Promise<void> {
  await user.click(screen.getByRole("button", { name: `Delete the recipe ${name}` }));
  await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Delete" }));
}

/** Reads the settings of the model again, as another tab of the workbench would make it happen. */
async function readAgain(): Promise<void> {
  await act(async () => {
    await current?.api.queries.invalidateQueries({ queryKey: queryKeys.modelSettings });
  });
}

/**
 * Holds the deletes of recipes until the returned function is called. The page sends them through the
 * client, so a delete waits there and no change of the fake daemon is needed.
 */
function holdDeletes(made: TestApi): () => void {
  const client = made.api.client;
  const original = client.request.bind(client);
  let release: () => void = () => undefined;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  vi.spyOn(client, "request").mockImplementation(async (...args: Parameters<typeof original>) => {
    if (args[0] === "DELETE") {
      await gate;
    }
    return original(...args);
  });
  return release;
}

describe("Recipes", () => {
  test("stays closed at first, and shows only its button when the model has no recipe", async () => {
    const { user } = await renderForm(fakeModelSettings);
    const button = await screen.findByRole("button", { name: /^Recipes/ });
    expect(button).toHaveAttribute("aria-expanded", "false");
    await user.click(button);
    expect(screen.queryByRole("button", { name: /with the recipe/ })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save as a recipe" })).toBeInTheDocument();
  });

  test("lists each recipe with its settings, its request name and its Load, Edit and Delete", async () => {
    const { user } = await renderForm(withRecipes([long]), { onLoadRecipe: vi.fn() });
    await openRecipes(user);
    expect(screen.getByText("coder:long")).toBeInTheDocument();
    expect(screen.getByText(/32,768/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Load demo-chat with the recipe long" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Edit the recipe long" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Delete the recipe long" })).toBeInTheDocument();
  });

  test("Load of a recipe passes its name on, and the recipe that is loaded shows Loaded", async () => {
    const onLoadRecipe = vi.fn();
    const { user } = await renderForm(withRecipes([long]), { onLoadRecipe, loadedRecipe: "long" });
    await openRecipes(user);
    expect(screen.getByText("Loaded")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Load demo-chat with the recipe long" }));
    expect(onLoadRecipe).toHaveBeenCalledWith("long");
  });

  test("save sends the values of the form as the recipe, under the name typed", async () => {
    const { user, daemon } = await renderForm(fakeModelSettings);
    await openRecipes(user);
    await changeContext(user, "4096");
    await user.type(screen.getByRole("textbox", { name: /^Recipe name/ }), "long");
    await user.click(screen.getByRole("button", { name: "Save as a recipe" }));
    await waitFor(() => expect(daemon.recipeSaves).toHaveLength(1));
    expect(daemon.recipeSaves[0]).toEqual({ model: "demo-chat", name: "long", options: { context: 4096 } });
    expect(await screen.findByText("The recipe long is saved. The next load with it uses these settings.")).toBeInTheDocument();
  });

  test("an empty form shows that a recipe needs a setting, and sends nothing", async () => {
    const { user, daemon } = await renderForm(fakeModelSettings);
    await openRecipes(user);
    await user.type(screen.getByRole("textbox", { name: /^Recipe name/ }), "long");
    await user.click(screen.getByRole("button", { name: "Save as a recipe" }));
    expect(await screen.findAllByText("Change a setting first. A recipe needs at least one.")).not.toHaveLength(0);
    expect(daemon.recipeSaves).toEqual([]);
  });

  test("Enter in the name saves the recipe and does not load the model", async () => {
    const onLoad = vi.fn();
    const { user, daemon } = await renderForm(fakeModelSettings, { onLoad });
    await openRecipes(user);
    await changeContext(user, "4096");
    await user.type(screen.getByRole("textbox", { name: /^Recipe name/ }), "long{Enter}");
    await waitFor(() => expect(daemon.recipeSaves).toHaveLength(1));
    expect(onLoad).not.toHaveBeenCalled();
    expect(daemon.starts).toEqual([]);
  });

  test("Edit puts the settings and the name of the recipe into the form, and loads nothing", async () => {
    const { user, daemon } = await renderForm(withRecipes([long]));
    await openRecipes(user);
    await user.click(screen.getByRole("button", { name: "Edit the recipe long" }));
    expect(screen.getByRole("textbox", { name: /^Recipe name/ })).toHaveValue("long");
    expect(screen.getByRole("textbox", { name: /^Context/ })).toHaveValue("32768");
    expect(daemon.starts).toEqual([]);
  });

  test("Delete asks first, and deletes only when the person confirms", async () => {
    const { user, daemon } = await renderForm(withRecipes([long]));
    await openRecipes(user);
    await user.click(screen.getByRole("button", { name: "Delete the recipe long" }));
    const question = await screen.findByRole("alertdialog", { name: "Delete the recipe long?" });
    expect(daemon.recipeDeletes).toEqual([]);
    await user.click(within(question).getByRole("button", { name: "Keep it" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(daemon.recipeDeletes).toEqual([]);
    await user.click(screen.getByRole("button", { name: "Delete the recipe long" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(daemon.recipeDeletes).toEqual([{ model: "demo-chat", name: "long" }]));
  });

  test("a name that the daemon refuses shows at the name field", async () => {
    const { user } = await renderForm(fakeModelSettings);
    await openRecipes(user);
    await changeContext(user, "4096");
    await user.type(screen.getByRole("textbox", { name: /^Recipe name/ }), "Bad Name");
    await user.click(screen.getByRole("button", { name: "Save as a recipe" }));
    expect(await screen.findByText(/^The name of a recipe must have 1 to 32/)).toBeInTheDocument();
  });

  test("a refused save does not stay on the page after a delete that works", async () => {
    const daemon = new FakeDaemon();
    daemon.refuseRecipeSave = { status: 400, code: "option_value_invalid", message: "The value is not allowed." };
    const { user } = await renderForm(withRecipes([long]), { onLoadRecipe: vi.fn() }, daemon);
    await openRecipes(user);
    await changeContext(user, "4096");
    await user.type(screen.getByRole("textbox", { name: /^Recipe name/ }), "short");
    await user.click(screen.getByRole("button", { name: "Save as a recipe" }));
    expect(await screen.findByText("The recipe was not changed.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Delete the recipe long" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Delete" }));
    expect(await screen.findByText("The recipe long is deleted.")).toBeInTheDocument();
    expect(screen.queryByText("The recipe was not changed.")).not.toBeInTheDocument();
  });

  test("after a delete with two recipes, the row goes and the Recipes button has the focus", async () => {
    const { user } = await renderForm(withRecipes([long, short]));
    await openRecipes(user);
    await confirmDelete(user, "long");
    await waitFor(() => expect(screen.queryByRole("button", { name: "Delete the recipe long" })).not.toBeInTheDocument());
    expect(screen.getByRole("button", { name: "Delete the recipe short" })).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: /^Recipes/ })).toHaveFocus());
  });

  test("after a delete of the last recipe, the Recipes button has the focus", async () => {
    const { user } = await renderForm(withRecipes([long]));
    await openRecipes(user);
    await confirmDelete(user, "long");
    await waitFor(() => expect(screen.queryByRole("button", { name: "Delete the recipe long" })).not.toBeInTheDocument());
    await waitFor(() => expect(screen.getByRole("button", { name: /^Recipes/ })).toHaveFocus());
  });

  test("a refused delete shows the reason in the row, and the Delete of that row has the focus", async () => {
    const daemon = new FakeDaemon();
    daemon.refuseRecipeDelete = {
      status: 500,
      code: "internal_error",
      message: "Spork could not delete the recipe. The daemon log has the details.",
    };
    const { user } = await renderForm(withRecipes([long, short]), {}, daemon);
    await openRecipes(user);
    await confirmDelete(user, "long");
    const deleteLong = screen.getByRole("button", { name: "Delete the recipe long" });
    const row = deleteLong.closest("li");
    expect(row).not.toBeNull();
    await waitFor(() => expect(deleteLong).toHaveFocus());
    expect(within(row as HTMLElement).getByRole("alert")).toHaveTextContent(
      "Spork could not delete the recipe. The daemon log has the details.",
    );
  });

  test("Keep it, and then Escape, return the focus to the Delete of that row", async () => {
    const { user } = await renderForm(withRecipes([long]));
    await openRecipes(user);
    await user.click(screen.getByRole("button", { name: "Delete the recipe long" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Keep it" }));
    expect(screen.getByRole("button", { name: "Delete the recipe long" })).toHaveFocus();
    await user.click(screen.getByRole("button", { name: "Delete the recipe long" }));
    await screen.findByRole("alertdialog");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(screen.getByRole("button", { name: "Delete the recipe long" })).toHaveFocus();
  });

  test("a list that is read again without the recipe does not move the focus to the Recipes button", async () => {
    const daemon = new FakeDaemon();
    const { user } = await renderForm(withRecipes([long, short]), {}, daemon);
    await openRecipes(user);
    const deleteLong = screen.getByRole("button", { name: "Delete the recipe long" });
    act(() => deleteLong.focus());
    daemon.modelSettings = withRecipes([short]);
    await readAgain();
    await waitFor(() => expect(screen.queryByRole("button", { name: "Delete the recipe long" })).not.toBeInTheDocument());
    expect(screen.getByRole("button", { name: /^Recipes/ })).not.toHaveFocus();
  });

  test("a list that is read again keeps the focus in the name field", async () => {
    const daemon = new FakeDaemon();
    const { user } = await renderForm(withRecipes([long, short]), {}, daemon);
    await openRecipes(user);
    const field = screen.getByRole("textbox", { name: /^Recipe name/ });
    act(() => field.focus());
    daemon.modelSettings = withRecipes([short]);
    await readAgain();
    await waitFor(() => expect(screen.queryByRole("button", { name: "Delete the recipe long" })).not.toBeInTheDocument());
    expect(field).toHaveFocus();
  });

  test("a delete of a recipe that another tab already deleted removes the row and says so", async () => {
    const daemon = new FakeDaemon();
    const { user } = await renderForm(withRecipes([long]), {}, daemon);
    await openRecipes(user);
    daemon.modelSettings = withRecipes([]);
    await confirmDelete(user, "long");
    await waitFor(() => expect(screen.queryByRole("button", { name: "Delete the recipe long" })).not.toBeInTheDocument());
    expect(await screen.findByText("The recipe long was already deleted.")).toBeInTheDocument();
    expect(screen.queryByText("The recipe was not changed.")).not.toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: /^Recipes/ })).toHaveFocus());
  });

  test("after a save, the notice sits under the Save button, in a live region that was on the page before", async () => {
    const { user } = await renderForm(fakeModelSettings);
    await openRecipes(user);
    const politeBefore = [...document.querySelectorAll('[aria-live="polite"]')];
    await changeContext(user, "4096");
    await user.type(screen.getByRole("textbox", { name: /^Recipe name/ }), "short");
    await user.click(screen.getByRole("button", { name: "Save as a recipe" }));
    const notice = await screen.findByText("The recipe short is saved. The next load with it uses these settings.");
    const save = screen.getByRole("button", { name: "Save as a recipe" });
    expect(save.compareDocumentPosition(notice) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    const region = notice.closest('[aria-live="polite"]');
    expect(region).not.toBeNull();
    expect(politeBefore).toContain(region);
  });

  test("after a save, the page scrolls the notice into view with the nearest edge", async () => {
    const spy = vi.fn();
    const original = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = spy;
    try {
      const { user } = await renderForm(fakeModelSettings);
      await openRecipes(user);
      await changeContext(user, "4096");
      await user.type(screen.getByRole("textbox", { name: /^Recipe name/ }), "short");
      await user.click(screen.getByRole("button", { name: "Save as a recipe" }));
      await waitFor(() => expect(spy).toHaveBeenCalledWith({ block: "nearest", behavior: "auto" }));
    } finally {
      Element.prototype.scrollIntoView = original;
    }
  });

  test("the box shows the full-context line only when a load adds the full context", async () => {
    const { user } = await renderForm(fakeModelSettings);
    await openRecipes(user);
    const loadTime = screen.getByRole("textbox", { name: /^Load time/ });
    await user.clear(loadTime);
    await user.type(loadTime, "3");
    expect(await screen.findByText("The recipe leaves out the full context of the model, and a load adds it.")).toBeInTheDocument();
    await changeContext(user, "4096");
    await waitFor(() =>
      expect(screen.queryByText("The recipe leaves out the full context of the model, and a load adds it.")).not.toBeInTheDocument(),
    );
  });

  test("a delete that is still pending keeps its refusal when the person saves another recipe", async () => {
    const daemon = new FakeDaemon();
    daemon.refuseRecipeDelete = {
      status: 500,
      code: "internal_error",
      message: "Spork could not delete the recipe. The daemon log has the details.",
    };
    const { user } = await renderForm(withRecipes([long, short]), {}, daemon);
    await openRecipes(user);
    const release = holdDeletes(current as TestApi);
    await user.click(screen.getByRole("button", { name: "Delete the recipe long" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Delete" }));
    // The person closes the question while the delete waits, and saves another recipe.
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Keep it" }));
    await changeContext(user, "4096");
    await user.type(screen.getByRole("textbox", { name: /^Recipe name/ }), "mid");
    await user.click(screen.getByRole("button", { name: "Save as a recipe" }));
    expect(await screen.findByText("The recipe mid is saved. The next load with it uses these settings.")).toBeInTheDocument();
    release();
    const row = screen.getByRole("button", { name: "Delete the recipe long" }).closest("li");
    expect(row).not.toBeNull();
    await waitFor(() => expect(within(row as HTMLElement).getByRole("alert")).toHaveTextContent("Spork could not delete the recipe."));
    // Another tab deletes the recipe. The read that follows moves no focus to the Recipes button.
    daemon.refuseRecipeDelete = null;
    daemon.modelSettings = withRecipes([short]);
    await readAgain();
    await waitFor(() => expect(screen.queryByRole("button", { name: "Delete the recipe long" })).not.toBeInTheDocument());
    expect(screen.getByRole("button", { name: /^Recipes/ })).not.toHaveFocus();
  });

  test("a focus that the person moves while a delete runs stays where it is", async () => {
    const { user } = await renderForm(withRecipes([long, short]));
    await openRecipes(user);
    const release = holdDeletes(current as TestApi);
    await user.click(screen.getByRole("button", { name: "Delete the recipe long" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Delete" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Keep it" }));
    const field = screen.getByRole("textbox", { name: /^Recipe name/ });
    await user.click(field);
    release();
    await waitFor(() => expect(screen.queryByRole("button", { name: "Delete the recipe long" })).not.toBeInTheDocument());
    expect(field).toHaveFocus();
  });

  test("after a refused delete, a list read again without the recipe does not move the focus to the Recipes button", async () => {
    const daemon = new FakeDaemon();
    daemon.refuseRecipeDelete = {
      status: 500,
      code: "internal_error",
      message: "Spork could not delete the recipe. The daemon log has the details.",
    };
    const { user } = await renderForm(withRecipes([long, short]), {}, daemon);
    await openRecipes(user);
    await confirmDelete(user, "long");
    await waitFor(() => expect(screen.getByRole("button", { name: "Delete the recipe long" })).toHaveFocus());
    daemon.refuseRecipeDelete = null;
    daemon.modelSettings = withRecipes([short]);
    await readAgain();
    await waitFor(() => expect(screen.queryByRole("button", { name: "Delete the recipe long" })).not.toBeInTheDocument());
    expect(screen.getByRole("button", { name: /^Recipes/ })).not.toHaveFocus();
  });

  test("a save with no setting changed says so, and does not keep an older refusal", async () => {
    const daemon = new FakeDaemon();
    daemon.refuseRecipeSave = { status: 400, code: "option_value_invalid", message: "The value is not allowed." };
    const { user } = await renderForm(fakeModelSettings, {}, daemon);
    await openRecipes(user);
    await changeContext(user, "4096");
    await user.type(screen.getByRole("textbox", { name: /^Recipe name/ }), "short");
    await user.click(screen.getByRole("button", { name: "Save as a recipe" }));
    expect(await screen.findByText("The recipe was not changed.")).toBeInTheDocument();
    // The form is back at its saved values, so the next save holds no setting.
    await user.clear(screen.getByRole("textbox", { name: /^Context/ }));
    await user.click(screen.getByRole("button", { name: "Save as a recipe" }));
    expect(await screen.findAllByText("Change a setting first. A recipe needs at least one.")).not.toHaveLength(0);
    expect(screen.queryByText("The recipe was not changed.")).not.toBeInTheDocument();
  });
});

describe("the recipe routes of the fake daemon", () => {
  test.each([
    ["DELETE of an unknown recipe", "DELETE", "/models/demo-chat/recipes/nope", undefined, 404, "recipe_not_found"],
    ["DELETE for an unknown model", "DELETE", "/models/no-such/recipes/long", undefined, 404, "model_not_found"],
    [
      "PUT with a name that is not a recipe name",
      "PUT",
      `/models/demo-chat/recipes/${encodeURIComponent("Bad Name")}`,
      { options: { context: 4096 } },
      400,
      "recipe_invalid",
    ],
    ["PUT with no options", "PUT", "/models/demo-chat/recipes/long", { options: {} }, 400, "recipe_invalid"],
    ["PUT of a draft model", "PUT", "/models/draft-7b/recipes/long", { options: { context: 4096 } }, 409, "model_is_draft"],
  ])("%s answers %i %s", async (_label, method, path, body, status, code) => {
    const daemon = new FakeDaemon();
    daemon.models = [...daemon.models, { ...fakeModel, id: "draft-7b", kind: ModelKindDraft }];
    current = await signedInApi(daemon);
    const request = current.api.client.request(method as "PUT" | "DELETE", path, body === undefined ? {} : { body });
    await expect(request).rejects.toMatchObject({ status, code });
  });

  test("PUT of a new name past the most recipes answers 400, and of an existing name answers 200", async () => {
    const full = Array.from({ length: RecipesMax }, (_, index) => ({ name: `r${String(index)}`, options: { context: 4096 } }));
    const daemon = new FakeDaemon();
    daemon.modelSettings = withRecipes(full);
    current = await signedInApi(daemon);
    await expect(
      current.api.client.request("PUT", "/models/demo-chat/recipes/extra", { body: { options: { context: 4096 } } }),
    ).rejects.toMatchObject({ status: 400, code: "recipe_invalid" });
    await expect(
      current.api.client.request("PUT", "/models/demo-chat/recipes/r0", { body: { options: { context: 8192 } } }),
    ).resolves.toMatchObject({ model: "demo-chat" });
  });
});
