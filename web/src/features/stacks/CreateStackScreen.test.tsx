import { fireEvent, screen, within } from "@testing-library/react";
import { Route, Routes } from "react-router";
import { describe, expect, it } from "vitest";
import { json, problem, stubFetch } from "../../test/fetch";
import { renderPage } from "../../test/render";
import CreateStackScreen from "./CreateStackScreen";

// The form at /stacks/new, and the page a created stack is sent to.
function renderCreateStack() {
  return renderPage(
    <Routes>
      <Route path="/stacks/new" element={<CreateStackScreen />} />
      <Route path="/stacks/stack-9" element={<p>the new stack's page</p>} />
    </Routes>,
    { url: "/stacks/new" }
  );
}

function typeName(value: string) {
  fireEvent.change(screen.getByRole("textbox", { name: "Name" }), { target: { value } });
}

function submit() {
  fireEvent.click(screen.getByRole("button", { name: "Create stack" }));
}

// What the API answers to a name it refuses.
const nameTooLong = problem(
  {
    type: "https://openplan.run/problems/validation",
    title: "Invalid request",
    status: 400,
    errors: [{ pointer: "#/name", issue: "invalid", detail: "name must be at most 64 characters" }]
  },
  400
);

// What the API answers when the slug made from the name is another stack's.
const slugTaken = problem(
  {
    type: "https://openplan.run/problems/duplicate-slug",
    title: "The slug is taken",
    status: 409,
    detail: "Another stack already uses this slug.",
    errors: [{ pointer: "#/slug", issue: "duplicate", detail: "Another stack already uses this slug." }]
  },
  409
);

describe("CreateStackScreen", () => {
  // @openspec ui/create-stack#what-it-asks-for
  it("asks for nothing but a name", () => {
    renderCreateStack();

    expect(screen.getByRole("textbox")).toHaveAccessibleName("Name");
    expect(screen.queryByRole("combobox")).not.toBeInTheDocument();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
  });

  // @openspec ui/create-stack#leaving-without-a-stack
  it("leads back to the stacks in its trail", () => {
    renderCreateStack();

    expect(within(screen.getByRole("navigation", { name: "Breadcrumb" })).getByRole("link", { name: "Stacks" })).toHaveAttribute("href", "/stacks");
  });

  // @openspec ui/create-stack#no-name-yet
  it("cannot be submitted without a name", () => {
    renderCreateStack();

    expect(screen.getByRole("button", { name: "Create stack" })).toBeDisabled();
  });

  // @openspec ui/create-stack#no-name-yet
  it("cannot be submitted with a name of spaces only", () => {
    renderCreateStack();

    typeName("   ");

    expect(screen.getByRole("button", { name: "Create stack" })).toBeDisabled();
  });

  // @openspec ui/create-stack#spaces-around-a-name
  it("creates the stack under the typed name, trimmed, with no slug or tags", async () => {
    const requests = stubFetch(json({ id: "stack-9", name: "prod" }));
    renderCreateStack();

    typeName("  prod  ");
    submit();

    await screen.findByText("the new stack's page");
    expect(requests[0]).toMatchObject({ method: "POST", url: "/v1/tenants/tenant-1/stacks", body: { name: "prod", slug: "", tags: {} } });
  });

  // @openspec ui/create-stack#a-stack-is-created
  it("opens the new stack's page once it is created", async () => {
    stubFetch(json({ id: "stack-9", name: "prod" }));
    renderCreateStack();

    typeName("prod");
    submit();

    expect(await screen.findByText("the new stack's page")).toBeInTheDocument();
  });

  // @openspec ui/every-page#pressing-it-again
  it("says it is creating while the request is out", async () => {
    stubFetch(() => new Promise<Response>(() => {}));
    renderCreateStack();

    typeName("prod");
    submit();

    expect(await screen.findByRole("button", { name: "Creating…" })).toBeDisabled();
  });

  // @openspec ui/create-stack#a-name-openplan-refuses
  it("puts a refused name's reason on the Name field", async () => {
    stubFetch(nameTooLong);
    renderCreateStack();

    typeName("prod");
    submit();

    expect(await screen.findByRole("textbox", { name: "Name", description: "name must be at most 64 characters" })).toBeInvalid();
  });

  // @openspec ui/create-stack#a-name-openplan-refuses
  it("does not repeat the name's reason under the button", async () => {
    stubFetch(nameTooLong);
    renderCreateStack();

    typeName("prod");
    submit();

    // Once, under the field: every error was drawn inline, so the summary line stays empty.
    await screen.findByText("name must be at most 64 characters");
    expect(screen.getAllByText("name must be at most 64 characters")).toHaveLength(1);
  });

  // @openspec ui/create-stack#changing-a-refused-name
  it("clears the name's reason once the name is edited", async () => {
    stubFetch(nameTooLong);
    renderCreateStack();
    typeName("prod");
    submit();
    await screen.findByText("name must be at most 64 characters");

    typeName("prod-eu");

    expect(screen.queryByText("name must be at most 64 characters")).not.toBeInTheDocument();
  });

  // @openspec ui/create-stack#a-name-too-close-to-another-stacks
  it("puts a clash on the slug made from the name on the Name field, since the name is what changes it", async () => {
    stubFetch(slugTaken);
    renderCreateStack();

    typeName("prod");
    submit();

    expect(await screen.findByRole("textbox", { name: "Name", description: "Another stack already uses this slug." })).toBeInvalid();
  });

  // @openspec ui/create-stack#a-name-too-close-to-another-stacks
  it("does not repeat the slug clash under the button", async () => {
    stubFetch(slugTaken);
    renderCreateStack();

    typeName("prod");
    submit();

    await screen.findByText("Another stack already uses this slug.");
    expect(screen.getAllByText("Another stack already uses this slug.")).toHaveLength(1);
  });

  // @openspec ui/create-stack#changing-a-refused-name
  it("clears the slug clash once the name is edited", async () => {
    stubFetch(slugTaken);
    renderCreateStack();
    typeName("prod");
    submit();
    await screen.findByText("Another stack already uses this slug.");

    typeName("prod-eu");

    expect(screen.queryByText("Another stack already uses this slug.")).not.toBeInTheDocument();
  });

  // @openspec ui/every-page#a-request-to-quote
  it("quotes the request ID when the server fails", async () => {
    stubFetch(problem({ type: "about:blank", title: "Internal Server Error", status: 500, request_id: "req-7" }, 500));
    renderCreateStack();

    typeName("prod");
    submit();

    expect(await screen.findByRole("alert")).toHaveTextContent("Internal Server Error Request ID: req-7.");
  });

  // @openspec ui/every-page#a-form-that-is-refused
  it("keeps the typed name after a refusal, so it can be fixed and sent again", async () => {
    stubFetch(nameTooLong);
    renderCreateStack();

    typeName("prod");
    submit();

    await screen.findByText("name must be at most 64 characters");
    expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue("prod");
  });
});
