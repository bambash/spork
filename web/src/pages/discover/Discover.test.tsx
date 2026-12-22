import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { SESSION_KEY } from "../../api/session";
import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, testApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeDownload, fakeHubRepo, fakeMeta } from "../../test/fakeDaemon";
import { settleUntil } from "../../test/sessionEnv";
import { Discover } from "./Discover";

type FetchOf = (input: string, init: RequestInit) => Promise<Response>;

/** A fetch that holds the reads of the model folders until release is called. */
function holdFolders(daemon: FakeDaemon): { fetch: FetchOf; release: () => void } {
  let release: () => void = () => undefined;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  const fetch: FetchOf = async (input, init) => {
    if (new URL(input, "http://localhost").pathname === "/api/v1/settings/models") {
      await gate;
    }
    return daemon.fetch(input, init);
  };
  return { fetch, release };
}

/** A fetch whose reads of the model folders fail, as a daemon that cannot read them does. */
function failFolders(daemon: FakeDaemon): FetchOf {
  return async (input, init) => {
    if (new URL(input, "http://localhost").pathname === "/api/v1/settings/models") {
      const body = { error: { code: "internal", message: "The folders could not be read.", detail: {} } };
      return new Response(JSON.stringify(body), { status: 500, headers: { "Content-Type": "application/json" } });
    }
    return daemon.fetch(input, init);
  };
}

/** Signs in to a daemon whose requests go through the given fetch. */
async function signedInWith(daemon: FakeDaemon, fetch: FetchOf): Promise<TestApi> {
  window.localStorage.setItem(SESSION_KEY, daemon.newSession());
  const made = testApi(daemon, { fetch });
  made.api.start();
  await settleUntil(() => made.api.session.getState().kind === "signedIn" && made.api.stream.status() === "open");
  return made;
}

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** A daemon whose meta lists the Hub client, as a daemon with the Hub does. */
function hubDaemon(): FakeDaemon {
  const daemon = new FakeDaemon();
  daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "hub"] };
  return daemon;
}

/** A daemon whose meta lists the Hub client and the download manager. */
function downloadDaemon(): FakeDaemon {
  const daemon = hubDaemon();
  daemon.meta = { ...daemon.meta, features: [...daemon.meta.features, "downloads"] };
  return daemon;
}

/**
 * Renders the Discover tab signed in to a fake daemon, through the given fetch
 * when there is one, at the given address. It returns the history of the
 * address: each entry is one path with its query.
 */
