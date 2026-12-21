import { render, screen, within } from "@testing-library/react";
import { describe, expect, test } from "vitest";

import { Table, TBody, TD, TH, THead, TR } from "./Table";

const columns = ["Model", "Size, GB", "Action"] as const;

// A table of items with an action, as the pages use it.
function Models({ stack }: { readonly stack: boolean }) {
  return (
    <Table caption="Sample models" stack={stack}>
      <THead>
        <TR>
          <TH>Model</TH>
          <TH numeric>Size, GB</TH>
          <TH>
            <span className="visually-hidden">Action</span>
          </TH>
        </TR>
      </THead>
      <TBody>
        <TR>
          <TH scope="row" label="Model">
            sample-code-7b
          </TH>
          <TD numeric label="Size, GB">
            12.9
          </TD>
          <TD label="Action">
            <button type="button">Delete sample-code-7b</button>
          </TD>
        </TR>
        <TR>
          <TH scope="row" label="Model">
            sample-chat-12b
          </TH>
          <TD numeric label="Size, GB">
            19.6
          </TD>
          <TD label="Action">
            <button type="button">Delete sample-chat-12b</button>
          </TD>
        </TR>
      </TBody>
    </Table>
  );
}

/** Each value of the body has the column name of its cell, shown in the DOM. */
function expectLabelsInEachCell(table: HTMLElement): void {
  const body = within(table).getAllByRole("row").slice(1);
  expect(body).toHaveLength(2);
  for (const row of body) {
    const cells = Array.from(row.children);
    expect(cells).toHaveLength(columns.length);
    cells.forEach((cell, index) => {
      const label = cell.querySelector('[aria-hidden="true"]');
      expect(label, `label of column ${index}`).not.toBeNull();
      expect(label).toHaveTextContent(columns[index] ?? "");
    });
  }
}

describe("Table", () => {
  test("a stacked table gives each cell its column name and keeps the roles of a table", () => {
    render(<Models stack />);
    const table = screen.getByRole("table", { name: "Sample models" });
    expect(table).toHaveAttribute("role", "table");

    const header = within(table).getAllByRole("row")[0];
    expect(header).toHaveAttribute("role", "row");
    expect(within(table).getAllByRole("columnheader")).toHaveLength(3);
    expect(within(table).getAllByRole("rowheader", { name: "sample-code-7b" })).toHaveLength(1);
    expect(within(table).getAllByRole("cell")).toHaveLength(4);
    expectLabelsInEachCell(table);
    // The head and the body are blocks in a stacked table, so they keep their roles too.
    expect(table.querySelector("thead")).toHaveAttribute("role", "rowgroup");
    expect(table.querySelector("tbody")).toHaveAttribute("role", "rowgroup");
  });

  test("a stacked table keeps the names of its rows and cells for a screen reader", () => {
    render(<Models stack />);
    const table = screen.getByRole("table", { name: "Sample models" });
    // The labels are hidden from a screen reader, so a value has its own name.
    expect(within(table).getByRole("cell", { name: "12.9" })).toBeInTheDocument();
    expect(within(table).getByRole("button", { name: "Delete sample-chat-12b" })).toBeInTheDocument();
  });

  test("a table without stack is unchanged", () => {
    render(<Models stack={false} />);
    const table = screen.getByRole("table", { name: "Sample models" });
    expect(table).not.toHaveAttribute("role");
    for (const row of within(table).getAllByRole("row")) {
      expect(row).not.toHaveAttribute("role");
    }
    expectLabelsInEachCell(table);
    expect(within(table).getByRole("cell", { name: "19.6" })).toBeInTheDocument();
    expect(table.querySelector("thead")).not.toHaveAttribute("role");
    expect(table.querySelector("tbody")).not.toHaveAttribute("role");
  });

  test("an empty value shows no label above it", () => {
    render(
      <Table caption="Sample downloads" stack>
        <THead>
          <TR>
            <TH>Model</TH>
            <TH>Actions</TH>
          </TR>
        </THead>
        <TBody>
          <TR>
            <TH scope="row" label="Model">sample-code-7b</TH>
            <TD label="Actions">{null}</TD>
          </TR>
        </TBody>
      </Table>,
    );
    const table = screen.getByRole("table", { name: "Sample downloads" });
    const cell = within(table).getByRole("cell");
    expect(cell.querySelector('[aria-hidden="true"]')).toBeNull();
    expect(cell).toHaveTextContent("");
  });
});
