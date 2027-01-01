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

function press(button: string) {
  fireEvent.click(screen.getByRole("button", { name: button }));
}

// Adds a tag and types into it. The boxes are numbered from 1.
function addTag(number: number, key: string, value: string) {
  press("Add tag");
  type(`Tag ${number} key`, key);
  type(`Tag ${number} value`, value);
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

  // @openspec ui/create-stack#what-it-asks-for
  // @openspec ui/create-stack#no-tags-yet
  it("starts with a name, a slug and no tag to fill in", () => {
    renderCreateStack();

    expect(screen.getAllByRole("textbox").map((box) => box.getAttribute("id"))).toEqual([
      screen.getByRole("textbox", { name: "Name" }).id,
      screen.getByRole("textbox", { name: "Slug" }).id
    ]);
    expect(screen.getByRole("textbox", { name: "Slug" })).toHaveAttribute("placeholder", "prod");
    expect(within(screen.getByRole("group", { name: "Tags" })).getByRole("button", { name: "Add tag" })).toBeEnabled();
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

  it("stops asking for a slug once the name is edited", async () => {
    stubFetch(invalidFields({ pointer: "#/slug", detail: "slug can't be derived from this name; give one" }));
    renderCreateStack();
    typeName("東京");
    submit();
    await screen.findByText("slug can't be derived from this name; give one");

    typeName("東京 Tokyo");

    expect(screen.queryByText("slug can't be derived from this name; give one")).not.toBeInTheDocument();
  });

  it("keeps the reason on a slug of one's own when the name is edited, as it is still wrong", async () => {
    stubFetch(invalidFields({ pointer: "#/slug", detail: "the slug's reason" }));
    renderCreateStack();
    typeName("Payments");
    type("Slug", "payments_prod");
    submit();
    await screen.findByText("the slug's reason");

    typeName("Payments production");

    expect(screen.getByRole("textbox", { name: "Slug", description: "the slug's reason" })).toBeInvalid();
  });

  // A reason goes on the tag it was sent about. Typed over or removed
  // meanwhile, there would be nowhere to say it.
  it("holds what was sent as it is while the request is out", async () => {
    stubFetch(() => new Promise<Response>(() => {}));
    renderCreateStack();
    typeName("prod");
    addTag(1, "env", "production");

    submit();

    await screen.findByRole("button", { name: "Creating…" });
    for (const box of screen.getAllByRole("textbox")) {
      expect(box).toHaveAttribute("readonly");
    }
    expect(screen.getByRole("button", { name: "Add tag" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Remove tag env" })).toBeDisabled();
  });

  // What is typed anywhere in the form holds off the sign-in (SessionProvider
  // looks for this mark), a slug before its name included.
  it("counts a slug alone as unsaved work", () => {
    const { container } = renderCreateStack();
    expect(container.querySelector("[data-unsaved='true']")).toBeNull();

    type("Slug", "payments-prod");

    expect(container.querySelector("[data-unsaved='true']")).not.toBeNull();
  });

  // @openspec ui/create-stack#adding-a-tag
  it("adds an empty tag under the others, with the focus in its key", () => {
    renderCreateStack();
    addTag(1, "env", "production");

    press("Add tag");

    expect(screen.getByRole("textbox", { name: "Tag 1 key" })).toHaveValue("env");
    expect(screen.getByRole("textbox", { name: "Tag 2 key" })).toHaveValue("");
    expect(screen.getByRole("textbox", { name: "Tag 2 value" })).toHaveValue("");
    expect(screen.getByRole("textbox", { name: "Tag 2 key" })).toHaveFocus();
  });

  // @openspec ui/create-stack#tags
  // @openspec ui/create-stack#spaces-around-a-tag
  it("sends the tags, trimmed", async () => {
    const requests = stubFetch(json({ id: "stack-9", name: "prod" }));
    renderCreateStack();

    typeName("prod");
    addTag(1, " env ", " production ");
    addTag(2, "team", "core platform");
    submit();

    await screen.findByText("the new stack's page");
    expect(requests[0].body).toMatchObject({ tags: { env: "production", team: "core platform" } });
  });

  // @openspec ui/create-stack#a-tag-left-empty
  it("leaves out a tag left empty", async () => {
    const requests = stubFetch(json({ id: "stack-9", name: "prod" }));
    renderCreateStack();

    typeName("prod");
    addTag(1, "env", "production");
    addTag(2, " ", "");
    submit();

    await screen.findByText("the new stack's page");
    expect(requests[0].body).toHaveProperty("tags", { env: "production" });
  });

  // @openspec ui/create-stack#a-key-with-no-value
  it("sends a tag with a key and no value", async () => {
    const requests = stubFetch(json({ id: "stack-9", name: "prod" }));
    renderCreateStack();

    typeName("prod");
    addTag(1, "trial", "");
    submit();

    await screen.findByText("the new stack's page");
    expect(requests[0].body).toHaveProperty("tags", { trial: "" });
  });

  // @openspec ui/create-stack#a-value-with-no-key
  it("sends a value with no key, to be refused, rather than drop it", async () => {
    const requests = stubFetch(invalidFields({ pointer: "#/tags/", detail: "a tag needs a key" }));
    renderCreateStack();

    typeName("prod");
    addTag(1, "", "production");
    submit();

    expect(await screen.findByRole("textbox", { name: "Tag 1 key", description: "a tag needs a key" })).toBeInvalid();
    expect(requests[0].body).toHaveProperty("tags", { "": "production" });
  });

  // @openspec ui/create-stack#a-value-with-no-key
  it("asks every tag that has no key for one, each until it is edited", async () => {
    stubFetch(invalidFields({ pointer: "#/tags/", detail: "a tag needs a key" }));
    renderCreateStack();
    typeName("prod");
    addTag(1, "", "production");
    addTag(2, "", "payments");

    submit();

    expect(await screen.findByRole("textbox", { name: "Tag 1 key", description: "a tag needs a key" })).toBeInvalid();
    expect(screen.getByRole("textbox", { name: "Tag 2 key", description: "a tag needs a key" })).toBeInvalid();
    type("Tag 1 key", "env");
    expect(screen.getByRole("textbox", { name: "Tag 1 key" })).toBeValid();
    expect(screen.getByRole("textbox", { name: "Tag 2 key", description: "a tag needs a key" })).toBeInvalid();
  });

  it("keeps a reason on its own tag when another gets the same key", async () => {
    stubFetch(invalidFields({ pointer: "#/tags/cost%20center", detail: "the tag's reason" }));
    renderCreateStack();
    typeName("prod");
    addTag(1, "cost center", "4410");
    submit();
    await screen.findByText("the tag's reason");

    addTag(2, "cost center", "4411");

    expect(screen.getByRole("textbox", { name: "Tag 1 key", description: "the tag's reason" })).toBeInvalid();
    expect(screen.getByRole("textbox", { name: "Tag 2 key" })).toBeValid();
  });

  it("says so on the tag that has the value, not on an empty one after it", async () => {
    stubFetch(invalidFields({ pointer: "#/tags/", detail: "a tag needs a key" }));
    renderCreateStack();

    typeName("prod");
    addTag(1, "", "production");
    addTag(2, "", "");
    submit();

    expect(await screen.findByRole("textbox", { name: "Tag 1 key", description: "a tag needs a key" })).toBeInvalid();
    expect(screen.getByRole("textbox", { name: "Tag 2 key" })).toBeValid();
  });

  // The pointers are as the server encodes them: a ~ is ~0 and a / is ~1, and
  // what a URL fragment can't hold is a percent escape.
  // @openspec ui/create-stack#a-character-a-key-cant-have
  it.each([
    ["cost center", "#/tags/cost%20center"],
    ["a~b", "#/tags/a~0b"],
    ["100%", "#/tags/100%25"],
    ["a/b c", "#/tags/a~1b%20c"]
  ])('puts the reason the key "%s" is refused on that tag, and nowhere else', async (key, pointer) => {
    const rule = "a key may contain only letters, digits and - _ . / :";
    stubFetch(invalidFields({ pointer, detail: rule }));
    renderCreateStack();

    typeName("prod");
    addTag(1, "env", "production");
    addTag(2, key, "4410");
    submit();

    expect(await screen.findByRole("textbox", { name: "Tag 2 key", description: rule })).toBeInvalid();
    expect(screen.getByRole("textbox", { name: "Tag 1 key" })).toBeValid();
    expect(screen.getAllByText(rule)).toHaveLength(1);
  });

  // @openspec ui/create-stack#several-things-wrong
  it("gives every refused field its own reason, at once", async () => {
    stubFetch(
      invalidFields(
        { pointer: "#/slug", detail: "the slug's reason" },
        { pointer: "#/tags/cost%20center", detail: "the first tag's reason" },
        { pointer: "#/tags/a~0b", detail: "the second tag's reason" }
      )
    );
    renderCreateStack();

    typeName("prod");
    type("Slug", "payments_prod");
    addTag(1, "cost center", "4410");
    addTag(2, "a~b", "c");
    submit();

    expect(await screen.findByRole("textbox", { name: "Slug", description: "the slug's reason" })).toBeInvalid();
    expect(screen.getByRole("textbox", { name: "Tag 1 key", description: "the first tag's reason" })).toBeInvalid();
    expect(screen.getByRole("textbox", { name: "Tag 2 key", description: "the second tag's reason" })).toBeInvalid();
  });

  // What is sent holds one value for a key, so the other would be lost. Fixed
  // and sent again, it is the only request there was.
  // @openspec ui/create-stack#two-tags-with-one-key
  it("refuses two tags with one key, on the later one, and sends nothing until they differ", async () => {
    const requests = stubFetch(json({ id: "stack-9", name: "prod" }));
    renderCreateStack();
    typeName("prod");
    addTag(1, "env", "production");
    addTag(2, "env ", "eu");

    submit();

    expect(screen.getByRole("textbox", { name: "Tag 2 key", description: "another tag already has this key" })).toBeInvalid();
    expect(screen.getByRole("textbox", { name: "Tag 1 key" })).toBeValid();
    type("Tag 2 key", "region");
    submit();
    await screen.findByText("the new stack's page");
    expect(requests.map((request) => request.body)).toEqual([{ name: "prod", slug: "", tags: { env: "production", region: "eu" } }]);
  });

  it.each([
    ["the other one gets another key", () => type("Tag 1 key", "stage")],
    ["the other one is removed", () => fireEvent.click(screen.getAllByRole("button", { name: "Remove tag env" })[0])]
  ])("stops saying a key is taken once %s", (_, change) => {
    renderCreateStack();
    typeName("prod");
    addTag(1, "env", "production");
    addTag(2, "env", "eu");
    submit();
    expect(screen.getByText("another tag already has this key")).toBeInTheDocument();

    change();

    expect(screen.queryByText("another tag already has this key")).not.toBeInTheDocument();
  });

  // @openspec ui/create-stack#changing-a-refused-tag
  it.each([
    ["key", "cost-center"],
    ["value", "4411"]
  ])("clears a tag's reason once its %s is edited, and keeps the others'", async (box, value) => {
    stubFetch(invalidFields({ pointer: "#/tags/cost%20center", detail: "the first tag's reason" }, { pointer: "#/tags/a~0b", detail: "the second tag's reason" }));
    renderCreateStack();
    typeName("prod");
    addTag(1, "cost center", "4410");
    addTag(2, "a~b", "c");
    submit();
    await screen.findByText("the first tag's reason");

    type(`Tag 1 ${box}`, value);

    expect(screen.queryByText("the first tag's reason")).not.toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Tag 2 key", description: "the second tag's reason" })).toBeInvalid();
  });

  // @openspec ui/create-stack#removing-a-tag
  it("keeps the other tags when one is removed, and puts the focus on Add tag", () => {
    renderCreateStack();
    addTag(1, "env", "production");
    addTag(2, "team", "payments");

    press("Remove tag env");

    expect(screen.getByRole("textbox", { name: "Tag 1 key" })).toHaveValue("team");
    expect(screen.getByRole("textbox", { name: "Tag 1 value" })).toHaveValue("payments");
    expect(screen.queryByRole("textbox", { name: "Tag 2 key" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add tag" })).toHaveFocus();
  });

  it("gives a tag added after a removal boxes of its own", () => {
    renderCreateStack();
    addTag(1, "env", "production");
    addTag(2, "team", "payments");
    press("Remove tag env");

    addTag(2, "tier", "one");

    expect(screen.getByRole("textbox", { name: "Tag 1 key" })).toHaveValue("team");
    expect(screen.getByRole("textbox", { name: "Tag 2 key" })).toHaveValue("tier");
  });

  // A browser sends the form on Enter in any of its boxes, unless the page
  // stops it: fireEvent is false when it did.
  // @openspec ui/create-stack#pressing-enter-in-a-tag
  it("goes from a tag's key to its value on Enter, and sends nothing", () => {
    renderCreateStack();
    typeName("prod");
    addTag(1, "env", "");

    const sends = fireEvent.keyDown(screen.getByRole("textbox", { name: "Tag 1 key" }), { key: "Enter" });

    expect(sends).toBe(false);
    expect(screen.getByRole("textbox", { name: "Tag 1 value" })).toHaveFocus();
  });

  // @openspec ui/create-stack#pressing-enter-in-a-tag
  it("goes from a tag's value to the key of a new one on Enter, and sends nothing", () => {
    renderCreateStack();
    typeName("prod");
    addTag(1, "env", "production");

    const sends = fireEvent.keyDown(screen.getByRole("textbox", { name: "Tag 1 value" }), { key: "Enter" });

    expect(sends).toBe(false);
    expect(screen.getByRole("textbox", { name: "Tag 2 key" })).toHaveFocus();
  });

  // @openspec ui/create-stack#pressing-enter-in-a-tag
  it("adds no tag under an empty one on Enter", () => {
    renderCreateStack();
    press("Add tag");

    const sends = fireEvent.keyDown(screen.getByRole("textbox", { name: "Tag 1 value" }), { key: "Enter" });

    expect(sends).toBe(false);
    expect(screen.queryByRole("textbox", { name: "Tag 2 key" })).not.toBeInTheDocument();
  });

  // That Enter takes the word an input method offers.
  it("leaves an Enter that ends a composed word alone", () => {
    renderCreateStack();
    addTag(1, "env", "とうきょう");

    fireEvent.keyDown(screen.getByRole("textbox", { name: "Tag 1 value" }), { key: "Enter", isComposing: true });

    expect(screen.queryByRole("textbox", { name: "Tag 2 key" })).not.toBeInTheDocument();
  });

  it("names the button that removes a tag with no key yet by its number", () => {
    renderCreateStack();

    press("Add tag");

    expect(screen.getByRole("button", { name: "Remove tag 1" })).toBeInTheDocument();
  });

  // An error on something the form doesn't draw must not go unsaid.
  it("says an error on no field of the form under the button", async () => {
    stubFetch(invalidFields({ pointer: "#/tags", detail: "too many tags" }));
    renderCreateStack();

    typeName("prod");
    submit();

    expect(await screen.findByRole("alert")).toHaveTextContent("too many tags");
  });

  it("counts a tag alone as unsaved work, and an empty one not", () => {
    const { container } = renderCreateStack();
    press("Add tag");
    expect(container.querySelector("[data-unsaved='true']")).toBeNull();

    type("Tag 1 value", "production");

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
