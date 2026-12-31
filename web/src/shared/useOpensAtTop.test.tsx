import { act, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Route, Routes, useNavigate, useParams } from "react-router";
import type { NavigateFunction } from "react-router";
import { renderPage } from "../test/render";
import { useOpensAtTop } from "./useOpensAtTop";

let go: NavigateFunction;

function Stack() {
  const { id } = useParams();
  useOpensAtTop(id);
  go = useNavigate();
  return <p>stack {id}</p>;
}

function List() {
  go = useNavigate();
  return <p>the list</p>;
}

// jsdom scrolls nothing, so what it is asked is all there is to see.
describe("useOpensAtTop", () => {
  const scrollTo = vi.fn();
  beforeEach(() => {
    vi.stubGlobal("scrollTo", scrollTo);
    renderPage(
      <Routes>
        <Route path="/list" element={<List />} />
        <Route path="/stacks/:id/*" element={<Stack />} />
      </Routes>,
      { url: "/list" }
    );
  });
  afterEach(() => {
    scrollTo.mockReset();
    vi.unstubAllGlobals();
  });

  it("scrolls to the top when the page is opened", () => {
    act(() => void go("/stacks/1"));

    expect(scrollTo).toHaveBeenCalledExactlyOnceWith(0, 0);
  });

  it("scrolls to the top when the same page opens on something else", () => {
    act(() => void go("/stacks/1"));
    scrollTo.mockReset();

    act(() => void go("/stacks/2"));

    expect(scrollTo).toHaveBeenCalledExactlyOnceWith(0, 0);
  });

  it("stays where it is while someone moves about in the page", () => {
    act(() => void go("/stacks/1"));
    scrollTo.mockReset();

    act(() => void go("/stacks/1/runs"));

    expect(scrollTo).not.toHaveBeenCalled();
  });

  it("leaves the browser's Back where it was", () => {
    act(() => void go("/stacks/1"));
    act(() => void go("/list"));
    scrollTo.mockReset();

    act(() => void go(-1));

    expect(screen.getByText("stack 1")).toBeInTheDocument();
    expect(scrollTo).not.toHaveBeenCalled();
  });
});
