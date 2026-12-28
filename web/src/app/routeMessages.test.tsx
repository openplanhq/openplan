import { fireEvent, screen } from "@testing-library/react";
import type { ReactElement } from "react";
import { Route, Routes } from "react-router";
import { describe, expect, it, vi } from "vitest";
import { renderPage } from "../test/render";
import AccessDenied from "./AccessDenied";
import NotFound from "./NotFound";
import ServiceUnavailable from "./ServiceUnavailable";

// The pages that are only a message, each with its one way on.

describe("route messages", () => {
  // @openspec ui/every-page#a-page-your-role-doesnt-open
  // @openspec ui/every-page#a-stack-you-cant-see
  // @openspec ui/every-page#an-address-that-isnt-a-page
  it.each<[string, ReactElement]>([
    ["Page not found", <NotFound />],
    ["Not permitted", <AccessDenied />]
  ])("%s leads back to the stacks", (_, message) => {
    renderPage(
      <Routes>
        <Route path="/stacks" element={<p>the stacks</p>} />
        <Route path="*" element={message} />
      </Routes>,
      { url: "/stacks/gone" }
    );

    fireEvent.click(screen.getByRole("link", { name: "Back to stacks" }));

    expect(screen.getByText("the stacks")).toBeInTheDocument();
  });

  // @openspec ui/every-page#openplan-cant-answer-for-now
  it("Service unavailable loads the page again on Retry", () => {
    const location = { reload: vi.fn() };
    vi.stubGlobal("location", location);
    renderPage(<ServiceUnavailable />);

    fireEvent.click(screen.getByRole("button", { name: "Retry" }));

    expect(location.reload).toHaveBeenCalledTimes(1);
  });
});
