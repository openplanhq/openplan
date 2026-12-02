import { useSyncExternalStore } from "react";

// How often time since moves on. Its finest unit after "just now" is the
// minute, so a quarter of one keeps every label within 15 seconds of true.
const NOW_TICK_MS = 15_000;

// One clock for the whole page, not one timer per label: every label reads
// the same instant and moves on in the same render, so two rows never
// disagree about what time it is. It runs only while someone reads it and
// the page is visible, and catches up the moment the page is shown again.
let now = Date.now();
const listeners = new Set<() => void>();
let timer: ReturnType<typeof setInterval> | undefined;

function tick() {
  now = Date.now();
  listeners.forEach((listener) => listener());
}

function start() {
  if (timer === undefined && !document.hidden) {
    timer = setInterval(tick, NOW_TICK_MS);
  }
}

function stop() {
  clearInterval(timer);
  timer = undefined;
}

function onVisibilityChange() {
  if (document.hidden) {
    stop();
  } else {
    tick();
    start();
  }
}

function subscribe(listener: () => void) {
  if (listeners.size === 0) {
    // The first reader since the clock stopped gets the time now, not the
    // instant the last one left.
    now = Date.now();
    document.addEventListener("visibilitychange", onVisibilityChange);
    start();
  }
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0) {
      stop();
      document.removeEventListener("visibilitychange", onVisibilityChange);
    }
  };
}

function getSnapshot() {
  return now;
}

/** The time it is now, in epoch milliseconds, moving on every 15 seconds. */
export function useNow(): number {
  return useSyncExternalStore(subscribe, getSnapshot);
}
