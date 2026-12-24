import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";

import { ApiProvider } from "../../api/provider";
import type { LaunchRecipe, ModelSettingsResponse } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeModelFacts, fakeModelSettings } from "../../test/fakeDaemon";
import { LaunchSettings, type LaunchSettingsProps } from "./SettingsPanel";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

const long: LaunchRecipe = { name: "long", options: { context: 32768 } };

/** The demo model with the recipes given. Invented values. */
function withRecipes(recipes: LaunchRecipe[]): ModelSettingsResponse {
  return { ...fakeModelSettings, recipes };
}

/**
 * Renders the launch settings of the demo model and opens Advanced settings, where the recipes sit.
 * The request name of the model is coder.
 */
async function renderForm(
  settings: ModelSettingsResponse,
  overrides: Partial<LaunchSettingsProps> = {},
  daemon = new FakeDaemon(),
) {
  daemon.modelFacts = { ...fakeModelFacts, request_name: "coder" };
  current = await signedInApi(daemon);
  const props: LaunchSettingsProps = {
    settings,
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
        <LaunchSettings {...props} />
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
    const daemon = new FakeDaemon();
    daemon.refuseRecipeSave = { status: 422, code: "recipe_invalid", message: "The name is not a recipe name." };
    const { user } = await renderForm(fakeModelSettings, {}, daemon);
    await openRecipes(user);
    await changeContext(user, "4096");
    await user.type(screen.getByRole("textbox", { name: /^Recipe name/ }), "Bad Name");
    await user.click(screen.getByRole("button", { name: "Save as a recipe" }));
    expect(await screen.findByText("The name is not a recipe name.")).toBeInTheDocument();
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
});
