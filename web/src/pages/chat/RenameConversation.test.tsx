import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test, vi } from "vitest";

import { ApiError } from "../../api/errors";
import type { ConversationSummary } from "../../api/types.gen";
import { RenameConversation } from "./RenameConversation";

const chat: ConversationSummary = {
  id: "c-0000000000000001",
  title: "Soup recipe",
  model: "",
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-01-01T00:00:00Z",
  revision: 1,
};

function setup(onRename: (title: string) => Promise<void> = () => Promise.resolve()) {
  const onClose = vi.fn();
  const rename = vi.fn((_chat: ConversationSummary, title: string) => onRename(title));
  render(<RenameConversation asking={chat} onClose={onClose} onRename={rename} />);
  return { onClose, rename, field: screen.getByRole("textbox", { name: "Title" }) };
}

describe("RenameConversation", () => {
  test("starts with the title, and saves the cleaned title, then closes", async () => {
    const user = userEvent.setup();
    const { rename, onClose, field } = setup();
    expect(field).toHaveValue("Soup recipe");
    expect(field).toHaveFocus();

    await user.clear(field);
    await user.type(field, "  Soup for guests  {Enter}");

    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
    expect(rename).toHaveBeenCalledWith(chat, "Soup for guests");
  });

  test("Save sends the title too, and Cancel sends nothing", async () => {
    const user = userEvent.setup();
    const { rename, onClose, field } = setup();
    await user.type(field, " two");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
    expect(rename).toHaveBeenCalledWith(chat, "Soup recipe two");

    rename.mockClear();
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onClose).toHaveBeenCalledTimes(2);
    expect(rename).not.toHaveBeenCalled();
  });

  test("Escape cancels", async () => {
    const user = userEvent.setup();
    const { rename, onClose } = setup();
    await user.keyboard("{Escape}");
    expect(onClose).toHaveBeenCalled();
    expect(rename).not.toHaveBeenCalled();
  });

  test("an empty title is refused in the field, and nothing is sent", async () => {
    const user = userEvent.setup();
    const { rename, onClose, field } = setup();
    await user.clear(field);
    await user.type(field, "   {Enter}");

    expect(await screen.findByText("Write a title.")).toBeInTheDocument();
    expect(field).toHaveAttribute("aria-invalid", "true");
    expect(rename).not.toHaveBeenCalled();
    expect(onClose).not.toHaveBeenCalled();
  });

  test("a title of more than 200 characters is refused, and 200 is kept", async () => {
    const user = userEvent.setup();
    const { rename, field } = setup();
    await user.clear(field);
    await user.click(field);
    await user.paste("a".repeat(201));
    await user.keyboard("{Enter}");

    expect(await screen.findByText("Use 200 characters or fewer.")).toBeInTheDocument();
    expect(rename).not.toHaveBeenCalled();

    await user.clear(field);
    await user.click(field);
    await user.paste("b".repeat(200));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(rename).toHaveBeenCalledWith(chat, "b".repeat(200)));
  });

  test("a failed rename keeps the dialog open and says so", async () => {
    const user = userEvent.setup();
    const { onClose, field } = setup(() => Promise.reject(new Error("The engine is busy.")));
    await user.type(field, " two{Enter}");

    expect(await screen.findByText("The conversation was not renamed.")).toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole("dialog", { name: "Rename the conversation" })).toBeInTheDocument();
  });

  test("a conversation that another window changed says why", async () => {
    const user = userEvent.setup();
    const { field } = setup(() =>
      Promise.reject(new ApiError(409, "chat_revision_stale", "The conversation changed. Load it again.", {})),
    );
    await user.type(field, " two{Enter}");

    expect(await screen.findByText("The conversation was not renamed.")).toBeInTheDocument();
    expect(screen.getByText("This conversation changed in another window.")).toBeInTheDocument();
  });

  test("a store that is full gives its plain reason", async () => {
    const user = userEvent.setup();
    const { field } = setup(() => Promise.reject(new ApiError(409, "chat_store_full", "Full.", {})));
    await user.type(field, " two{Enter}");

    expect(await screen.findByText("The conversation was not renamed.")).toBeInTheDocument();
    expect(screen.getByText(/holds the most conversations/)).toBeInTheDocument();
  });

  test("a save that ends after its dialog closed, or after another opened, changes nothing in the dialog now open", async () => {
    const user = userEvent.setup();
    const other: ConversationSummary = { ...chat, id: "c-0000000000000002", title: "Other soup" };
    let finish: () => void = () => undefined;
    const onRename = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          finish = resolve;
        }),
    );
    const onClose = vi.fn();
    const { rerender } = render(<RenameConversation asking={chat} onClose={onClose} onRename={onRename} />);
    await user.type(screen.getByRole("textbox", { name: "Title" }), " two{Enter}");
    expect(onRename).toHaveBeenCalledTimes(1);

    rerender(<RenameConversation asking={null} onClose={onClose} onRename={onRename} />);
    rerender(<RenameConversation asking={other} onClose={onClose} onRename={onRename} />);
    const field = screen.getByRole("textbox", { name: "Title" });
    await user.clear(field);
    await user.type(field, "Typed for the other one");
    finish();
    await Promise.resolve();

    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole("textbox", { name: "Title" })).toHaveValue("Typed for the other one");
    expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
  });
});
