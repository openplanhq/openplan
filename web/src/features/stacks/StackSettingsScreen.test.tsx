import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { Link, Route, Routes, useLocation, useNavigate } from "react-router";
import { describe, expect, it } from "vitest";
import type { Stack, StackBlocker, StackTemplate } from "../../api/types";
import DeletedNote from "../../shared/DeletedNote";
import { buildStackTemplate, buildStackView } from "../../test/builders";
import { inTurn, invalidFields, json, noContent, problem, stubRoutes } from "../../test/fetch";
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

// Payments with a slug of its own and two tags, and what the server answers a
// change of it. Its reads answer the same throughout, unless a test says
// otherwise.
function paymentsWith(stack: Partial<Stack>, answer: Answer, read?: Answer) {
  const view = buildStackView({ can_manage_access: true });
  const payments = { ...view.stack, name: "Payments", slug: "pay", slug_is_derived: false, tags: { env: "prod", team: "core" }, ...stack };
  const requests = stubRoutes({ [STACK]: read ?? json({ ...view, stack: payments }), [`PATCH ${STACK}`]: answer });
  return { payments, view, changes: () => requests.filter((request) => request.method === "PATCH").map((request) => request.body) };
}

const box = (name: string) => screen.getByRole("textbox", { name });
const type = (name: string, value: string) => fireEvent.change(box(name), { target: { value } });
const press = (name: string) => fireEvent.click(screen.getByRole("button", { name }));

async function openEdit() {
  renderSettings();
  fireEvent.click(await screen.findByRole("button", { name: "Edit" }));
}

