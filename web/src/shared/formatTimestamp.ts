// openplan's dates and times. The locale is pinned so the rendered string
// does not change with the runner's or the viewer's locale: a fixed format is
// the point, not localisation. Time since takes "now" as an argument, so a
// test pins the clock instead of depending on when it runs.
const FORMATTER = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "short",
  year: "numeric"
});

// An unparseable value yields NaN, and formatting that throws a RangeError.
// Showing the raw string beats taking the screen down over a bad timestamp.
function formatWith(formatter: Intl.DateTimeFormat, isoTimestamp: string): string {
  const parsed = new Date(isoTimestamp);
  return Number.isNaN(parsed.getTime()) ? isoTimestamp : formatter.format(parsed);
}

// The day, short month and year: "14 Mar 2026". Time since uses it for an
// earlier year; every other date in the product reads as time since.
export function formatTimestamp(isoTimestamp: string): string {
  return formatWith(FORMATTER, isoTimestamp);
}

const DATE_TIME_FORMATTER = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "short",
  hour: "2-digit",
  minute: "2-digit",
  hourCycle: "h23"
});

// Day, month and time without the year, for events that are usually recent,
// such as runs: "21 Sep, 05:21". In the viewer's time zone; render it inside a
// <time dateTime> so the exact instant is still there to read.
export function formatDateTime(isoTimestamp: string): string {
  return formatWith(DATE_TIME_FORMATTER, isoTimestamp);
}

const TIME_FORMATTER = new Intl.DateTimeFormat("en-GB", {
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hourCycle: "h23"
});

// The time alone, to the second, for steps under a header that already gives
// the day: "15:02:11". In the viewer's time zone, like formatDateTime.
export function formatTimeOfDay(isoTimestamp: string): string {
  return formatWith(TIME_FORMATTER, isoTimestamp);
}

// How long from one instant to the next, as CI systems print a step's time:
// "0s", "12s", "4m 5s", "1h 2m". Empty when either is unreadable or the end
// comes first, which says nothing rather than something wrong.
export function formatDuration(startIso: string, endIso: string): string {
  const milliseconds = new Date(endIso).getTime() - new Date(startIso).getTime();
  if (Number.isNaN(milliseconds) || milliseconds < 0) {
    return "";
  }
  const seconds = Math.floor(milliseconds / 1000);
  if (seconds < 60) {
    return `${seconds}s`;
  }
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) {
    return `${minutes}m ${seconds % 60}s`;
  }
  return `${Math.floor(minutes / 60)}h ${minutes % 60}m`;
}

const DAY_MS = 86_400_000;
// A server clock this far ahead of the viewer's still reads as just now.
const CLOCK_SKEW_MS = 5 * 60_000;

const DAY_MONTH_FORMATTER = new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short" });

function ago(count: number, unit: string): string {
  return `${count} ${unit}${count === 1 ? "" : "s"} ago`;
}

function startOfLocalDay(epochMs: number): number {
  const date = new Date(epochMs);
  return new Date(date.getFullYear(), date.getMonth(), date.getDate()).getTime();
}

// How long ago, at the precision that still matters at that age: just now,
// then minutes and hours of elapsed time, then calendar days in the viewer's
// zone (so yesterday is always the date before today), then the date from a
// week on, with its year when it isn't this year. Units round down: rounding
// up would date an event earlier than it happened. A time well ahead of the
// viewer's clock gets its date and time, never "in 3 hours" for something
// that already happened.
export function formatTimeSince(isoTimestamp: string, now: number): string {
  const at = new Date(isoTimestamp).getTime();
  if (Number.isNaN(at)) {
    return isoTimestamp;
  }
  if (at - now > CLOCK_SKEW_MS) {
    return formatDateTime(isoTimestamp);
  }
  const minutes = Math.floor((now - at) / 60_000);
  if (minutes < 1) {
    return "just now";
  }
  if (minutes < 60) {
    return ago(minutes, "minute");
  }
  // Rounded, so a day that DST made 23 or 25 hours long still counts as one.
  const days = Math.round((startOfLocalDay(now) - startOfLocalDay(at)) / DAY_MS);
  // The day the clocks go back has 25 hours, so a whole day can pass inside
  // it: that stays in hours until midnight, never "0 days ago".
  if (minutes < 24 * 60 || days === 0) {
    return ago(Math.floor(minutes / 60), "hour");
  }
  if (days === 1) {
    return "yesterday";
  }
  if (days < 7) {
    return ago(days, "day");
  }
  return new Date(at).getFullYear() === new Date(now).getFullYear() ? DAY_MONTH_FORMATTER.format(at) : formatTimestamp(isoTimestamp);
}

// Both format a shifted instant in UTC, so the viewer's offset is an argument
// rather than whatever zone the process runs in.
const FULL_DAY_FORMATTER = new Intl.DateTimeFormat("en-GB", {
  weekday: "long",
  day: "numeric",
  month: "long",
  year: "numeric",
  timeZone: "UTC"
});
const UTC_CLOCK_FORMATTER = new Intl.DateTimeFormat("en-GB", {
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hourCycle: "h23",
  timeZone: "UTC"
});

function formatOffset(offsetMinutes: number): string {
  const sign = offsetMinutes < 0 ? "\u2212" : "+";
  const minutes = Math.abs(offsetMinutes);
  return `UTC${sign}${String(Math.floor(minutes / 60)).padStart(2, "0")}:${String(minutes % 60).padStart(2, "0")}`;
}

// The exact instant behind a time since: the viewer's full day, then the
// time to the second in their zone with its offset and in UTC, the clock
// cloud and Terraform logs keep: "09:40:12 UTC+01:00 · 08:40:12 UTC". In UTC
// the two would repeat each other, so it's one.
export function formatExactTime(
  isoTimestamp: string,
  offsetMinutes = -new Date(isoTimestamp).getTimezoneOffset()
): { day: string; time: string } {
  const at = new Date(isoTimestamp);
  if (Number.isNaN(at.getTime())) {
    return { day: isoTimestamp, time: "" };
  }
  const local = new Date(at.getTime() + offsetMinutes * 60_000);
  const utc = `${UTC_CLOCK_FORMATTER.format(at)} UTC`;
  return {
    day: FULL_DAY_FORMATTER.format(local),
    time: offsetMinutes === 0 ? utc : `${UTC_CLOCK_FORMATTER.format(local)} ${formatOffset(offsetMinutes)} \u00b7 ${utc}`
  };
}
