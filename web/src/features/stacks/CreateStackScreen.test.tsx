import { fireEvent, screen, within } from "@testing-library/react";
import { Route, Routes } from "react-router";
import { describe, expect, it } from "vitest";
import { invalidFields, json, problem, stubFetch } from "../../test/fetch";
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

function type(field: string, value: string) {
  fireEvent.change(screen.getByRole("textbox", { name: field }), { target: { value } });
}

function typeName(value: string) {
  type("Name", value);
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

function slugClash(pointer: string, detail: string): Response {
  return problem(
    {
      type: "https://openplan.run/problems/duplicate-slug",
      title: "The slug is taken",
      status: 409,
      detail,
      errors: [{ pointer, issue: "duplicate", detail }]
    },
    409
  );
}

// What the API answers when the slug made from the name is another stack's,
// and when the slug that was given is.
const nameGivesTakenSlug = 'Another stack already uses the slug "prod", made from this name. Choose another name, or give a slug.';
const slugFromNameTaken = slugClash("#/name", nameGivesTakenSlug);
const slugTaken = slugClash("#/slug", "Another stack already uses this slug.");

describe("CreateStackScreen", () => {
  // @openspec ui/create-stack#what-it-asks-for
  // @openspec ui/create-stack#no-slug-of-your-own
  it("needs nothing but a name", async () => {
    const requests = stubFetch(json({ id: "stack-9", name: "prod" }));
    renderCreateStack();

    typeName("prod");
    submit();

    await screen.findByText("the new stack's page");
    expect(requests[0]).toMatchObject({ method: "POST", url: "/v1/tenants/tenant-1/stacks", body: { name: "prod", slug: "", tags: {} } });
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
  it("creates the stack under the typed name, trimmed", async () => {
    const requests = stubFetch(json({ id: "stack-9", name: "prod" }));
    renderCreateStack();

    typeName("  prod  ");
    submit();

    await screen.findByText("the new stack's page");
    expect(requests[0].body).toMatchObject({ name: "prod" });
  });

  // @openspec ui/create-stack#the-slug-you-will-get
  it("shows the slug the name gives in the empty Slug box", () => {
    renderCreateStack();

    typeName("Payments production");

    const slug = screen.getByRole("textbox", { name: "Slug" });
    expect(slug).toHaveValue("");
    expect(slug).toHaveAttribute("placeholder", "payments-production");
  });

  // @openspec ui/create-stack#a-slug-of-your-own
  // @openspec ui/create-stack#spaces-around-a-slug
  it("sends a slug of one's own, trimmed", async () => {
    const requests = stubFetch(json({ id: "stack-9", name: "Payments production" }));
    renderCreateStack();

    typeName("Payments production");
    type("Slug", " payments-prod ");
    submit();

    await screen.findByText("the new stack's page");
    expect(requests[0].body).toMatchObject({ slug: "payments-prod" });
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
  it("puts a clash on the slug made from the name on the Name field, and nowhere else", async () => {
    stubFetch(slugFromNameTaken);
    renderCreateStack();

    typeName("prod");
    submit();

    expect(await screen.findByRole("textbox", { name: "Name", description: nameGivesTakenSlug })).toBeInvalid();
    expect(screen.getByRole("textbox", { name: "Slug" })).toBeValid();
    expect(screen.getAllByText(nameGivesTakenSlug)).toHaveLength(1);
  });

  // @openspec ui/create-stack#giving-a-slug-instead
  it("takes a slug as the way out of that clash", async () => {
    const requests = stubFetch(slugFromNameTaken, json({ id: "stack-9", name: "prod" }));
    renderCreateStack();
    typeName("prod");
    submit();
    await screen.findByText(nameGivesTakenSlug);

    type("Slug", "prod-eu");

    expect(screen.queryByText(nameGivesTakenSlug)).not.toBeInTheDocument();
    submit();
    await screen.findByText("the new stack's page");
    expect(requests[1].body).toMatchObject({ name: "prod", slug: "prod-eu" });
  });

  // @openspec ui/create-stack#a-slug-another-stack-has
  it("puts a taken slug's reason on the Slug field, and nowhere else", async () => {
    stubFetch(slugTaken);
    renderCreateStack();

    typeName("Payments");
    type("Slug", "prod");
    submit();

    expect(await screen.findByRole("textbox", { name: "Slug", description: "Another stack already uses this slug." })).toBeInvalid();
    expect(screen.getByRole("textbox", { name: "Name" })).toBeValid();
    expect(screen.getAllByText("Another stack already uses this slug.")).toHaveLength(1);
  });

  // @openspec ui/create-stack#a-character-a-slug-cant-have
  // @openspec ui/create-stack#changing-a-refused-slug
  it("says what a slug may contain until the slug is edited", async () => {
    const rule = "slug may contain only lowercase letters, digits and hyphens";
    stubFetch(invalidFields({ pointer: "#/slug", detail: rule }));
    renderCreateStack();
    typeName("Payments");
    type("Slug", "payments_prod");
    submit();
    expect(await screen.findByRole("textbox", { name: "Slug", description: rule })).toBeInvalid();

    type("Slug", "payments-prod");

    expect(screen.queryByText(rule)).not.toBeInTheDocument();
  });

  // @openspec ui/create-stack#a-name-that-gives-no-slug
  it("asks for a slug, on the Slug field, when the name gives none", async () => {
    stubFetch(invalidFields({ pointer: "#/slug", detail: "slug can't be derived from this name; give one" }));
    renderCreateStack();

    typeName("東京");
    submit();

    expect(await screen.findByRole("textbox", { name: "Slug", description: "slug can't be derived from this name; give one" })).toBeInvalid();
  });

  // What is typed anywhere in the form holds off the sign-in (SessionProvider
  // looks for this mark), a slug before its name included.
  it("counts a slug alone as unsaved work", () => {
    const { container } = renderCreateStack();
    expect(container.querySelector("[data-unsaved='true']")).toBeNull();

    type("Slug", "payments-prod");

    expect(container.querySelector("[data-unsaved='true']")).not.toBeNull();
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
