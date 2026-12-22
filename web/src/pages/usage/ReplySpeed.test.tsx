import { render, screen } from "@testing-library/react";
import { describe, expect, test } from "vitest";

import { PrefsProvider } from "../../app/prefs";
import { ReplySpeed } from "./ReplySpeed";
import speedCss from "./ReplySpeed.module.css?raw";

describe("ReplySpeed", () => {
  test("shows the number and the unit as two boxes, with one space between", () => {
    const { container } = render(
      <PrefsProvider>
        <ReplySpeed speed={45.3} />
      </PrefsProvider>,
    );
    expect(screen.getByText("45", { selector: "span" })).toBeInTheDocument();
    expect(screen.getByText("tok/s", { selector: "span" })).toBeInTheDocument();
    expect(container.textContent).toBe("45 tok/s");
  });

  test("shows None with no speed", () => {
    render(
      <PrefsProvider>
        <ReplySpeed speed={null} />
      </PrefsProvider>,
    );
    expect(screen.getByText("None")).toBeInTheDocument();
  });

  test("never breaks inside the number or inside the unit", () => {
    const rule = (selector: string) => new RegExp(String.raw`\.${selector} \{([^}]*)\}`).exec(speedCss)?.[1] ?? "";
    expect(rule("amount")).toMatch(/white-space:\s*nowrap/);
    expect(rule("unit")).toMatch(/white-space:\s*nowrap/);
  });
});