describe("changing a stack's name, slug and tags", () => {
  const never = () => new Promise<Response>(() => {});

  // @openspec ui/stack-settings#pressing-edit
  it("opens the fields in place, as the stack is, with the focus in Name", async () => {
    paymentsWith({}, never);

    await openEdit();

    expect(box("Name")).toHaveValue("Payments");
    expect(box("Name")).toHaveFocus();
    expect(box("Slug")).toHaveValue("pay");
    expect([box("Tag 1 key"), box("Tag 1 value"), box("Tag 2 key"), box("Tag 2 value")].map((field) => (field as HTMLInputElement).value)).toEqual([
      "env",
      "prod",
      "team",
      "core"
    ]);
    expect(screen.queryByRole("button", { name: "Edit" })).not.toBeInTheDocument();
  });

  // @openspec ui/stack-settings#a-slug-the-name-gives
  it("leaves Slug empty when it is the name's, and shows what the name gives as it is typed", async () => {
    paymentsWith({ slug: "payments", slug_is_derived: true }, never);
    await openEdit();
    expect(box("Slug")).toHaveValue("");

    type("Name", "Billing Team");

    expect(box("Slug")).toHaveAttribute("placeholder", "billing-team");
  });

  // @openspec ui/stack-settings#nothing-changed-yet
  it("saves nothing until something differs from what the stack has", async () => {
    paymentsWith({}, never);
    await openEdit();
    expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();

    type("Tag 1 value", "stage");
    expect(screen.getByRole("button", { name: "Save changes" })).toBeEnabled();

    type("Tag 1 value", " prod ");
    expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
  });

  // @openspec ui/stack-settings#nothing-changed-yet
  it("does not take the name away", async () => {
    paymentsWith({}, never);
    await openEdit();

    type("Name", "  ");

    expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
  });

  // Sent whole, the form would undo what someone else changed meanwhile.
  // @openspec ui/stack-settings#someone-elses-change-meanwhile
  it.each([
    ["a name", () => type("Name", "Billing"), { name: "Billing" }],
    ["a slug", () => type("Slug", "pay-eu"), { slug: "pay-eu" }],
    ["an emptied slug", () => type("Slug", ""), { slug: "" }],
    ["a tag's value", () => type("Tag 1 value", "stage"), { tags: { env: "stage", team: "core" } }],
    ["a tag less", () => press("Remove tag env"), { tags: { team: "core" } }]
  ])("sends %s alone", async (_, change, sent) => {
    const { changes } = paymentsWith({}, never);
    await openEdit();

    change();
    press("Save changes");

    await screen.findByRole("button", { name: "Saving…" });
    expect(changes()).toEqual([sent]);
  });

  // The stack's read is still on its way when the fields close: the answer to
  // the change is what the page shows.
  // @openspec ui/stack-settings#saving
  it("closes the fields and shows the stack as it is now", async () => {
    const before = buildStackView({ can_manage_access: true });
    let reads = 0;
    paymentsWith({}, json({ ...before.stack, name: "Billing" }), () => (reads++ === 0 ? json(before) : never()));
    await openEdit();

    type("Name", "Billing");
    press("Save changes");

    expect(await screen.findByRole("button", { name: "Edit" })).toHaveFocus();
    expect(screen.queryByRole("textbox", { name: "Name" })).not.toBeInTheDocument();
    expect(screen.getByText("For Billing itself. Each template in it has its own Settings.")).toBeInTheDocument();
  });

  // @openspec ui/stack-settings#closing-without-saving
  it("closes on Cancel, sends nothing, and opens as the stack is again", async () => {
    const { changes } = paymentsWith({}, never);
    await openEdit();
    type("Name", "Billing");

    press("Cancel");

    expect(screen.getByRole("button", { name: "Edit" })).toHaveFocus();
    expect(changes()).toEqual([]);
    press("Edit");
    expect(box("Name")).toHaveValue("Payments");
  });

  // @openspec ui/stack-settings#a-refused-change
  // @openspec ui/every-page#a-form-that-is-refused
  it("stays open as typed when it is refused, each reason on its field", async () => {
    paymentsWith({}, invalidFields({ pointer: "#/slug", detail: "the slug's reason" }, { pointer: "#/tags/cost%20center", detail: "the tag's reason" }));
    await openEdit();
    type("Slug", "pay_eu");
    type("Tag 1 key", "cost center");

    press("Save changes");

    expect(await screen.findByRole("textbox", { name: "Slug", description: "the slug's reason" })).toHaveValue("pay_eu");
    expect(screen.getByRole("textbox", { name: "Tag 1 key", description: "the tag's reason" })).toHaveValue("cost center");
    expect(screen.getByRole("button", { name: "Save changes" })).toBeEnabled();
  });

  // Sent, one of the two would be lost. Fixed and sent again, it is the only
  // request there was.
  // @openspec ui/stack-settings#a-refused-change
  it("sends nothing while two tags have one key", async () => {
    const { changes } = paymentsWith({}, never);
    await openEdit();
    type("Tag 2 key", "env");

    press("Save changes");

    expect(screen.getByRole("textbox", { name: "Tag 2 key", description: "another tag already has this key" })).toBeInvalid();
    type("Tag 2 key", "owner");
    press("Save changes");
    await screen.findByRole("button", { name: "Saving…" });
    expect(changes()).toEqual([{ tags: { env: "prod", owner: "core" } }]);
  });

  // @openspec ui/every-page#a-request-to-quote
  it("quotes the request ID when the server fails", async () => {
    paymentsWith({}, problem({ type: "about:blank", title: "Internal Server Error", status: 500, request_id: "req-7" }, 500));
    await openEdit();
    type("Name", "Billing");

    press("Save changes");

    expect(await screen.findByRole("alert")).toHaveTextContent("Internal Server Error Request ID: req-7.");
  });

  // The stack is read again meanwhile, with the tags someone else gave it.
  // @openspec ui/stack-settings#someone-elses-change-meanwhile
  it("keeps what is typed when the stack is read again, and sends none of what someone else changed", async () => {
    const view = buildStackView({ can_manage_access: true });
    const theirs = { ...view, stack: { ...view.stack, name: "Renamed by someone", tags: { env: "stage" } } };
    const requests = stubRoutes({ [STACK]: inTurn(json(view), json(theirs)), [`PATCH ${STACK}`]: never });
    const { queryClient } = renderSettings();
    fireEvent.click(await screen.findByRole("button", { name: "Edit" }));
    type("Name", "Half typed");

    await act(() => queryClient.invalidateQueries());

    expect(await screen.findByText("For Renamed by someone itself. Each template in it has its own Settings.")).toBeInTheDocument();
    expect(box("Name")).toHaveValue("Half typed");
    press("Save changes");
    await screen.findByRole("button", { name: "Saving…" });
    expect(requests.filter((request) => request.method === "PATCH").map((request) => request.body)).toEqual([{ name: "Half typed" }]);
  });

  // The API keeps the spaces around a key or a value; the form shows and sends
  // tags without them. That alone is no change, and none of someone's doing.
  // @openspec ui/stack-settings#nothing-changed-yet
  it.each([
    ["spaces around them", { "env ": " prod" }],
    ["keys that only spaces tell apart", { env: "prod", "env ": "stage" }]
  ])("changes the name alone on a stack whose tags have %s", async (_, tags) => {
    const { changes } = paymentsWith({ tags }, never);
    await openEdit();
    expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();

    type("Name", "Billing");
    press("Save changes");

    await screen.findByRole("button", { name: "Saving…" });
    expect(changes()).toEqual([{ name: "Billing" }]);
  });

  // @openspec ui/stack-settings#nothing-changed-yet
  it("takes spaces around a name or a slug for no change", async () => {
    paymentsWith({}, never);
    await openEdit();

    type("Name", " Payments ");
    type("Slug", " pay ");

    expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
  });

  // @openspec ui/every-page#pressing-it-again
  it("holds the form as it was sent while the change is out", async () => {
    paymentsWith({}, never);
    await openEdit();
    type("Name", "Billing");

    press("Save changes");

    expect(await screen.findByRole("button", { name: "Saving…" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Cancel" })).toBeDisabled();
    expect(box("Name")).toHaveAttribute("readonly");
    fireEvent.keyDown(box("Tag 2 value"), { key: "Enter" });
    expect(screen.queryByRole("textbox", { name: "Tag 3 key" })).not.toBeInTheDocument();
  });

  it("leaves the focus where it is as Settings opens", async () => {
    paymentsWith({}, never);

    renderSettings();

    expect(await screen.findByRole("button", { name: "Edit" })).not.toHaveFocus();
  });

  it("leaves the focus with someone who went on to something else before the answer", async () => {
    let answer = (_: Response) => {};
    paymentsWith({}, () => new Promise<Response>((resolve) => (answer = resolve)));
    await openEdit();
    type("Name", "Billing");
    press("Save changes");
    await screen.findByRole("button", { name: "Saving…" });
    press("Delete");
    const question = screen.getByRole("button", { name: "Delete stack" }).parentElement as HTMLElement;
    const cancel = within(question).getByRole("button", { name: "Cancel" });
    expect(cancel).toHaveFocus();

    act(() => answer(json({ ...buildStackView().stack, name: "Billing" })));

    await screen.findByRole("button", { name: "Edit" });
    expect(cancel).toHaveFocus();
  });

  // Enter held down in a box saves, and Edit has the focus the moment the
  // fields close: the same press must not open them again.
  it("isn't opened by an Enter that is still held down", async () => {
    paymentsWith({}, never);
    renderSettings();

    const presses = fireEvent.keyDown(await screen.findByRole("button", { name: "Edit" }), { key: "Enter", repeat: true });

    expect(presses).toBe(false);
  });
});
