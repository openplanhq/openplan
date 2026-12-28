import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { buildMe } from "../../test/builders";
import { renderPage } from "../../test/render";
import NoAccess from "./NoAccess";

const COMPOSE = "docker compose -p openplan exec api openplan-api make-admin user-1";
const KUBERNETES = "kubectl -n openplan exec deployment/openplan-api -- openplan-api make-admin user-1";

// The part for whoever runs the server, opened.
function openServerPart() {
  fireEvent.click(screen.getByText("I run the server openplan is on"));
}

describe("NoAccess", () => {
  // @openspec ui/stacks#someone-with-no-role
  it("says there is no access, and whom to ask", () => {
    renderPage(<NoAccess me={buildMe({ email: "ada@example.com" })} />);

    expect(screen.getByRole("heading", { name: "You don't have access to any stacks" })).toBeInTheDocument();
    expect(
      screen.getByText("You're signed in as ada@example.com. Ask an openplan admin, or an owner of the stack you need, for access. Then reload this page.")
    ).toBeInTheDocument();
  });

  it("names someone without an email", () => {
    renderPage(<NoAccess me={buildMe({ display_name: "Ada Lovelace", email: "" })} />);

    expect(screen.getByText(/^You're signed in as Ada Lovelace\./)).toBeInTheDocument();
  });

  // @openspec ui/stacks#whoever-runs-the-server
  it("keeps the lines for the server closed until someone opens them", () => {
    renderPage(<NoAccess me={buildMe()} />);

    // The page holds them, which is what a browser's find looks through, but doesn't show them.
    expect(screen.getByText(COMPOSE)).not.toBeVisible();
    expect(screen.getByText(KUBERNETES)).not.toBeVisible();
  });

  // @openspec ui/stacks#whoever-runs-the-server
  it("shows the whole line for Compose and for Kubernetes, with the person's id", () => {
    renderPage(<NoAccess me={buildMe({ sub: "user-1" })} />);

    openServerPart();

    expect(screen.getByText(COMPOSE)).toBeVisible();
    expect(screen.getByText(KUBERNETES)).toBeVisible();
  });

  it("says there is nothing to install", () => {
    renderPage(<NoAccess me={buildMe()} />);

    openServerPart();

    expect(screen.getByText(/There is nothing to install/)).toBeVisible();
  });

  it("never shows the command without what runs it", () => {
    renderPage(<NoAccess me={buildMe()} />);

    openServerPart();

    // Only the two whole lines name it.
    expect(screen.getAllByText(/make-admin/).map((line) => line.textContent)).toEqual([COMPOSE, KUBERNETES]);
  });

  it.each([
    ["Copy the Docker Compose line", COMPOSE],
    ["Copy the Kubernetes line", KUBERNETES]
  ])("%s puts exactly that line on the clipboard", (name, line) => {
    const writeText = vi.fn(() => Promise.resolve());
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
    renderPage(<NoAccess me={buildMe()} />);
    openServerPart();

    fireEvent.click(screen.getByRole("button", { name }));

    expect(writeText).toHaveBeenCalledWith(line);
  });

  // @openspec ui/every-page#a-browser-that-cant-copy
  it("still shows the lines where the browser has no clipboard (plain http)", () => {
    vi.stubGlobal("navigator", { ...navigator, clipboard: undefined });
    renderPage(<NoAccess me={buildMe()} />);

    openServerPart();

    expect(screen.queryByRole("button", { name: /^Copy/ })).not.toBeInTheDocument();
    expect(screen.getByText(COMPOSE)).toBeVisible();
  });

  it("quotes an id a shell would read as more than a word", () => {
    renderPage(<NoAccess me={buildMe({ sub: "a$b'c" })} />);

    openServerPart();

    // 'a$b' then an escaped quote, then 'c': one word to a shell, a$b'c.
    expect(screen.getByText(String.raw`docker compose -p openplan exec api openplan-api make-admin 'a$b'\''c'`)).toBeVisible();
    expect(screen.getByText(String.raw`kubectl -n openplan exec deployment/openplan-api -- openplan-api make-admin 'a$b'\''c'`)).toBeVisible();
  });

  it("links to the docs for an install with other names", () => {
    renderPage(<NoAccess me={buildMe()} />);

    openServerPart();

    expect(screen.getByRole("link", { name: /^Find your line/ })).toHaveAttribute(
      "href",
      "https://github.com/openplanhq/openplan/blob/HEAD/docs/operations.md#make-someone-an-admin"
    );
  });
});
