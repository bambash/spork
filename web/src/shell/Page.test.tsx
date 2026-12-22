import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test, vi } from "vitest";

import { PAGE_TITLE_ID, Page, PageActions } from "./Page";

/** True when `first` comes before `second` in the document. */
function comesBefore(first: Element, second: Element): boolean {
  return (first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0;
}

// The header of the page: the box that holds the title row and the controls.
function headerOf(title: HTMLElement): HTMLElement {
  const header = title.parentElement?.parentElement;
  if (!header) {
    throw new Error("the title has no header");
  }
  return header;
}

describe("Page", () => {
  test("has the title as its first heading, with the strapline beside it", () => {
    render(
      <Page title="Models" strapline="The pantry">
        <p>Content</p>
      </Page>,
    );
    const title = screen.getByRole("heading", { level: 1, name: "Models" });
    expect(title).toHaveAttribute("id", PAGE_TITLE_ID);
    // The app moves the focus to the title after a navigation.
    expect(title).toHaveAttribute("tabindex", "-1");
    expect(title.parentElement).toHaveTextContent("The pantry");
    expect(screen.getByText("Content")).toBeInTheDocument();
  });

  test("keeps the box for the controls empty when the page has none", () => {
    render(
      <Page title="Models" strapline="The pantry">
        <p>Content</p>
      </Page>,
    );
    // The style sheet hides the box while it is empty.
    const header = headerOf(screen.getByRole("heading", { level: 1 }));
    expect(header.lastElementChild).toBeEmptyDOMElement();
  });
});

describe("Page, bare", () => {
  test("a bare page keeps its title for a screen reader and shows no strapline", () => {
    render(
      <Page bare title="Chat" strapline="Talk">
        <p>Content</p>
      </Page>,
    );
    const title = screen.getByRole("heading", { level: 1, name: "Chat" });
    expect(title).toHaveAttribute("id", PAGE_TITLE_ID);
    expect(title).toHaveAttribute("tabindex", "-1");
    expect(title).toHaveClass("visually-hidden");
    expect(screen.queryByText("Talk")).not.toBeInTheDocument();
  });

  test("a bare page shows the controls of its page", async () => {
    const user = userEvent.setup();
    render(
      <Page bare title="Chat" strapline="Talk">
        <PageActions>
          <button type="button">Conversations</button>
        </PageActions>
        <p>Content</p>
      </Page>,
    );
    const button = screen.getByRole("button", { name: "Conversations" });
    await user.click(button);
    expect(comesBefore(button, screen.getByText("Content"))).toBe(true);
  });
});

describe("PageActions", () => {
  test("puts the controls of a page into its header, not into its content", () => {
    render(
      <Page title="Models" strapline="The pantry">
        <p>Content</p>
        <PageActions>
          <button type="button">Add a model</button>
        </PageActions>
      </Page>,
    );
    const title = screen.getByRole("heading", { level: 1 });
    const button = screen.getByRole("button", { name: "Add a model" });
    const content = screen.getByText("Content");
    expect(headerOf(title)).toContainElement(button);
    expect(content.parentElement).not.toContainElement(button);
  });

  test("puts them after the title and before the content, as the eye and Tab meet them", () => {
    render(
      <Page title="Models" strapline="The pantry">
        <a href="/models/sample">A link in the content</a>
        <PageActions>
          <button type="button">Add a model</button>
        </PageActions>
      </Page>,
    );
    const title = screen.getByRole("heading", { level: 1 });
    const button = screen.getByRole("button", { name: "Add a model" });
    const link = screen.getByRole("link", { name: "A link in the content" });
    expect(comesBefore(title, button)).toBe(true);
    expect(comesBefore(button, link)).toBe(true);
  });

  test("works from anywhere inside the page", () => {
    function Deep() {
      return (
        <section>
          <div>
            <PageActions>
              <button type="button">Refresh</button>
            </PageActions>
          </div>
        </section>
      );
    }
    render(
      <Page title="Doctor" strapline="Health inspection">
        <Deep />
      </Page>,
    );
    const header = headerOf(screen.getByRole("heading", { level: 1 }));
    expect(header).toContainElement(screen.getByRole("button", { name: "Refresh" }));
  });

  test("keeps the controls of two parts of a page in one row, in their order", () => {
    render(
      <Page title="Models" strapline="The pantry">
        <PageActions>
          <button type="button">Refresh</button>
        </PageActions>
        <PageActions>
          <button type="button">Add a model</button>
        </PageActions>
      </Page>,
    );
    const header = headerOf(screen.getByRole("heading", { level: 1 }));
    expect([...(header.lastElementChild?.children ?? [])].map((child) => child.textContent)).toEqual([
      "Refresh",
      "Add a model",
    ]);
  });

  test("keeps the controls working: a click reaches the handler of the page", async () => {
    const onClick = vi.fn();
    const user = userEvent.setup();
    render(
      <Page title="Models" strapline="The pantry">
        <PageActions>
          <button type="button" onClick={onClick}>
            Refresh
          </button>
        </PageActions>
      </Page>,
    );
    await user.click(screen.getByRole("button", { name: "Refresh" }));
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  test("takes the controls away when the page drops them", () => {
    function Sample({ busy }: { readonly busy: boolean }) {
      return (
        <Page title="Models" strapline="The pantry">
          {busy ? null : (
            <PageActions>
              <button type="button">Refresh</button>
            </PageActions>
          )}
        </Page>
      );
    }
    const { rerender } = render(<Sample busy={false} />);
    expect(screen.getByRole("button", { name: "Refresh" })).toBeInTheDocument();
    rerender(<Sample busy />);
    expect(screen.queryByRole("button", { name: "Refresh" })).not.toBeInTheDocument();
    expect(headerOf(screen.getByRole("heading", { level: 1 })).lastElementChild).toBeEmptyDOMElement();
  });

  test("shows nothing outside a page, because there is no header to hold it", () => {
    const { container } = render(
      <PageActions>
        <button type="button">Refresh</button>
      </PageActions>,
    );
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    expect(container).toBeEmptyDOMElement();
  });
});

describe("Page with an open part", () => {
  test("reads the open part after the title, for a screen reader only", () => {
    render(
      <Page title="Models" strapline="The menu" titlePart=": Discover">
        <p>Content</p>
      </Page>,
    );
    const title = screen.getByRole("heading", { level: 1, name: "Models: Discover" });
    expect(title).toHaveTextContent("Models");
    expect(title.querySelector(".visually-hidden")).toHaveTextContent(": Discover");
    expect(screen.getByText("The menu")).toBeInTheDocument();
  });

  test("shows only the title when there is no open part", () => {
    render(
      <Page title="Models" strapline="The pantry">
        <p>Content</p>
      </Page>,
    );
    expect(screen.getByRole("heading", { level: 1, name: "Models" }).querySelector(".visually-hidden")).toBeNull();
  });
});
