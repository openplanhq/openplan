import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import ErrorPanel from "./ErrorPanel";

// A failed run's panel (RunDetailScreen) shows output with its details behind
// Show details, as a record that is not announced. These are the other
// combinations, which no screen uses yet (#540).
describe("ErrorPanel", () => {
  it("shows what failed printed before the server's words when the details are open", () => {
    render(<ErrorPanel title="Plan failed" output="Error: Invalid region" details="template run activity failed" />);

    expect(screen.getByRole("alert")).toHaveTextContent(/Error: Invalid region.*template run activity failed/);
  });

  it("is announced when it shows what failed printed, unless told it is a record", () => {
    render(<ErrorPanel title="Plan failed" output="Error: Invalid region" />);

    expect(screen.getByRole("alert")).toHaveTextContent("Error: Invalid region");
  });
});
