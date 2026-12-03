import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { TableCell, TableRow } from "@/components/ui/table";
import DataTable from "./DataTable";

// jsdom lays nothing out, so each test sets the scroll geometry itself:
// every element reports it, and only the table's frame reads it. The runs
// table's numbers at 1024: 606px of table in a 525px frame, 81px to scroll.
let geometry = { scrollWidth: 0, clientWidth: 0, scrollLeft: 0 };
const OVERFLOWING = { scrollWidth: 606, clientWidth: 525, scrollLeft: 0 };

beforeEach(() => {
  geometry = { scrollWidth: 0, clientWidth: 0, scrollLeft: 0 };
  for (const key of ["scrollWidth", "clientWidth", "scrollLeft"] as const) {
    vi.spyOn(Element.prototype, key, "get").mockImplementation(() => geometry[key]);
  }
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

function renderRuns() {
  return render(
    <DataTable columns={["w-30", undefined]} pinFirstColumn label="Runs">
      <TableRow>
        <TableCell>#1</TableCell>
        <TableCell>Grace</TableCell>
      </TableRow>
    </DataTable>
  );
}

function frame() {
  return screen.getByRole("region", { name: "Runs" });
}

/** Scrolls the frame to scrollLeft, as a person dragging it would. */
function scrollTo(scrollLeft: number) {
  geometry.scrollLeft = scrollLeft;
  fireEvent.scroll(frame());
}

describe("DataTable without a label", () => {
  it("takes no tab stop and names no region, even while it scrolls", () => {
    // The tables that pass no label (stacks preview, variables, revisions,
    // plan changes) keep their tab order as it was.
    geometry = { ...OVERFLOWING };
    const { container } = render(
      <DataTable columns={["w-30", undefined]}>
        <TableRow>
          <TableCell>#1</TableCell>
          <TableCell>Grace</TableCell>
        </TableRow>
      </DataTable>
    );

    expect(screen.queryByRole("region")).not.toBeInTheDocument();
    expect(container.querySelector("[tabindex]")).toBeNull();
  });
});

describe("DataTable with a pinned first column", () => {
  it("neither shades nor takes a tab stop while the table fits", () => {
    const { container } = renderRuns();

    expect(screen.queryByRole("region")).not.toBeInTheDocument();
    expect(container.querySelector("[data-more], [data-scrolled], [tabindex]")).toBeNull();
  });

  it("shades the cut edge while more of the table is to the right", () => {
    geometry = { ...OVERFLOWING };
    renderRuns();

    expect(frame()).toHaveAttribute("data-more");
    expect(frame()).not.toHaveAttribute("data-scrolled");
    expect(frame()).toHaveAttribute("tabindex", "0");
  });

  it("shades the pinned column once scrolled", () => {
    geometry = { ...OVERFLOWING };
    renderRuns();

    scrollTo(30);

    expect(frame()).toHaveAttribute("data-scrolled");
    expect(frame()).toHaveAttribute("data-more");
  });

  it("drops the cut-edge shade at the end, a fraction short included", () => {
    // Browser zoom leaves scrollLeft a fraction short of the true end.
    geometry = { ...OVERFLOWING };
    renderRuns();

    scrollTo(80.5);

    expect(frame()).toHaveAttribute("data-scrolled");
    expect(frame()).not.toHaveAttribute("data-more");
  });

  it("measures again when the frame resizes", () => {
    // The callback is reachable only once something is observed, so a frame
    // that is never observed never re-measures here either.
    let resized = () => {};
    vi.stubGlobal(
      "ResizeObserver",
      class {
        callback: () => void;
        constructor(callback: () => void) {
          this.callback = callback;
        }
        observe() {
          resized = this.callback;
        }
        unobserve() {}
        disconnect() {}
      }
    );
    renderRuns();
    expect(screen.queryByRole("region")).not.toBeInTheDocument();

    geometry = { ...OVERFLOWING };
    act(() => resized());

    expect(frame()).toHaveAttribute("data-more");
  });
});
