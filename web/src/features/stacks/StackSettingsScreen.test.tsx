import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { Link, Route, Routes, useLocation, useNavigate } from "react-router";
import { describe, expect, it } from "vitest";
import type { StackBlocker, StackTemplate } from "../../api/types";
import DeletedNote from "../../shared/DeletedNote";
import { buildStackTemplate, buildStackView } from "../../test/builders";
import { inTurn, json, noContent, problem, stubRoutes } from "../../test/fetch";
import { renderPage } from "../../test/render";
import StackSettingsScreen from "./StackSettingsScreen";

const STACK = "/v1/tenants/tenant-1/stacks/stack-1";

const vpc = buildStackTemplate({ id: "st-1", display_name: "vpc" });
const db = buildStackTemplate({ id: "st-2", display_name: "postgres" });

type Answer = Response | (() => Response | Promise<Response>);

const notFound = () => problem({ type: "about:blank", title: "Not Found", status: 404, detail: "The resource doesn't exist, or you can't see it." }, 404);

function inUse(...blockers: StackBlocker[]): Response {
  return problem(
    { type: "https://openplan.run/problems/stack-in-use", title: "The stack is in use", status: 409, detail: "Still in the way: vpc (destroy it).", blockers },
    409
  );
}

/** Payments with templates in it, and what the server answers its delete. */
function routesWith(answer: Answer, templates: StackTemplate[] = [], more: Record<string, Answer> = {}) {
  return stubRoutes({ [STACK]: json(buildStackView({ can_manage_access: true }, templates)), [`DELETE ${STACK}`]: answer, ...more });
}

// The stacks page, as far as a delete that lands on it goes.
function StacksPage() {
  return (
    <>
      <p>the stacks page at {useLocation().pathname}</p>
      <DeletedNote />
    </>
  );
}

function Back() {
  const navigate = useNavigate();
  return <button onClick={() => navigate(-1)}>Back</button>;
}

function renderSettings(url = "/stacks/stack-1/settings") {
  return renderPage(
    <>
      <Back />
      <Link to="/templates">Templates</Link>
      <Link to="/stacks/stack-1/settings">Settings of Payments</Link>
      <Link to="/stacks/stack-2/settings">Settings of Staging</Link>
      <Routes>
        <Route path="/stacks/:stackId/settings" element={<StackSettingsScreen />} />
        <Route path="/stacks" element={<StacksPage />} />
        <Route path="/templates" element={<p>the templates page</p>} />
      </Routes>
    </>,
    { url }
  );
}

/** An answer held until the test lets it go. */
function held(answer: Response) {
  let release = () => {};
  const released = new Promise<void>((resolve) => (release = resolve));
  return { answer: () => released.then(() => answer), release };
}

async function askToDelete() {
  // The stack's name says it has loaded.
  await screen.findByText(/^Removes Payments for everyone/);
  fireEvent.click(screen.getByRole("button", { name: "Delete" }));
  return screen.findByRole("group", { name: "Confirm" });
}

async function confirmDelete() {
  const question = await askToDelete();
  fireEvent.click(within(question).getByRole("button", { name: "Delete stack" }));
}

const deletes = (requests: { method: string }[]) => requests.filter((request) => request.method === "DELETE").length;

