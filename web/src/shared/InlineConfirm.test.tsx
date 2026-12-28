import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Trash2 } from "lucide-react";
import { describe, expect, it, vi } from "vitest";
import InlineConfirm from "./InlineConfirm";

// The question asked before a delete, a destroy, ending a run or disconnecting
// AWS. Each screen tests when it asks and what it then does; how the question
// behaves is the same on all of them.
function renderQuestion({ onConfirm = () => {}, onCancel = () => {} } = {}) {
  return render(<InlineConfirm question="Delete Payments?" confirmLabel="Delete stack" confirmIcon={Trash2} onConfirm={onConfirm} onCancel={onCancel} />);
}

describe("InlineConfirm", () => {
  // @openspec ui/every-page#how-it-asks
  it("asks in the page itself, not in a dialog over it", () => {
    const { container } = renderQuestion();

    expect(container).toContainElement(screen.getByRole("group", { name: "Confirm" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  // @openspec ui/every-page#how-it-asks
  it("gives Cancel the focus, so a stray Enter cancels", async () => {
    const onConfirm = vi.fn();
    const onCancel = vi.fn();
    renderQuestion({ onConfirm, onCancel });

    await userEvent.keyboard("{Enter}");

    expect([onCancel.mock.calls.length, onConfirm.mock.calls.length]).toEqual([1, 0]);
  });

  // @openspec ui/every-page#how-it-asks
  it("cancels on Escape", async () => {
    const onCancel = vi.fn();
    renderQuestion({ onCancel });

    await userEvent.keyboard("{Escape}");

    expect(onCancel).toHaveBeenCalledTimes(1);
  });
});