async function renderDiscover(daemon = hubDaemon(), fetch?: FetchOf, path = "/discover") {
  current = fetch === undefined ? await signedInApi(daemon) : await signedInWith(daemon, fetch);
  const location = memoryLocation({ path, record: true });
  const result = render(
    <Router hook={location.hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Discover />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  return { ...result, history: location.history ?? [] };
}

/** Types a search, presses Search, and waits for the one result of the fake Hub. */
async function searchOnce(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("button", { name: "Search" }));
  await screen.findByRole("button", { name: "mapleworks/heron-7b-gguf" });
}

describe("Discover tab", () => {
  test("asks the Hub nothing until the user searches", async () => {
    const daemon = hubDaemon();
    await renderDiscover(daemon);
    expect(screen.getByRole("search", { name: "Search the Hub" })).toBeInTheDocument();
    expect(screen.getByText("No search yet")).toBeInTheDocument();
    expect(daemon.hubRequests).toEqual([]);
  });

  test("searches with the text and the filters, and lists the results", async () => {
    const daemon = hubDaemon();
    await renderDiscover(daemon);
    const user = userEvent.setup();

    await user.click(screen.getByRole("button", { name: "Search options" }));
    await user.type(screen.getByLabelText("Search text"), "  heron ");
    await user.click(screen.getByRole("radio", { name: "GGUF" }));
    await user.selectOptions(screen.getByLabelText("Task"), "Text generation");
    await searchOnce(user);

    const results = screen.getByRole("table", { name: "Repos on the Hugging Face Hub" });
    expect(within(results).getByRole("button", { name: "mapleworks/heron-7b-gguf" })).toBeInTheDocument();
    expect(within(results).getByText("GGUF", { selector: "span" })).toBeInTheDocument();
    expect(within(results).getByText("12,345")).toBeInTheDocument();

    expect(daemon.hubRequests).toHaveLength(1);
    const [request] = daemon.hubRequests;
    expect(request?.path).toBe("/api/v1/hub/search");
    expect(request?.query.get("q")).toBe("heron");
    expect(request?.query.get("format")).toBe("gguf");
    expect(request?.query.get("task")).toBe("text-generation");
    expect(request?.query.get("sort")).toBe("downloads");
  });

  test("opens a repo and shows its choices with their sizes, and no download control without the download manager", async () => {
    await renderDiscover();
    const user = userEvent.setup();
    await searchOnce(user);
    await user.click(screen.getByRole("button", { name: "mapleworks/heron-7b-gguf" }));

    const choices = await screen.findByRole("table", { name: "What this repo offers to download" });
    const text = (node: HTMLElement) => (node.textContent ?? "").replaceAll("\u00a0", " ");
    expect(text(choices)).toContain("Q4_K_M");
    expect(text(choices)).toContain("Q8_0");
    expect(text(choices)).toContain("4.7 GB");
    expect(text(choices)).toContain("7.6 GB");
    expect(screen.getAllByText("mmproj-F16.gguf")).toHaveLength(2);
    expect(screen.getByText("apache-2.0")).toBeInTheDocument();
    expect(screen.getByText("Downloads are unavailable. Demo mode includes no download client.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /download/i })).not.toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Heron 7B", level: 3 })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Back to the results" })).toHaveFocus();
  });

  test("draws the model card without script, pictures or links", async () => {
    const daemon = hubDaemon();
    daemon.hubCard = {
      present: true,
      text: [
        "<script>alert(1)</script>",
        "![A heron](https://example.com/heron.png)",
        "[the notes](https://example.com/notes)",
      ].join("\n\n"),
    };
    await renderDiscover(daemon);
    const user = userEvent.setup();
    await searchOnce(user);
    await user.click(screen.getByRole("button", { name: "mapleworks/heron-7b-gguf" }));

    const card = await screen.findByRole("region", { name: "Model card" });
    await within(card).findByText("A heron");
    expect(card.querySelector("script, img, a, iframe")).toBeNull();
    expect(within(card).getByText("A heron")).toBeInTheDocument();
    expect(within(card).getByText("(https://example.com/notes)")).toBeInTheDocument();
  });

  test("says when a gated repo has no token", async () => {
    const daemon = hubDaemon();
    daemon.hubRepo = { ...fakeHubRepo, gated: true, token_present: false };
    await renderDiscover(daemon);
    const user = userEvent.setup();
    await searchOnce(user);
    await user.click(screen.getByRole("button", { name: "mapleworks/heron-7b-gguf" }));

    expect(await screen.findByText("This repo is gated, and Spork found no Hub token")).toBeInTheDocument();
  });

  test("shows the message of the daemon when the search fails", async () => {
    const daemon = hubDaemon();
    daemon.refuseHub = { status: 429, code: "hub_rate_limited", message: "The Hub asks Spork to wait a while." };
    await renderDiscover(daemon);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Search" }));

    expect(await screen.findByText("The search did not work.")).toBeInTheDocument();
    expect(screen.getByText("The Hub asks Spork to wait a while.")).toBeInTheDocument();
  });

  test("says when a search finds nothing", async () => {
    const daemon = hubDaemon();
    daemon.hubResults = [];
    await renderDiscover(daemon);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Search" }));

    expect(await screen.findByText("No repo matches")).toBeInTheDocument();
  });

  test("goes back to the results without a new search", async () => {
    const daemon = hubDaemon();
    await renderDiscover(daemon);
    const user = userEvent.setup();
    await searchOnce(user);
    await user.click(screen.getByRole("button", { name: "mapleworks/heron-7b-gguf" }));
    await user.click(await screen.findByRole("button", { name: "Back to the results" }));

    expect(screen.getByRole("table", { name: "Repos on the Hugging Face Hub" })).toBeInTheDocument();
    expect(daemon.hubRequests.filter((request) => request.path === "/api/v1/hub/search")).toHaveLength(1);
  });

  test("an address with a repo opens that repo, also with a dot in its name", async () => {
    const daemon = hubDaemon();
    await renderDiscover(daemon, undefined, "/discover?repo=mapleworks/heron-7b.gguf");

    expect(await screen.findByRole("button", { name: "Back to the results" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "mapleworks/heron-7b.gguf", level: 2 })).toBeInTheDocument();
    expect(screen.queryByRole("search", { name: "Search the Hub" })).not.toBeInTheDocument();
    const reads = daemon.hubRequests.filter((request) => request.path === "/api/v1/hub/repo");
    expect(reads).toHaveLength(1);
    expect(reads[0]?.query.get("repo")).toBe("mapleworks/heron-7b.gguf");
    expect(daemon.hubRequests.some((request) => request.path === "/api/v1/hub/search")).toBe(false);
  });

  test("a repo that the Hub does not have says so, and Back to the results shows the search", async () => {
    const daemon = hubDaemon();
    daemon.refuseHub = { status: 404, code: "hub_not_found", message: "The Hub has no repo with this name." };
    const { history } = await renderDiscover(daemon, undefined, "/discover?repo=owner/missing");

    expect(await screen.findByText("The repo could not be read.")).toBeInTheDocument();
    expect(screen.getByText("The Hub has no repo with this name.")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "owner/missing", level: 2 })).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Back to the results" }));
    expect(screen.getByRole("search", { name: "Search the Hub" })).toBeInTheDocument();
    expect(history).toEqual(["/models/discover"]);
  });

  test.each([
    [503, "hub_offline", "The Hub is not reachable."],
    [429, "hub_rate_limited", "The Hub asks Spork to wait a while."],
  ])("a name that is not a repo ID is never the heading, after %s %s", async (status, code, message) => {
    const daemon = hubDaemon();
    daemon.refuseHub = { status, code, message };
    await renderDiscover(daemon, undefined, "/discover?repo=a%20sentence%20with%20spaces");

    expect(await screen.findByText("The repo could not be read.")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Repo", level: 2 })).toBeInTheDocument();
    expect(document.body.textContent).not.toContain("a sentence with spaces");
  });

  test("the heading is Repo while a name that is not a repo ID is read", async () => {
    const daemon = hubDaemon();
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const fetch: FetchOf = async (input, init) => {
      if (new URL(input, "http://localhost").pathname === "/api/v1/hub/repo") {
        await gate;
      }
      return daemon.fetch(input, init);
    };
    await renderDiscover(daemon, fetch, "/discover?repo=a%20sentence%20with%20spaces");

    expect(await screen.findByText("Reading the repo")).toBeInTheDocument();
    expect(await screen.findByRole("heading", { name: "Repo", level: 2 })).toBeInTheDocument();
    expect(document.body.textContent).not.toContain("a sentence with spaces");

    release();
    await waitFor(() => expect(screen.queryByText("Reading the repo")).not.toBeInTheDocument());
    expect(screen.getByRole("heading", { name: "Repo", level: 2 })).toBeInTheDocument();
    expect(document.body.textContent).not.toContain("a sentence with spaces");
  });

  test("one line says when Spork asks the Hub", async () => {
    await renderDiscover(hubDaemon());

    expect(
      screen.getByText(
        "Spork sends the search text and the filters to the Hugging Face Hub when you press Search, and the name of a repo when you open it.",
      ),
    ).toBeInTheDocument();
    expect(document.body.textContent).not.toContain("Spork asks the Hub when");
  });

  test("a name that the daemon refuses is not the heading: the heading is Repo, and the message and Back to the results are there", async () => {
    const daemon = hubDaemon();
    daemon.refuseHub = { status: 400, code: "invalid_request", message: "A repo name is an owner and a name, with no spaces." };
    await renderDiscover(daemon, undefined, "/discover?repo=a%20sentence%20with%20spaces");

    expect(await screen.findByText("A repo name is an owner and a name, with no spaces.")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Repo", level: 2 })).toBeInTheDocument();
    // The refusal changes the heading only: the way back keeps the focus that it got when the view opened.
    expect(screen.getByRole("button", { name: "Back to the results" })).toHaveFocus();
    expect(document.body.textContent).not.toContain("a sentence with spaces");
  });

  test("an address with a repo and no Hub client shows the notice of the search", async () => {
    const daemon = new FakeDaemon();
    await renderDiscover(daemon, undefined, "/discover?repo=owner/model");

    expect(await screen.findByText("Hub search is not available")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Back to the results" })).not.toBeInTheDocument();
    expect(daemon.hubRequests).toEqual([]);
  });

  test("says that the Hub is not available without the Hub client", async () => {
    const daemon = new FakeDaemon();
    await renderDiscover(daemon);

    expect(await screen.findByText("Hub search is not available")).toBeInTheDocument();
    expect(screen.queryByRole("search", { name: "Search the Hub" })).not.toBeInTheDocument();
    expect(daemon.hubRequests).toEqual([]);
  });

  test("downloads a choice at the commit of the repo and lists it", async () => {
    const daemon = downloadDaemon();
    await renderDiscover(daemon);
    const user = userEvent.setup();
    await searchOnce(user);
    await user.click(screen.getByRole("button", { name: "mapleworks/heron-7b-gguf" }));
    await screen.findByRole("table", { name: "What this repo offers to download" });
    const [first] = screen.getAllByRole("button", { name: "Download" });
    if (!first) {
      throw new Error("the repo view shows no Download button");
    }
    await user.click(first);

    expect(await screen.findByText("Added to the download list")).toBeInTheDocument();
    const add = daemon.downloadRequests.find((request) => request.route === "POST /api/v1/hub/downloads");
    expect(add?.body).toEqual({
      repo: "mapleworks/heron-7b-gguf",
      revision: fakeHubRepo.commit,
      choice: "gguf:heron-7b-Q4_K_M.gguf",
    });
    const list = await screen.findByRole("table", { name: "Downloads from the Hugging Face Hub" });
    expect(await within(list).findByText("Waiting")).toBeInTheDocument();
    expect(await screen.findByText("In the download list")).toBeInTheDocument();
  });

  test("with no main folder, the notice shows and each Download is off with its reason", async () => {
    const daemon = downloadDaemon();
    daemon.modelFolders = { dir: "", extra_dirs: [] };
    await renderDiscover(daemon);
    expect(await screen.findByText("Choose a folder for models before you download.")).toBeInTheDocument();
    expect(screen.getAllByRole("link", { name: "Choose a folder for models" })[0]).toHaveAttribute("href", "/models#folders");
    const user = userEvent.setup();
    await searchOnce(user);
    await user.click(screen.getByRole("button", { name: "mapleworks/heron-7b-gguf" }));

    const downloads = await screen.findAllByRole("button", { name: "Download" });
    expect(downloads.length).toBeGreaterThan(0);
    for (const button of downloads) {
      expect(button).toBeDisabled();
    }
    expect(screen.getAllByText("Choose a main folder for models first.").length).toBeGreaterThan(0);
    expect(downloads[0]).toHaveAccessibleDescription("Choose a main folder for models first. Choose a folder for models");
  });

  test("while the folder settings are read, each Download is off and gives no reason yet", async () => {
    const daemon = downloadDaemon();
    const held = holdFolders(daemon);
    await renderDiscover(daemon, held.fetch);
    expect(screen.queryByText("Choose a folder for models before you download.")).not.toBeInTheDocument();
    const user = userEvent.setup();
    await searchOnce(user);
    await user.click(screen.getByRole("button", { name: "mapleworks/heron-7b-gguf" }));
    const downloads = await screen.findAllByRole("button", { name: "Download" });
    for (const button of downloads) {
      expect(button).toBeDisabled();
    }
    expect(screen.queryByText("Choose a main folder for models first.")).not.toBeInTheDocument();
    held.release();
    await waitFor(() => {
      for (const button of screen.getAllByRole("button", { name: "Download" })) {
        expect(button).toBeEnabled();
      }
    });
  });

  test("a failed folder read leaves each Download on, and the daemon answers the press", async () => {
    const daemon = downloadDaemon();
    await renderDiscover(daemon, failFolders(daemon));
    const user = userEvent.setup();
    await searchOnce(user);
    await user.click(screen.getByRole("button", { name: "mapleworks/heron-7b-gguf" }));
    await waitFor(() => {
      const downloads = screen.getAllByRole("button", { name: "Download" });
      expect(downloads.length).toBeGreaterThan(0);
      for (const button of downloads) {
        expect(button).toBeEnabled();
      }
    });
    expect(screen.queryByText("Choose a main folder for models first.")).not.toBeInTheDocument();
  });

  test("a closed Search options shows how many of its values differ from the defaults", async () => {
    await renderDiscover(hubDaemon());
    const user = userEvent.setup();
    const options = screen.getByRole("button", { name: "Search options" });
    expect(screen.queryByText(/^\d+ changed$/)).not.toBeInTheDocument();
    await user.click(options);
    await user.click(screen.getByRole("radio", { name: "GGUF" }));
    await user.selectOptions(screen.getByRole("combobox", { name: "Task" }), "text-generation");
    expect(screen.getByText("2 changed")).toBeInTheDocument();
    await user.click(options);
    expect(options).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByText("2 changed")).toBeInTheDocument();
  });

  test("with a folder and no engine, the line links to Engines", async () => {
    const daemon = hubDaemon();
    daemon.engines = [];
    await renderDiscover(daemon);
    expect(
      await screen.findByText("These models need an engine to run. Install Basalt on the Engines tab."),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open Engines" })).toHaveAttribute("href", "/models/engines");
    expect(screen.queryByText("Choose a folder for models before you download.")).not.toBeInTheDocument();
  });

  test("Search options is closed, and opens to its three fields", async () => {
    await renderDiscover(hubDaemon());
    const user = userEvent.setup();
    const options = screen.getByRole("button", { name: "Search options" });
    expect(options).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("combobox", { name: "Task" })).not.toBeInTheDocument();
    await user.click(options);
    expect(screen.getByRole("radio", { name: "GGUF" })).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Task" })).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Order" })).toBeInTheDocument();
  });

  test("Search options stays open while a value differs from its default", async () => {
    await renderDiscover(hubDaemon());
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Search options" }));
    await user.click(screen.getByRole("radio", { name: "GGUF" }));
    expect(screen.getByRole("button", { name: "Search options" })).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByRole("radio", { name: "GGUF" })).toBeChecked();
  });

  test("Downloads comes first while it holds an item", async () => {
    const daemon = downloadDaemon();
    daemon.hubDownloads = [fakeDownload({ state: "running" })];
    await renderDiscover(daemon);
    const list = await screen.findByRole("table", { name: "Downloads from the Hugging Face Hub" });
    const search = screen.getByRole("search", { name: "Search the Hub" });
    expect(list.compareDocumentPosition(search) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  test("offers no download of a choice that misses a part", async () => {
    const daemon = downloadDaemon();
    const [choice] = fakeHubRepo.choices;
    if (!choice) {
      throw new Error("the fake repo has no choice");
    }
    daemon.hubRepo = { ...fakeHubRepo, choices: [{ ...choice, complete: false }] };
    await renderDiscover(daemon);
    const user = userEvent.setup();
    await searchOnce(user);
    await user.click(screen.getByRole("button", { name: "mapleworks/heron-7b-gguf" }));

    expect(await screen.findByRole("button", { name: "Download" })).toBeDisabled();
    expect(screen.getByText("Parts are missing, so Spork cannot download this choice.")).toBeInTheDocument();
  });
});
