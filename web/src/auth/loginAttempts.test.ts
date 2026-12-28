import { beforeEach, describe, expect, it, vi } from "vitest";

// The module keeps per-page-load state, so each page load is a fresh import.
// sessionStorage is what survives between them, as it does across a redirect.
async function loadPage() {
  vi.resetModules();
  return import("./loginAttempts");
}

const storageKey = "openplan.auth.loginAttempts";

beforeEach(() => {
  sessionStorage.clear();
});

describe("recordLoginAttempt", () => {
  it("counts the first sign-in as one", async () => {
    const page = await loadPage();

    expect(page.recordLoginAttempt()).toBe(1);
  });

  it("counts a double-clicked sign-in once", async () => {
    const page = await loadPage();
    page.recordLoginAttempt();

    expect(page.recordLoginAttempt()).toBe(1);
  });

  it("carries the count across the redirect's page load", async () => {
    (await loadPage()).recordLoginAttempt();

    expect((await loadPage()).recordLoginAttempt()).toBe(2);
  });

  it("reads a stored count that isn't a number as none", async () => {
    sessionStorage.setItem(storageKey, "lots");

    expect((await loadPage()).recordLoginAttempt()).toBe(1);
  });

  it("reads a negative stored count as none", async () => {
    sessionStorage.setItem(storageKey, "-5");

    expect((await loadPage()).recordLoginAttempt()).toBe(1);
  });

  it("still counts in memory when sessionStorage throws on access", async () => {
    vi.stubGlobal("sessionStorage", {
      getItem: () => {
        throw new DOMException("blocked", "SecurityError");
      }
    });
    const page = await loadPage();

    expect(page.recordLoginAttempt()).toBe(1);
  });

  it("still counts when sessionStorage refuses writes", async () => {
    vi.stubGlobal("sessionStorage", {
      getItem: () => null,
      setItem: () => {
        throw new DOMException("full", "QuotaExceededError");
      }
    });
    const page = await loadPage();

    expect(page.recordLoginAttempt()).toBe(1);
  });
});

describe("loginLoopDetected", () => {
  it("is false after two sign-ins", async () => {
    (await loadPage()).recordLoginAttempt();
    (await loadPage()).recordLoginAttempt();

    expect((await loadPage()).loginLoopDetected()).toBe(false);
  });

  // @openspec ui/sign-in#three-sign-ins-that-didnt-last
  it("is true once three sign-ins have each come back signed out", async () => {
    (await loadPage()).recordLoginAttempt();
    (await loadPage()).recordLoginAttempt();
    (await loadPage()).recordLoginAttempt();

    expect((await loadPage()).loginLoopDetected()).toBe(true);
  });
});

describe("clearLoginAttempts", () => {
  it("resets the stored count", async () => {
    sessionStorage.setItem(storageKey, "3");
    const page = await loadPage();

    page.clearLoginAttempts();

    expect(page.loginLoopDetected()).toBe(false);
  });

  it("lets this page load count a sign-in again", async () => {
    const page = await loadPage();
    page.recordLoginAttempt();

    page.clearLoginAttempts();

    expect(page.recordLoginAttempt()).toBe(1);
  });
});
