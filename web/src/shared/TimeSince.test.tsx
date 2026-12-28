import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import TimeSince, { Timestamp } from "./TimeSince";

// Applied at 08:40:12 UTC on Saturday 28 November 2026; the tests run in UTC.
const AT = "2026-11-28T08:40:12Z";

describe("TimeSince", () => {
  beforeEach(() => {
    // Only the clock is fake: the tooltip keeps its own real timers.
    vi.useFakeTimers({ toFake: ["Date", "setInterval", "clearInterval"] });
    vi.setSystemTime(Date.parse("2026-12-02T17:29:00Z"));
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  // @openspec ui/every-page#in-the-last-six-days
  it("says how long ago, in a time element holding the instant", () => {
    render(<TimeSince at={AT} event="Applied" />);

    const time = screen.getByText("4 days ago");
    expect(time.tagName).toBe("TIME");
    expect(time).toHaveAttribute("datetime", AT);
  });

  // @openspec ui/every-page#the-exact-time
  it("shows the exact time when it takes keyboard focus", async () => {
    render(<TimeSince at={AT} event="Applied" />);

    await userEvent.tab();

    expect(screen.getByText("4 days ago")).toHaveFocus();
    expect(await screen.findByText("Applied Saturday, 28 November 2026")).toBeInTheDocument();
    expect(screen.getByText("08:40:12 UTC")).toBeInTheDocument();
  });

  it("gives a screen reader the event and the exact time, without opening the card", () => {
    render(<TimeSince at={AT} event="Applied" />);

    expect(screen.getByText("4 days ago")).toHaveAccessibleDescription("Applied Saturday, 28 November 2026, 08:40:12 UTC");
  });

  // @openspec ui/every-page#as-time-passes
  it("moves on as the page's clock ticks", () => {
    vi.setSystemTime(Date.parse(AT) + 50_000);
    render(<TimeSince at={AT} event="Applied" />);
    expect(screen.getByText("just now")).toBeInTheDocument();

    act(() => vi.advanceTimersByTime(15_000));

    expect(screen.getByText("1 minute ago")).toBeInTheDocument();
  });

  it("shows an unreadable instant as it came", () => {
    render(<TimeSince at="not a time" event="Applied" />);

    expect(screen.getByText("not a time")).toBeInTheDocument();
  });

  it("adds no focus stop of its own inside a control", async () => {
    render(
      <a href="/x">
        <TimeSince at={AT} event="Applied" insideControl />
      </a>
    );

    await userEvent.tab();

    expect(screen.getByRole("link")).toHaveFocus();
    expect(screen.getByText("4 days ago")).not.toHaveAttribute("tabindex");
    expect(screen.getByText("4 days ago")).not.toHaveAttribute("aria-describedby");
  });

  // @openspec ui/every-page#the-exact-time
  it("still shows the exact time on hover inside a control", async () => {
    render(
      <a href="/x">
        <TimeSince at={AT} event="Applied" insideControl />
      </a>
    );

    await userEvent.hover(screen.getByText("4 days ago"));

    expect(await screen.findByText("Applied Saturday, 28 November 2026")).toBeInTheDocument();
  });
});

describe("Timestamp", () => {
  // @openspec ui/every-page#the-exact-time
  it("shows the exact time behind an exact label", async () => {
    render(
      <Timestamp at={AT} event="Started">
        28 Nov, 08:40
      </Timestamp>
    );

    await userEvent.tab();

    expect(screen.getByText("28 Nov, 08:40")).toHaveFocus();
    expect(await screen.findByText("Started Saturday, 28 November 2026")).toBeInTheDocument();
  });
});
