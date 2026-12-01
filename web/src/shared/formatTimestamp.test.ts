import { describe, expect, it } from "vitest";
import { formatDateTime, formatDuration, formatTimeOfDay, formatTimestamp } from "./formatTimestamp";

// The tests run in UTC (vite.config.ts).
const AT = "2026-03-14T05:21:09Z";

describe("formatTimestamp", () => {
  it("is the day, short month and year", () => {
    expect(formatTimestamp(AT)).toBe("14 Mar 2026");
  });

  it("shows an unparseable value as it came", () => {
    expect(formatTimestamp("yesterday")).toBe("yesterday");
  });
});

describe("formatDateTime", () => {
  it("is the day, short month and 24-hour time, without the year", () => {
    expect(formatDateTime(AT)).toBe("14 Mar, 05:21");
  });

  it("shows an unparseable value as it came", () => {
    expect(formatDateTime("")).toBe("");
  });
});

describe("formatTimeOfDay", () => {
  it("is the 24-hour time to the second", () => {
    expect(formatTimeOfDay("2026-03-14T15:02:11Z")).toBe("15:02:11");
  });
});

describe("formatDuration", () => {
  it("is 0s for no time at all", () => {
    expect(formatDuration(AT, AT)).toBe("0s");
  });

  it("is seconds under a minute, rounded down", () => {
    expect(formatDuration("2026-03-14T05:21:00Z", "2026-03-14T05:21:12.900Z")).toBe("12s");
  });

  it("is minutes and seconds under an hour", () => {
    // 4 × 60 + 5 = 245 seconds.
    expect(formatDuration("2026-03-14T05:00:00Z", "2026-03-14T05:04:05Z")).toBe("4m 5s");
  });

  it("is hours and minutes from an hour", () => {
    expect(formatDuration("2026-03-14T05:00:00Z", "2026-03-14T06:02:59Z")).toBe("1h 2m");
  });

  it("is empty when the end comes first", () => {
    expect(formatDuration("2026-03-14T05:00:01Z", "2026-03-14T05:00:00Z")).toBe("");
  });

  it("is empty when either end is unreadable", () => {
    expect(formatDuration("soon", AT)).toBe("");
  });
});
