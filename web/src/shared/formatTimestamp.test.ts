import { describe, expect, it, vi } from "vitest";
import { formatDateTime, formatDuration, formatExactTime, formatTimeOfDay, formatTimeSince } from "./formatTimestamp";

// The tests run in UTC (vite.config.ts).
const AT = "2026-03-14T05:21:09Z";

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

describe("formatTimeSince", () => {
  // Wednesday 2 December 2026, 17:29 UTC.
  const NOW = Date.parse("2026-12-02T17:29:00Z");
  const ago = (seconds: number) => new Date(NOW - seconds * 1000).toISOString();

  it("says just now within the first minute", () => {
    expect(formatTimeSince(ago(36), NOW)).toBe("just now");
    expect(formatTimeSince(ago(0), NOW)).toBe("just now");
  });

  it("says just now for a time up to five minutes ahead of the viewer's clock", () => {
    expect(formatTimeSince(ago(-(4 * 60 + 59)), NOW)).toBe("just now");
  });

  it("gives the date and time for a time further ahead, never 'in' something", () => {
    expect(formatTimeSince("2026-12-02T17:40:00Z", NOW)).toBe("2 Dec, 17:40");
  });

  it("counts whole minutes, rounding down, in the singular for one", () => {
    expect(formatTimeSince(ago(60), NOW)).toBe("1 minute ago");
    expect(formatTimeSince(ago(11 * 60 + 55), NOW)).toBe("11 minutes ago");
    expect(formatTimeSince(ago(59 * 60 + 59), NOW)).toBe("59 minutes ago");
  });

  // @openspec ui/every-page#in-the-last-six-days
  it("counts whole hours, rounding down, in the singular for one", () => {
    expect(formatTimeSince(ago(60 * 60), NOW)).toBe("1 hour ago");
    expect(formatTimeSince(ago(5 * 3600 + 26 * 60), NOW)).toBe("5 hours ago");
    expect(formatTimeSince(ago(23 * 3600 + 59 * 60), NOW)).toBe("23 hours ago");
  });

  it("counts elapsed minutes across midnight, not the calendar", () => {
    expect(formatTimeSince("2026-12-01T23:50:00Z", Date.parse("2026-12-02T00:10:00Z"))).toBe("20 minutes ago");
  });

  // @openspec ui/every-page#in-the-last-six-days
  it("says yesterday for the calendar day before today, once a day has passed", () => {
    expect(formatTimeSince("2026-12-01T16:12:08Z", NOW)).toBe("yesterday");
  });

  // @openspec ui/every-page#in-the-last-six-days
  it("counts calendar days up to six", () => {
    expect(formatTimeSince("2026-11-28T09:40:12Z", NOW)).toBe("4 days ago");
    expect(formatTimeSince("2026-11-26T09:00:00Z", NOW)).toBe("6 days ago");
    expect(formatTimeSince("2025-12-31T12:00:00Z", Date.parse("2026-01-02T09:00:00Z"))).toBe("2 days ago");
  });

  // @openspec ui/every-page#seven-days-ago-or-longer
  it("gives the day and month from a week on, this year", () => {
    expect(formatTimeSince("2026-11-13T15:30:51Z", NOW)).toBe("13 Nov");
  });

  // @openspec ui/every-page#seven-days-ago-or-longer
  it("adds the year to a date in another year", () => {
    expect(formatTimeSince("2025-12-26T12:00:00Z", Date.parse("2026-01-02T09:00:00Z"))).toBe("26 Dec 2025");
    expect(formatTimeSince("2025-03-03T11:05:19Z", NOW)).toBe("3 Mar 2025");
  });

  it("shows an unparseable value as it came", () => {
    expect(formatTimeSince("not a date", NOW)).toBe("not a date");
  });

  it("is just now at exactly five minutes ahead, and the date and time past that", () => {
    expect(formatTimeSince(ago(-300), NOW)).toBe("just now");
    expect(formatTimeSince(ago(-301), NOW)).toBe("2 Dec, 17:34");
  });

  it("turns to yesterday at exactly a day", () => {
    expect(formatTimeSince(ago(24 * 3600), NOW)).toBe("yesterday");
  });

  // Node re-reads TZ when it changes, and the config restores it after each
  // test. Only steps that format no date are asserted: the module's Intl
  // formatters keep the zone they were built in.
  it("counts days by the calendar in the viewer's zone, not in UTC", () => {
    vi.stubEnv("TZ", "Pacific/Auckland");

    // 22:00 on 1 December seen at 09:00 on 3 December, Auckland time.
    expect(formatTimeSince("2026-12-01T09:00:00Z", Date.parse("2026-12-02T20:00:00Z"))).toBe("2 days ago");
  });

  it("counts hours through a day the clocks went back, never zero days", () => {
    vi.stubEnv("TZ", "Europe/London");

    // 00:10 BST on 25 October 2026 seen at 23:10 GMT the same day: 24 hours,
    // with no midnight between them.
    expect(formatTimeSince("2026-10-24T23:10:00Z", Date.parse("2026-10-25T23:10:00Z"))).toBe("24 hours ago");
  });
});

describe("formatExactTime", () => {
  // @openspec ui/every-page#the-exact-time
  it("is the full day, then the time with its offset and in UTC", () => {
    expect(formatExactTime("2026-11-28T08:40:12Z", 60)).toEqual({
      day: "Saturday, 28 November 2026",
      time: "09:40:12 UTC+01:00 \u00b7 08:40:12 UTC"
    });
  });

  it("is one time in UTC when the viewer is in UTC", () => {
    expect(formatExactTime("2026-11-28T08:40:12Z", 0)).toEqual({ day: "Saturday, 28 November 2026", time: "08:40:12 UTC" });
  });

  it("writes a zone behind UTC with a minus sign", () => {
    expect(formatExactTime("2026-11-28T08:40:12Z", -300).time).toBe("03:40:12 UTC\u221205:00 \u00b7 08:40:12 UTC");
  });

  it("gives the viewer's own day when their zone has passed midnight", () => {
    expect(formatExactTime("2026-11-28T20:00:00Z", 330)).toEqual({
      day: "Sunday, 29 November 2026",
      time: "01:30:00 UTC+05:30 \u00b7 20:00:00 UTC"
    });
  });

  it("uses the viewer's own offset when none is given", () => {
    expect(formatExactTime("2026-11-28T08:40:12Z").time).toBe("08:40:12 UTC");
  });
});