describe("StackSettingsScreen", () => {
  it("titles its panel Settings", async () => {
    routesWith(noContent());

    renderSettings();

    expect(await screen.findByRole("heading", { level: 2 })).toHaveTextContent("Settings");
  });

  // @openspec ui/every-page#before-it-does-it
  // @openspec ui/stack-settings#pressing-delete
  it("asks before it deletes, naming the stack", async () => {
    routesWith(noContent());
    renderSettings();

    expect(await askToDelete()).toHaveTextContent("Delete Payments?");
  });

  // @openspec ui/stack-settings#what-the-question-says
  it("says what a delete takes for good, and what it leaves in AWS", async () => {
    routesWith(noContent());
    renderSettings();

    expect(await askToDelete()).toHaveTextContent(
      "Nobody will be able to open it or its runs again, and its Environment and AWS connections are erased. This can't be undone. " +
        "Any roles made for it in AWS stay there until you delete their CloudFormation stacks (openplan-…)."
    );
  });

  // @openspec ui/stack-settings#changing-your-mind
  it("closes the question on Cancel, and returns focus to Delete", async () => {
    routesWith(noContent());
    renderSettings();
    const question = await askToDelete();

    fireEvent.click(within(question).getByRole("button", { name: "Cancel" }));

    expect(screen.queryByRole("group", { name: "Confirm" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Delete" })).toHaveFocus();
  });

  // @openspec ui/stack-settings#changing-your-mind
  it("deletes nothing on Cancel", async () => {
    const requests = routesWith(noContent());
    renderSettings();
    const question = await askToDelete();

    fireEvent.click(within(question).getByRole("button", { name: "Cancel" }));
    // Whatever closing the question asked for is sent by now.
    await act(async () => {});

    expect(deletes(requests)).toBe(0);
  });

  it("deletes the stack once confirmed, and goes to the stacks", async () => {
    const requests = routesWith(noContent());
    renderSettings();

    await confirmDelete();

    expect(await screen.findByText("the stacks page at /stacks")).toBeInTheDocument();
    expect(deletes(requests)).toBe(1);
  });

  it("says on the stacks page which stack was deleted", async () => {
    routesWith(noContent());
    renderSettings();

    await confirmDelete();

    expect(await screen.findByText("Deleted Payments.")).toBeInTheDocument();
  });

  // @openspec ui/stack-settings#going-back
  it("doesn't come back to the deleted stack's Settings on Back", async () => {
    routesWith(noContent());
    renderSettings("/templates");
    fireEvent.click(screen.getByRole("link", { name: "Settings of Payments" }));
    await confirmDelete();
    await screen.findByText("Deleted Payments.");

    fireEvent.click(screen.getByRole("button", { name: "Back" }));

    expect(await screen.findByText("the templates page")).toBeInTheDocument();
  });

  it("doesn't put a question asked about one stack about the next", async () => {
    routesWith(noContent(), [], { "/v1/tenants/tenant-1/stacks/stack-2": json(buildStackView({ can_manage_access: true })) });
    renderSettings();
    await askToDelete();

    fireEvent.click(screen.getByRole("link", { name: "Settings of Staging" }));

    await waitFor(() => expect(screen.queryByRole("group", { name: "Confirm" })).not.toBeInTheDocument());
  });

  it("still goes to the stacks when Delete is pressed again while the delete runs", async () => {
    const { answer, release } = held(noContent());
    routesWith(answer);
    renderSettings();
    await confirmDelete();
    await waitFor(() => expect(screen.getByRole("button", { name: "Delete stack" })).toHaveAttribute("aria-disabled", "true"));

    fireEvent.click(screen.getByRole("button", { name: "Delete" }));
    release();

    expect(await screen.findByText("Deleted Payments.")).toBeInTheDocument();
  });

  // @openspec ui/stack-settings#you-left-while-it-was-being-deleted
  it("moves nobody who left the page before the answer", async () => {
    const { answer, release } = held(noContent());
    const requests = routesWith(answer);
    renderSettings();
    await confirmDelete();
    await waitFor(() => expect(deletes(requests)).toBe(1));

    fireEvent.click(screen.getByRole("link", { name: "Templates" }));
    await act(async () => release());

    expect(screen.getByText("the templates page")).toBeInTheDocument();
  });

  // Someone else deleted it first, or the person's access to it ended: the
  // server answers both the same.
  // @openspec ui/stack-settings#it-was-already-gone
  it("says the stack is no longer there for them, not that it was deleted, when the delete finds none", async () => {
    routesWith(notFound());
    renderSettings();

    await confirmDelete();

    expect(await screen.findByText("the stacks page at /stacks")).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("Payments is no longer there for you. It was deleted, or your access to it ended.");
  });

  describe("refused because something may still be running", () => {
    // @openspec ui/stack-settings#a-template-in-the-way
    it("says the stack can't be deleted yet", async () => {
      routesWith(inUse({ stack_template_id: "st-1", key: "st-1", reason: "not_destroyed" }), [vpc]);
      renderSettings();

      await confirmDelete();

      expect(await screen.findByRole("alert")).toHaveTextContent("Can't delete Payments yet");
    });

    // @openspec ui/stack-settings#what-to-do-about-each
    it.each<[string, Partial<StackBlocker>, string, string]>([
      ["not destroyed", { reason: "not_destroyed" }, "Destroy vpc", "/stacks/stack-1/templates/st-1/settings"],
      ["whose destroy failed", { reason: "destroy_failed" }, "Destroy vpc again", "/stacks/stack-1/templates/st-1/settings"],
      [
        "with a plan waiting",
        { reason: "run_unfinished", run_number: 4, run_status: "waiting_approval" },
        "Approve or discard run #4 of vpc",
        "/stacks/stack-1/templates/st-1/runs/4"
      ],
      ["with a run going", { reason: "run_unfinished", run_number: 4, run_status: "running" }, "Wait for run #4 of vpc to finish", "/stacks/stack-1/templates/st-1/runs/4"]
    ])("says what to do about a template %s, linking to where", async (_, blocker, step, href) => {
      routesWith(inUse({ stack_template_id: "st-1", key: "st-1", reason: "not_destroyed", ...blocker }), [vpc, db]);
      renderSettings();

      await confirmDelete();

      expect(await screen.findByRole("link", { name: step })).toHaveAttribute("href", href);
    });

    // @openspec ui/stack-settings#several-templates-in-the-way
    it("lists every template in the way", async () => {
      routesWith(
        inUse({ stack_template_id: "st-1", key: "st-1", reason: "not_destroyed" }, { stack_template_id: "st-2", key: "st-2", reason: "destroy_failed" }),
        [vpc, db]
      );
      renderSettings();

      await confirmDelete();

      const list = await screen.findByRole("list", { name: "In the way" });
      expect(within(list).getAllByRole("listitem").map((item) => item.textContent)).toEqual(["Destroy vpc", "Destroy postgres again"]);
    });

    it("names a template installed since the page loaded by its key", async () => {
      routesWith(inUse({ stack_template_id: "st-9", key: "cache", reason: "not_destroyed" }), [vpc]);
      renderSettings();

      await confirmDelete();

      expect(await screen.findByRole("link", { name: "Destroy cache" })).toBeInTheDocument();
    });

    // @openspec ui/stack-settings#a-template-added-since-the-page-was-opened
    it("reads the stack again, and names that template as the page then does", async () => {
      const cache = buildStackTemplate({ id: "st-9", key: "st-9", display_name: "redis" });
      routesWith(inUse({ stack_template_id: "st-9", key: "st-9", reason: "not_destroyed" }), [], {
        [STACK]: inTurn(json(buildStackView({ can_manage_access: true }, [vpc])), json(buildStackView({ can_manage_access: true }, [vpc, cache])))
      });
      renderSettings();

      await confirmDelete();

      expect(await screen.findByRole("link", { name: "Destroy redis" })).toBeInTheDocument();
    });

    it("closes the question, and returns focus to Delete", async () => {
      routesWith(inUse({ stack_template_id: "st-1", key: "st-1", reason: "not_destroyed" }), [vpc]);
      renderSettings();

      await confirmDelete();

      await screen.findByRole("alert");
      expect(screen.queryByRole("group", { name: "Confirm" })).not.toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Delete" })).toHaveFocus();
    });

    it("clears the refusal when asked again", async () => {
      routesWith(inUse({ stack_template_id: "st-1", key: "st-1", reason: "not_destroyed" }), [vpc]);
      renderSettings();
      await confirmDelete();
      await screen.findByRole("alert");

      fireEvent.click(screen.getByRole("button", { name: "Delete" }));

      await waitFor(() => expect(screen.queryByRole("alert")).not.toBeInTheDocument());
    });
  });

  // @openspec ui/stack-settings#the-delete-fails
  it("says why when the delete fails for any other reason", async () => {
    routesWith(problem({ type: "about:blank", title: "Internal Server Error", status: 500, detail: "Something went wrong on the server.", request_id: "req-9" }, 500));
    renderSettings();

    await confirmDelete();

    expect(await screen.findByRole("alert")).toHaveTextContent("Could not delete Payments");
    expect(screen.getByRole("alert")).toHaveTextContent("Something went wrong on the server.");
    expect(screen.getByRole("alert")).toHaveTextContent("Request ID: req-9.");
  });
});
