import { render, screen, within } from "@testing-library/react";
import { describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { PLAIN_SPEECH_KEY, PrefsProvider } from "../app/prefs";
import { Home } from "./Home";

function renderHome() {
  const { hook } = memoryLocation({ path: "/" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <Home />
      </PrefsProvider>
    </Router>,
  );
}

describe("Home", () => {
  test("holds its sections, each with an empty state", () => {
    renderHome();
    const serving = screen.getByRole("region", { name: "Now serving" });
    expect(within(serving).getByText("Nothing is loaded.")).toBeInTheDocument();
    expect(within(serving).getByRole("link", { name: "Open Models" })).toHaveAttribute("href", "/models");

    const plate = screen.getByRole("region", { name: "The plate" });
    expect(within(plate).getByRole("group", { name: "GPU memory share" })).toHaveTextContent("No reading yet");
    expect(within(plate).getByRole("group", { name: "Windows RAM" })).toHaveTextContent("No reading yet");

    const attention = screen.getByRole("region", { name: "Needs attention" });
    expect(within(attention).getByText("Nothing to show yet.")).toBeInTheDocument();

    const grade = screen.getByRole("group", { name: "Health inspection" });
    expect(within(grade).getByText("Not inspected yet")).toBeInTheDocument();
    expect(within(grade).getByRole("link", { name: "Open Doctor" })).toHaveAttribute("href", "/doctor");

    const vitals = screen.getByRole("region", { name: "Vitals" });
    expect(within(vitals).getByText("No readings yet.")).toBeInTheDocument();
  });

  test("invents no number", () => {
    const { container } = renderHome();
    // The only figure is the zero at the start of each empty ruler.
    const figures = container.textContent?.match(/\d+/g) ?? [];
    expect(figures).toEqual(["0", "0"]);
    expect(screen.queryByRole("meter")).not.toBeInTheDocument();
    expect(screen.queryByRole("article")).not.toBeInTheDocument();
  });

  test("gives every part a heading of the same level, and the grade card names itself", () => {
    renderHome();
    expect(screen.getAllByRole("heading", { level: 2 }).map((heading) => heading.textContent)).toEqual([
      "Now serving",
      "The plate",
      "Needs attention",
      "Health inspection",
      "Vitals",
    ]);
    // No heading sits under another one: the page has no part inside a part.
    expect(screen.queryByRole("heading", { level: 3 })).not.toBeInTheDocument();
  });

  test("speaks plainly with plain speech", () => {
    window.localStorage.setItem(PLAIN_SPEECH_KEY, "1");
    renderHome();
    expect(screen.getByRole("region", { name: "Loaded models" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Memory" })).toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Doctor" })).toHaveTextContent("Doctor has not run yet");
    expect(screen.queryByText("Now serving")).not.toBeInTheDocument();
    expect(screen.queryByText("The plate")).not.toBeInTheDocument();
  });
});
