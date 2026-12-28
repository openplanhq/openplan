import { act, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import CopyButton from "./CopyButton";

function stubClipboard(writeText: (text: string) => Promise<void>) {
  const spy = vi.fn(writeText);
  vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText: spy } });
  return spy;
}

describe("CopyButton", () => {
  it("copies its value and says so", async () => {
    const writeText = stubClipboard(() => Promise.resolve());
    render(<CopyButton value="acme/infra/modules/vm" label="Copy repository and folder" />);

    await userEvent.click(screen.getByRole("button", { name: "Copy repository and folder" }));

    expect(writeText).toHaveBeenCalledWith("acme/infra/modules/vm");
    expect(await screen.findByRole("status")).toHaveTextContent("Copied");
  });

  it("says nothing and throws nothing when the clipboard refuses", async () => {
    stubClipboard(() => Promise.reject(new Error("not allowed")));
    render(<CopyButton value="acme/infra" label="Copy repository" />);

    await userEvent.click(screen.getByRole("button", { name: "Copy repository" }));

    expect(screen.getByRole("status")).toHaveTextContent("");
  });

  it("is reachable by keyboard", async () => {
    stubClipboard(() => Promise.resolve());
    render(<CopyButton value="acme/infra" label="Copy repository" />);

    await userEvent.tab();

    expect(screen.getByRole("button", { name: "Copy repository" })).toHaveFocus();
  });

  // @openspec ui/every-page#a-browser-that-cant-copy
  it("isn't there at all where the browser has no clipboard (plain http)", () => {
    vi.stubGlobal("navigator", { ...navigator, clipboard: undefined });

    render(<CopyButton value="acme/infra" label="Copy repository" />);

    expect(screen.queryByRole("button", { name: "Copy repository" })).not.toBeInTheDocument();
  });

  it("confirms a second copy made while the first is still showing", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    try {
      stubClipboard(() => Promise.resolve());
      render(<CopyButton value="acme/infra" label="Copy repository" />);
      const button = screen.getByRole("button", { name: "Copy repository" });

      await act(async () => fireEvent.click(button));
      act(() => vi.advanceTimersByTime(1000));
      await act(async () => fireEvent.click(button));
      act(() => vi.advanceTimersByTime(1000));

      expect(screen.getByRole("status")).toHaveTextContent("Copied");
    } finally {
      vi.useRealTimers();
    }
  });
});
