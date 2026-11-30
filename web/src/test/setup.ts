// Adds the DOM matchers (toBeInTheDocument, toBeDisabled, ...) to expect, and
// unmounts what a test rendered: without Vitest globals, Testing Library
// cannot register that cleanup itself.
import "@testing-library/jest-dom/vitest";
import { cleanup } from "@testing-library/react";
import { afterEach } from "vitest";

afterEach(cleanup);
