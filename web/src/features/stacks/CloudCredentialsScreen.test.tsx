import { focusManager } from "@tanstack/react-query";
import { act, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { CredentialMetadata, StackTemplate, WorkloadIdentity } from "../../api/types";
import type { StackCapabilities } from "../../auth/types";
import { buildAWSConnection, buildCredential, buildStackTemplate, buildStackView } from "../../test/builders";
import { inTurn, invalidFields, json, noContent, problem, stubRoutes } from "../../test/fetch";
import { renderPage } from "../../test/render";
import CloudCredentialsScreen from "./CloudCredentialsScreen";

// A stack's Cloud credentials page, and through it the Connect AWS form
// (ConnectAwsForm) and the waiting and connected views (AwsConnectionStatus).

const STACK = "/v1/tenants/tenant-1/stacks/stack-1";
const CONNECTION = `${STACK}/aws-connection`;
const CREDENTIALS = `${STACK}/credentials`;
const IDENTITY_PROVIDER = `${CONNECTION}/identity-provider`;
// Every template's own connection, and every template's Environment, in one
// list each for the stack.
const TEMPLATE_CONNECTIONS = `${STACK}/template-aws-connections`;
const TEMPLATE_CREDENTIALS = `${STACK}/template-credentials`;
/** A one-page list's answer. */
const list = (items: unknown[]) => json({ items, next_cursor: null });
// What the api says the stack's roles trust when it has an issuer.
const workloadIdentity: WorkloadIdentity = {
  issuer: "https://openplan.example.com/oidc",
  plan_subject: "stack:stack-1:install:*:phase:plan",
  apply_subject: "stack:stack-1:install:*:phase:apply"
};

const READ_ONLY = "arn:aws:iam::aws:policy/ReadOnlyAccess";
const POWER_USER = "arn:aws:iam::aws:policy/PowerUserAccess";
// AWS's quick-create page as the API builds it, cut to the two values the
// page reads: the stack's name and openplan's issuer.
const LINK =
  "https://console.aws.amazon.com/cloudformation/home?region=us-east-1#/stacks/quickcreate?stackName=openplan-payments-9526eddd&param_IssuerURL=https%3A%2F%2Fopenplan.example.com%2Foidc";

const connected = buildAWSConnection();
const waiting = buildAWSConnection({ status: "waiting", connected_by: null, connected_by_display_name: null, connected_at: null, quick_create_url: LINK });
// One role for plans and applies both, in the Environment of the template network (st-1).
const networkRunRole = buildCredential("OPENPLAN_AWS_RUN_ROLE_ARN", { stack_template_id: "st-1", scope: "stack_template", value: "arn:aws:iam::444455556666:role/network-terraform" });
const othersWaiting = { ...waiting, started_by: "user-2", started_by_display_name: "Sam Park" };
const notFound = () => problem({ type: "about:blank", title: "Not Found", status: 404 }, 404);
const exists = () => problem({ type: "https://openplan.run/problems/aws-connection-exists", title: "Conflict", status: 409 }, 409);
const serverError = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500);
const never = () => new Promise<Response>(() => {});

afterEach(() => {
  vi.useRealTimers();
  focusManager.setFocused(undefined);
});

/** The window losing focus and getting it back, as switching from the AWS tab does. */
function refocus() {
  act(() => {
    focusManager.setFocused(false);
    focusManager.setFocused(true);
  });
}

type Answer = Response | (() => Response | Promise<Response>);

/**
 * Payments, its connection (none by default), its Environment, its templates'
 * own connections and Environments (none), no account openplan is registered in, and whatever
 * else a test answers, for its owner unless capabilities say otherwise.
 */
function routesWith({
  connection = notFound(),
  credentials = [],
  capabilities = { can_manage_access: true },
  templates = [],
  identity,
  more = {}
}: {
  connection?: Answer;
  credentials?: CredentialMetadata[];
  capabilities?: Partial<StackCapabilities>;
  templates?: StackTemplate[];
  identity?: WorkloadIdentity;
  more?: Record<string, Answer>;
} = {}) {
  return stubRoutes({
    [STACK]: json({ ...buildStackView(capabilities, templates), workload_identity: identity }),
    [CONNECTION]: connection,
    [CREDENTIALS]: json({ items: credentials, next_cursor: null }),
    [IDENTITY_PROVIDER]: json({ account_id: "123456789012", registered: false }),
    [TEMPLATE_CONNECTIONS]: list([]),
    [TEMPLATE_CREDENTIALS]: list([]),
    ...more
  });
}

function renderCloudCredentials() {
  return renderPage(<CloudCredentialsScreen />, { url: "/stacks/stack-1/cloud-credentials", path: "/stacks/:stackId/cloud-credentials" });
}

/** A route's answers in turn, each given as itself or made when asked; the last repeats. */
function inTurnAnswers(...answers: Answer[]): () => Response | Promise<Response> {
  let next = 0;
  return () => {
    const answer = answers[Math.min(next++, answers.length - 1)];
    return typeof answer === "function" ? answer() : answer.clone();
  };
}

/** window.open, answering with a tab as a browser that lets it open does. */
function stubOpen() {
  return vi.spyOn(window, "open").mockReturnValue({ opener: window } as unknown as Window);
}

function stubClipboard() {
  const writeText = vi.fn(() => Promise.resolve());
  vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
  return writeText;
}

function type(box: HTMLElement, value: string) {
  fireEvent.change(box, { target: { value } });
}

/** A paragraph whose whole text, mono names included, is sentence. */
function findSentence(sentence: string) {
  return screen.findByText((_, element) => element?.tagName === "P" && element.textContent === sentence);
}

/** Opens the form from the empty page and fills in an account and what applies may do. */
async function fillTheForm() {
  fireEvent.click(await screen.findByRole("button", { name: "Connect AWS" }));
  type(screen.getByRole("textbox", { name: "AWS account ID" }), "1234-5678-9012");
  fireEvent.click(screen.getByRole("radio", { name: /^Change everything but IAM/ }));
}

/** What the page sent the stack's connection, by method. */
function sent(requests: { method: string; url: string; body: unknown }[], method: string) {
  return requests.filter((request) => request.method === method && request.url.startsWith(CONNECTION));
}

describe("CloudCredentialsScreen", () => {
  // The stack's page draws it in its panel, under the stack's own h1.
  it("titles its panel Cloud credentials", async () => {
    routesWith();

    renderCloudCredentials();

    expect(await screen.findByRole("heading", { level: 2 })).toHaveTextContent("Cloud credentials");
  });

  // @openspec ui/cloud-credentials#a-stack-that-isnt-connected
  it("offers Connect AWS on a stack that isn't connected", async () => {
    routesWith();

    renderCloudCredentials();

    expect(await screen.findByText("Payments isn't connected to AWS")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#a-stack-that-isnt-connected
  it("says the stack isn't connected when its Environment names a role and doesn't turn signing in on", async () => {
    routesWith({ credentials: [buildCredential("OPENPLAN_AWS_RUN_ROLE_ARN", { value: "arn:aws:iam::123456789012:role/payments-terraform" })] });

    renderCloudCredentials();

    expect(await screen.findByText("Payments isn't connected to AWS")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#setting-it-up-yourself
  it("leads to how to set AWS up by hand while nothing is connected", async () => {
    routesWith();

    renderCloudCredentials();

    expect(await screen.findByRole("link", { name: /^Set it up yourself, with Terraform or the CLI/ })).toHaveAttribute("href", expect.stringMatching(/workload-identity\.md#set-up-aws-by-hand$/));
  });

  // @openspec ui/cloud-credentials#still-loading
  it("says it is loading the cloud credentials until the connection arrives", async () => {
    // A viewer's page waits for the stack and its connection alone.
    routesWith({ connection: never, capabilities: {} });
    renderCloudCredentials();

    await screen.findByText("How the templates in Payments sign in to AWS.");

    expect(screen.getByText("Loading cloud credentials…")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#the-connection-cant-be-loaded
  it("says when the cloud credentials fail to load, rather than that nothing is connected", async () => {
    routesWith({ connection: serverError() });

    renderCloudCredentials();

    expect(await screen.findByText("Something went wrong while loading the cloud credentials.")).toBeInTheDocument();
    expect(screen.queryByText("Payments isn't connected to AWS")).not.toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#the-connection-cant-be-loaded
  it("loads the cloud credentials again on Retry", async () => {
    routesWith({ connection: inTurn(serverError(), json(connected)) });
    renderCloudCredentials();

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByText("openplan-payments-9526eddd-plan")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#a-stack-that-isnt-connected
  // @openspec ui/cloud-credentials#opening-the-form
  it("starts the form with plans that read everything, and nothing picked for applies", async () => {
    routesWith();
    renderCloudCredentials();

    fireEvent.click(await screen.findByRole("button", { name: "Connect AWS" }));

    expect(within(screen.getByRole("group", { name: "Plan can" })).getByRole("radio", { name: /^Read everything/ })).toBeChecked();
    expect(within(screen.getByRole("group", { name: "Apply can" })).queryByRole("radio", { checked: true })).not.toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#what-there-is-to-choose-from
  it("offers what plans and applies may do, from AWS's own policies to yours", async () => {
    routesWith();
    renderCloudCredentials();

    fireEvent.click(await screen.findByRole("button", { name: "Connect AWS" }));

    const choices = (group: string) =>
      within(screen.getByRole("group", { name: group }))
        .getAllByRole("radio")
        .map((radio) => radio.closest("label")?.textContent);
    expect(choices("Plan can")).toEqual(["Read everythingReadOnlyAccess", "Use our own policies"]);
    expect(choices("Apply can")).toEqual(["Change everything but IAMPowerUserAccess", "Change everythingAdministratorAccess", "Use our own policies"]);
  });

  // @openspec ui/cloud-credentials#before-you-connect
  it("says in the form what in the Environment will win over the roles, or keep runs from using them", async () => {
    routesWith({
      credentials: [
        buildCredential("AWS_ACCESS_KEY_ID", { sensitive: true, value: undefined }),
        buildCredential("OPENPLAN_AWS_RUN_ROLE_ARN", { value: "arn:aws:iam::123456789012:role/payments-terraform" }),
        buildCredential("OPENPLAN_AWS_PROVIDER_AUTH", { value: "false" })
      ]
    });
    renderCloudCredentials();

    fireEvent.click(await screen.findByRole("button", { name: "Connect AWS" }));

    expect(await findSentence("Payments's Environment sets AWS_ACCESS_KEY_ID and OPENPLAN_AWS_RUN_ROLE_ARN, which runs use ahead of these roles while they're there.")).toBeInTheDocument();
    expect(await findSentence("Payments's Environment sets OPENPLAN_AWS_PROVIDER_AUTH to false, so runs don't sign in with these roles.")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#what-aws-will-create
  it("lists what AWS will create, and what each role may do", async () => {
    routesWith({ identity: workloadIdentity });
    renderCloudCredentials();

    await fillTheForm();

    expect(screen.getAllByRole("term").map((term) => term.textContent)).toEqual(["Identity provider", "Plan role", "Apply role"]);
    expect(screen.getAllByRole("definition").map((definition) => definition.textContent)).toEqual(["openplan.example.com/oidc", "ReadOnlyAccess", "PowerUserAccess"]);
  });

  it("connects a stack in the form and shows Open AWS while waiting", async () => {
    routesWith({ more: { [`PUT ${CONNECTION}`]: json(waiting) } });
    stubOpen();
    renderCloudCredentials();
    await fillTheForm();

    fireEvent.click(screen.getByRole("button", { name: /^Open AWS to create the roles/ }));

    expect(await screen.findByRole("link", { name: /^Open AWS again/ })).toHaveAttribute("href", LINK);
  });

  // @openspec ui/every-page#a-link-to-github-or-aws
  // @openspec ui/cloud-credentials#opening-aws
  it("opens AWS's page for the connection in a new tab", async () => {
    routesWith({ more: { [`PUT ${CONNECTION}`]: json(waiting) } });
    const open = stubOpen();
    renderCloudCredentials();
    await fillTheForm();

    fireEvent.click(screen.getByRole("button", { name: /^Open AWS to create the roles/ }));

    await screen.findByText("waiting for you to finish in AWS");
    expect(open).toHaveBeenCalledWith(LINK, "_blank");
  });

  it("sends the account as typed and the picked policies, and leaves the identity provider to openplan", async () => {
    const requests = routesWith({ more: { [`PUT ${CONNECTION}`]: json(waiting) } });
    stubOpen();
    renderCloudCredentials();
    await fillTheForm();

    fireEvent.click(screen.getByRole("button", { name: /^Open AWS to create the roles/ }));

    await screen.findByText("waiting for you to finish in AWS");
    expect(sent(requests, "PUT")[0].body).toEqual({ account_id: "1234-5678-9012", plan_policy_arns: [READ_ONLY], apply_policy_arns: [POWER_USER] });
  });

  // @openspec ui/cloud-credentials#your-own-policies
  it("sends your own policy ARNs, one per line, blank lines and spaces left out", async () => {
    const requests = routesWith({ more: { [`PUT ${CONNECTION}`]: json(waiting) } });
    stubOpen();
    renderCloudCredentials();
    await fillTheForm();
    const apply = screen.getByRole("group", { name: "Apply can" });
    fireEvent.click(within(apply).getByRole("radio", { name: "Use our own policies" }));

    type(within(apply).getByRole("textbox", { name: "Policy ARNs, one per line" }), "arn:aws:iam::123456789012:policy/deploy\n\n  arn:aws:iam::aws:policy/AmazonS3FullAccess  \n");
    fireEvent.click(screen.getByRole("button", { name: /^Open AWS to create the roles/ }));

    await screen.findByText("waiting for you to finish in AWS");
    expect(sent(requests, "PUT")[0].body).toMatchObject({
      apply_policy_arns: ["arn:aws:iam::123456789012:policy/deploy", "arn:aws:iam::aws:policy/AmazonS3FullAccess"]
    });
  });

  // @openspec ui/cloud-credentials#your-own-policies
  it("sends your own policy ARNs for plans", async () => {
    const requests = routesWith({ more: { [`PUT ${CONNECTION}`]: json(waiting) } });
    stubOpen();
    renderCloudCredentials();
    await fillTheForm();
    const plan = screen.getByRole("group", { name: "Plan can" });
    fireEvent.click(within(plan).getByRole("radio", { name: "Use our own policies" }));

    type(within(plan).getByRole("textbox", { name: "Policy ARNs, one per line" }), "arn:aws:iam::123456789012:policy/read-network");
    fireEvent.click(screen.getByRole("button", { name: /^Open AWS to create the roles/ }));

    await screen.findByText("waiting for you to finish in AWS");
    expect(sent(requests, "PUT")[0].body).toMatchObject({ plan_policy_arns: ["arn:aws:iam::123456789012:policy/read-network"], apply_policy_arns: [POWER_USER] });
  });

  // @openspec ui/cloud-credentials#an-account-id-that-is-missing-or-wrong
  it("says on its field that an account ID is 12 digits when the API refuses one", async () => {
    routesWith({ more: { [`PUT ${CONNECTION}`]: invalidFields({ pointer: "#/account_id", issue: "invalid_format", detail: "account_id must be 12 digits" }) } });
    stubOpen();
    renderCloudCredentials();
    await fillTheForm();

    fireEvent.click(screen.getByRole("button", { name: /^Open AWS to create the roles/ }));

    expect(await screen.findByRole("textbox", { name: "AWS account ID" })).toHaveAccessibleDescription("An AWS account ID is 12 digits");
  });

  // @openspec ui/cloud-credentials#an-account-id-that-is-missing-or-wrong
  it("asks for the account before sending anything", async () => {
    const requests = routesWith();
    renderCloudCredentials();
    fireEvent.click(await screen.findByRole("button", { name: "Connect AWS" }));
    fireEvent.click(screen.getByRole("radio", { name: /^Change everything but IAM/ }));

    fireEvent.click(screen.getByRole("button", { name: /^Open AWS to create the roles/ }));

    expect(screen.getByRole("textbox", { name: "AWS account ID" })).toHaveAccessibleDescription("Type the 12-digit AWS account ID");
    expect(sent(requests, "PUT")).toHaveLength(0);
  });

  // @openspec ui/cloud-credentials#nothing-chosen-for-applies
  it("asks what applies can do before sending anything", async () => {
    const requests = routesWith();
    renderCloudCredentials();
    fireEvent.click(await screen.findByRole("button", { name: "Connect AWS" }));
    type(screen.getByRole("textbox", { name: "AWS account ID" }), "123456789012");

    fireEvent.click(screen.getByRole("button", { name: /^Open AWS to create the roles/ }));

    expect(screen.getByRole("group", { name: "Apply can" })).toHaveAccessibleDescription("Pick what applies can do");
    expect(sent(requests, "PUT")).toHaveLength(0);
  });

  it("clears a choice's error once another preset is picked", async () => {
    routesWith({ more: { [`PUT ${CONNECTION}`]: invalidFields({ pointer: "#/apply_policy_arns", issue: "invalid", detail: "apply_policy_arns takes at most 10 policies" }) } });
    stubOpen();
    renderCloudCredentials();
    await fillTheForm();
    fireEvent.click(screen.getByRole("button", { name: /^Open AWS to create the roles/ }));
    const apply = await screen.findByRole("group", { name: "Apply can", description: /./ });

    fireEvent.click(within(apply).getByRole("radio", { name: /^Change everything\s*AdministratorAccess$/ }));

    expect(apply).not.toHaveAccessibleDescription();
  });

  it("keeps the apply choice's error while the account is typed", async () => {
    routesWith();
    renderCloudCredentials();
    fireEvent.click(await screen.findByRole("button", { name: "Connect AWS" }));
    fireEvent.click(screen.getByRole("button", { name: /^Open AWS to create the roles/ }));

    type(screen.getByRole("textbox", { name: "AWS account ID" }), "123456789012");

    expect(screen.getByText("Pick what applies can do")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#a-line-that-isnt-a-policy
  it("puts a refused policy ARN on its line", async () => {
    routesWith({ more: { [`PUT ${CONNECTION}`]: invalidFields({ pointer: "#/apply_policy_arns/1", detail: "not an IAM policy ARN" }) } });
    stubOpen();
    renderCloudCredentials();
    await fillTheForm();
    const apply = screen.getByRole("group", { name: "Apply can" });
    fireEvent.click(within(apply).getByRole("radio", { name: "Use our own policies" }));
    type(within(apply).getByRole("textbox", { name: "Policy ARNs, one per line" }), `${POWER_USER}\nPowerUser`);

    fireEvent.click(screen.getByRole("button", { name: /^Open AWS to create the roles/ }));

    expect(await within(apply).findByRole("textbox", { name: "Policy ARNs, one per line" })).toHaveAccessibleDescription(
      "Line 2 isn't an IAM policy ARN, such as arn:aws:iam::aws:policy/ReadOnlyAccess"
    );
  });

  // @openspec ui/cloud-credentials#an-account-id-that-is-missing-or-wrong
  it("opens nothing when the form is refused", async () => {
    routesWith({ more: { [`PUT ${CONNECTION}`]: invalidFields({ pointer: "#/account_id", detail: "account_id must be 12 digits" }) } });
    const open = stubOpen();
    renderCloudCredentials();
    await fillTheForm();

    fireEvent.click(screen.getByRole("button", { name: /^Open AWS to create the roles/ }));

    await screen.findByText("An AWS account ID is 12 digits");
    expect(open).not.toHaveBeenCalled();
  });

  // @openspec ui/cloud-credentials#copying-the-link
  it("copies the link from the form for someone who has the IAM rights", async () => {
    routesWith({ more: { [`PUT ${CONNECTION}`]: json(waiting) } });
    const writeText = stubClipboard();
    renderCloudCredentials();
    await fillTheForm();

    fireEvent.click(screen.getByRole("button", { name: "Copy link" }));

    await screen.findByText("waiting for you to finish in AWS");
    expect(writeText).toHaveBeenCalledWith(LINK);
  });

  it("goes back to not connected when the form is cancelled", async () => {
    routesWith();
    renderCloudCredentials();
    fireEvent.click(await screen.findByRole("button", { name: "Connect AWS" }));

    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));

    expect(screen.getByText("Payments isn't connected to AWS")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#roles-set-by-hand-on-a-stack
  it("says the stack signs in with roles set by hand", async () => {
    routesWith({
      credentials: [
        buildCredential("OPENPLAN_AWS_PROVIDER_AUTH", { value: "true" }),
        buildCredential("OPENPLAN_AWS_PLAN_ROLE_ARN", { value: "arn:aws:iam::123456789012:role/payments-read" }),
        buildCredential("OPENPLAN_AWS_APPLY_ROLE_ARN", { value: "arn:aws:iam::123456789012:role/payments-deploy" })
      ]
    });

    renderCloudCredentials();

    expect(await screen.findByText("signs in with roles set by hand in the Environment")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#roles-set-by-hand-on-a-stack
  it("shows the roles set by hand, and says they win until you remove them", async () => {
    routesWith({
      credentials: [
        buildCredential("OPENPLAN_AWS_PROVIDER_AUTH", { value: "true" }),
        buildCredential("OPENPLAN_AWS_PLAN_ROLE_ARN", { value: "arn:aws:iam::123456789012:role/payments-read" }),
        buildCredential("OPENPLAN_AWS_APPLY_ROLE_ARN", { value: "arn:aws:iam::123456789012:role/payments-deploy" })
      ]
    });

    renderCloudCredentials();

    expect(await findSentence("Entries in Payments's Environment win over a connection, so after you connect, runs keep these roles until you remove them there.")).toBeInTheDocument();
    expect(screen.getByRole("definition", { name: "Plan role" })).toHaveTextContent("arn:aws:iam::123456789012:role/payments-read");
    expect(screen.getByRole("definition", { name: "Apply role" })).toHaveTextContent("arn:aws:iam::123456789012:role/payments-deploy");
  });

  // @openspec ui/cloud-credentials#roles-already-set-by-hand
  it("starts “already registered” ticked over roles set by hand", async () => {
    routesWith({
      credentials: [
        buildCredential("OPENPLAN_AWS_PROVIDER_AUTH", { value: "true" }),
        buildCredential("OPENPLAN_AWS_RUN_ROLE_ARN", { value: "arn:aws:iam::123456789012:role/payments-terraform" })
      ]
    });
    renderCloudCredentials();

    fireEvent.click(await screen.findByRole("button", { name: "Connect AWS" }));

    expect(screen.getByRole("checkbox", { name: "openplan is already registered in this account" })).toBeChecked();
  });

  // @openspec ui/cloud-credentials#an-account-that-was-connected-before
  it("ticks “already registered” for an account where openplan is registered", async () => {
    routesWith({ more: { [IDENTITY_PROVIDER]: json({ account_id: "123456789012", registered: true }) } });
    renderCloudCredentials();

    await fillTheForm();

    expect(await screen.findByRole("checkbox", { name: "openplan is already registered in this account", checked: true })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#what-aws-will-create
  // @openspec ui/cloud-credentials#an-account-that-was-connected-before
  it("leaves the identity provider out of what AWS will create in an account where openplan is registered", async () => {
    routesWith({ more: { [IDENTITY_PROVIDER]: json({ account_id: "123456789012", registered: true }) } });
    renderCloudCredentials();
    await fillTheForm();

    await screen.findByRole("checkbox", { name: "openplan is already registered in this account", checked: true });

    expect(screen.queryByText("Identity provider")).not.toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#saying-that-openplan-isnt-registered
  it("puts the identity provider back in what AWS will create once you untick “already registered”", async () => {
    routesWith({ more: { [IDENTITY_PROVIDER]: json({ account_id: "123456789012", registered: true }) } });
    renderCloudCredentials();
    await fillTheForm();

    fireEvent.click(await screen.findByRole("checkbox", { name: "openplan is already registered in this account", checked: true }));

    expect(screen.getByText("Identity provider")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#saying-that-openplan-isnt-registered
  it("has AWS register openplan once you untick “already registered”", async () => {
    const requests = routesWith({ more: { [IDENTITY_PROVIDER]: json({ account_id: "123456789012", registered: true }), [`PUT ${CONNECTION}`]: json(waiting) } });
    stubOpen();
    renderCloudCredentials();
    await fillTheForm();
    fireEvent.click(await screen.findByRole("checkbox", { name: "openplan is already registered in this account", checked: true }));

    fireEvent.click(screen.getByRole("button", { name: /^Open AWS to create the roles/ }));

    await screen.findByText("waiting for you to finish in AWS");
    expect(sent(requests, "PUT")[0].body).toMatchObject({ create_identity_provider: true });
  });

  it("asks openplan about the account as AWS writes it, without its dashes", async () => {
    const requests = routesWith();
    renderCloudCredentials();

    await fillTheForm();

    await vi.waitFor(() => expect(requests.map((request) => request.url)).toContain(`${IDENTITY_PROVIDER}?account_id=123456789012`));
  });

  // @openspec ui/cloud-credentials#what-aws-has-to-reach
  it("names the issuer AWS fetches openplan's keys from on a stack with no templates", async () => {
    routesWith({ identity: workloadIdentity });
    renderCloudCredentials();

    fireEvent.click(await screen.findByRole("button", { name: "Connect AWS" }));

    expect(
      await findSentence("AWS fetches openplan's signing keys from https://openplan.example.com/oidc, so that address must be reachable from the internet.")
    ).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#what-you-do-in-aws
  it("says step by step what to do in AWS to whoever started it", async () => {
    routesWith({ connection: json(waiting) });
    renderCloudCredentials();

    await screen.findByText("waiting for you to finish in AWS");

    expect(screen.getAllByRole("listitem").map((step) => step.textContent)).toEqual([
      "1In the AWS tab, check the account menu shows 1234-5678-9012, then tick the box under Capabilities and click Create stack.",
      "2Wait for CREATE_COMPLETE, about a minute.",
      "3Come back and tell openplan the roles are there."
    ]);
  });

  // @openspec ui/cloud-credentials#nobody-has-said-so-yet
  it("says who is finishing in AWS to someone else", async () => {
    routesWith({ connection: json({ ...waiting, started_by: "user-2", started_by_display_name: "Sam Park" }) });

    renderCloudCredentials();

    expect(await screen.findByText("waiting for Sam Park to finish in AWS")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#nobody-has-said-so-yet
  it("says how long ago a waiting connection was started", async () => {
    // Started 2026-03-14T05:21Z, seen four days on. Only Date is fake.
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.parse("2026-03-18T05:21:00Z"));
    routesWith({ connection: json(waiting) });
    renderCloudCredentials();

    const time = await screen.findByText("4 days ago");

    expect(time.parentElement).toHaveTextContent("started 4 days ago");
  });

  // @openspec ui/cloud-credentials#the-browser-blocks-aws
  it("says when the browser blocked the AWS tab", async () => {
    routesWith({ more: { [`PUT ${CONNECTION}`]: json(waiting) } });
    vi.spyOn(window, "open").mockReturnValue(null);
    renderCloudCredentials();
    await fillTheForm();

    fireEvent.click(screen.getByRole("button", { name: /^Open AWS to create the roles/ }));

    expect(await screen.findByText("Your browser blocked the AWS tab. Open AWS opens it from here.")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#the-link-cant-be-copied
  it("says when the link couldn't be copied", async () => {
    routesWith({ connection: json(waiting) });
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText: () => Promise.reject(new Error("not allowed")) } });
    renderCloudCredentials();

    fireEvent.click(await screen.findByRole("button", { name: "Copy link" }));

    expect(await screen.findByText("Your browser didn't let openplan copy the link. Copy the address of Open AWS instead.")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#copying-the-link
  it("copies the link of a waiting connection", async () => {
    routesWith({ connection: json(waiting) });
    const writeText = stubClipboard();
    renderCloudCredentials();

    fireEvent.click(await screen.findByRole("button", { name: "Copy link" }));

    expect(writeText).toHaveBeenCalledWith(LINK);
  });

  // @openspec ui/cloud-credentials#saying-they-are-created
  it("shows the roles once the roles are created", async () => {
    routesWith({ connection: json(waiting), more: { [`POST ${CONNECTION}/confirm`]: json(connected) } });
    renderCloudCredentials();

    fireEvent.click(await screen.findByRole("button", { name: "The roles are created" }));

    expect(await screen.findByText("openplan-payments-9526eddd-plan")).toBeInTheDocument();
  });

  it("still shows connected after a re-read that lags the confirmation", async () => {
    // The second read starts before the confirmation and answers after it.
    // Fake timers let the test run out every timer the late answer sets off.
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let answerLate: (answer: Response) => void = () => {};
    const late = new Promise<Response>((resolve) => (answerLate = resolve));
    routesWith({ connection: inTurnAnswers(json(waiting), () => late), more: { [`POST ${CONNECTION}/confirm`]: json(connected) } });
    renderCloudCredentials();
    await screen.findByText("waiting for you to finish in AWS");
    refocus();
    fireEvent.click(screen.getByRole("button", { name: "The roles are created" }));
    await screen.findByText("connected");

    await act(async () => {
      answerLate(json(waiting));
      await vi.advanceTimersByTimeAsync(100);
    });

    expect(screen.getByText("connected")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#someone-else-says-so
  it("shows someone else's confirmation without a reload", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    routesWith({ connection: inTurn(json(othersWaiting), json(connected)) });
    renderCloudCredentials();
    await screen.findByText("waiting for Sam Park to finish in AWS");

    await act(() => vi.advanceTimersByTimeAsync(5000));

    expect(await screen.findByText("connected")).toBeInTheDocument();
  });

  it("reads the connection again when the window gets focus back", async () => {
    routesWith({ connection: inTurn(notFound(), json(othersWaiting)) });
    renderCloudCredentials();
    await screen.findByText("Payments isn't connected to AWS");

    refocus();

    expect(await screen.findByText("waiting for Sam Park to finish in AWS")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#someone-cancelled-it-before-you-confirmed
  it("says the connection was cancelled meanwhile when confirming finds none", async () => {
    routesWith({ connection: inTurn(json(waiting), notFound()), more: { [`POST ${CONNECTION}/confirm`]: notFound() } });
    renderCloudCredentials();

    fireEvent.click(await screen.findByRole("button", { name: "The roles are created" }));

    expect(await screen.findByText("It was cancelled meanwhile, so nothing was confirmed.")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#someone-connected-it-before-you
  it("says who connected the stack meanwhile when starting finds it so", async () => {
    routesWith({ connection: inTurn(notFound(), json(connected)), more: { [`PUT ${CONNECTION}`]: exists() } });
    stubOpen();
    renderCloudCredentials();
    await fillTheForm();

    fireEvent.click(screen.getByRole("button", { name: /^Open AWS to create the roles/ }));

    expect(await screen.findByText("Ada connected it meanwhile, so nothing was started.")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#someone-connected-it-before-you
  it("shows the connection someone made first when starting lost to it", async () => {
    routesWith({ connection: inTurn(notFound(), json(connected)), more: { [`PUT ${CONNECTION}`]: exists() } });
    stubOpen();
    renderCloudCredentials();
    await fillTheForm();

    fireEvent.click(screen.getByRole("button", { name: /^Open AWS to create the roles/ }));

    expect(await screen.findByText("openplan-payments-9526eddd-plan")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#someone-cancelled-it-before-you-confirmed
  it("shows nothing connected when confirming finds it was cancelled", async () => {
    routesWith({ connection: inTurn(json(waiting), notFound()), more: { [`POST ${CONNECTION}/confirm`]: notFound() } });
    renderCloudCredentials();

    fireEvent.click(await screen.findByRole("button", { name: "The roles are created" }));

    expect(await screen.findByText("Payments isn't connected to AWS")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#cancelling
  it("cancels a waiting connection without asking", async () => {
    routesWith({ connection: json({ ...waiting, started_by: "user-2", started_by_display_name: "Sam Park" }), more: { [`DELETE ${CONNECTION}`]: noContent() } });
    renderCloudCredentials();

    fireEvent.click(await screen.findByRole("button", { name: "Cancel" }));

    expect(await screen.findByText("Payments isn't connected to AWS")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#someone-confirmed-it-before-you-cancelled
  it("cancels a waiting connection only while it is still waiting", async () => {
    const requests = routesWith({ connection: json(othersWaiting), more: { [`DELETE ${CONNECTION}`]: noContent() } });
    renderCloudCredentials();

    fireEvent.click(await screen.findByRole("button", { name: "Cancel" }));

    await screen.findByText("Payments isn't connected to AWS");
    expect(sent(requests, "DELETE").map((request) => request.url)).toEqual([`${CONNECTION}?status=waiting`]);
  });

  // @openspec ui/cloud-credentials#someone-confirmed-it-before-you-cancelled
  it("keeps a connection someone confirmed before Cancel, and says who", async () => {
    routesWith({ connection: inTurn(json(othersWaiting), json(connected)), more: { [`DELETE ${CONNECTION}`]: exists() } });
    renderCloudCredentials();

    fireEvent.click(await screen.findByRole("button", { name: "Cancel" }));

    expect(await screen.findByText("Ada confirmed it meanwhile, so it's connected and nothing was removed.")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#someone-confirmed-it-before-you-cancelled
  it("shows the connection someone confirmed when Cancel lost to it", async () => {
    routesWith({ connection: inTurn(json(othersWaiting), json(connected)), more: { [`DELETE ${CONNECTION}`]: exists() } });
    renderCloudCredentials();

    fireEvent.click(await screen.findByRole("button", { name: "Cancel" }));

    expect(await screen.findByText("connected")).toBeInTheDocument();
  });

  it("says what a lost race found in a status region that was there before it", async () => {
    routesWith({ connection: inTurn(json(othersWaiting), json(connected)), more: { [`DELETE ${CONNECTION}`]: exists() } });
    renderCloudCredentials();
    const cancel = await screen.findByRole("button", { name: "Cancel" });
    const regionsBefore = screen.getAllByRole("status");

    fireEvent.click(cancel);

    const notice = await screen.findByText("Ada confirmed it meanwhile, so it's connected and nothing was removed.");
    expect(regionsBefore).toContain(notice.closest("[role=status]"));
  });

  it("holds Cancel while the roles are being confirmed", async () => {
    routesWith({ connection: json(waiting), more: { [`POST ${CONNECTION}/confirm`]: never } });
    renderCloudCredentials();

    fireEvent.click(await screen.findByRole("button", { name: "The roles are created" }));

    expect(screen.getByRole("button", { name: "Cancel" })).toHaveAttribute("aria-disabled", "true");
  });

  it("shows opening AWS again without registering at work, and holds the other writes", async () => {
    routesWith({ connection: json(waiting), more: { [`PUT ${CONNECTION}`]: never } });
    renderCloudCredentials();
    fireEvent.click(await screen.findByRole("button", { name: "It failed in AWS" }));
    const reopen = screen.getByRole("button", { name: /^Tick “openplan is already registered in this account” and open AWS again/ });

    fireEvent.click(reopen);

    expect([reopen, screen.getByRole("button", { name: "The roles are created" })].map((button) => button.getAttribute("aria-disabled"))).toEqual(["true", "true"]);
  });

  it("shows Cancel at work while it cancels", async () => {
    routesWith({ connection: json(othersWaiting), more: { [`DELETE ${CONNECTION}`]: never } });
    renderCloudCredentials();

    fireEvent.click(await screen.findByRole("button", { name: "Cancel" }));

    expect(screen.getByRole("button", { name: "Cancel" })).toHaveAttribute("aria-disabled", "true");
  });

  // @openspec ui/cloud-credentials#until-you-ask
  it("keeps what to do about a failure in AWS closed until you ask", async () => {
    routesWith({ connection: json(waiting) });
    renderCloudCredentials();

    await screen.findByRole("button", { name: "It failed in AWS", expanded: false });

    expect(screen.getByText(/^AWS is signed in to another account\./)).not.toBeVisible();
  });

  // @openspec ui/cloud-credentials#it-failed-in-aws
  it("lists each way AWS fails, with what to do about it", async () => {
    routesWith({ connection: json(waiting) });
    renderCloudCredentials();

    fireEvent.click(await screen.findByRole("button", { name: "It failed in AWS" }));

    expect(screen.getAllByRole("row").map((row) => row.textContent)).toEqual([
      "What AWS showsWhat to do",
      expect.stringMatching(/^“Parameter validation failed.*delete openplan-payments-9526eddd in CloudFormation there, switch to 1234-5678-9012, then open AWS again\.$/),
      expect.stringMatching(/^ROLLBACK_COMPLETE.*Delete openplan-payments-9526eddd in AWS before you open AWS again; its Events tab says why it failed\.$/),
      expect.stringMatching(/^“Resource of type 'AWS::IAM::OIDCProvider'.*openplan is already registered in this account\. .*delete openplan-payments-9526eddd in CloudFormation, then:/),
      expect.stringMatching(/^AccessDeniedYour AWS sign-in can't create IAM roles\. Send the link to someone who can\.$/)
    ]);
  });

  // @openspec ui/cloud-credentials#openplan-was-registered-there-already
  it("opens AWS again without registering openplan when AWS says it is already registered", async () => {
    const requests = routesWith({ connection: json(waiting), more: { [`PUT ${CONNECTION}`]: json({ ...waiting, create_identity_provider: false }) } });
    stubOpen();
    renderCloudCredentials();
    fireEvent.click(await screen.findByRole("button", { name: "It failed in AWS" }));

    fireEvent.click(screen.getByRole("button", { name: /^Tick “openplan is already registered in this account” and open AWS again/ }));

    await vi.waitFor(() => expect(sent(requests, "PUT")).toHaveLength(1));
    expect(sent(requests, "PUT")[0].body).toEqual({
      account_id: "123456789012",
      plan_policy_arns: [READ_ONLY],
      apply_policy_arns: [POWER_USER],
      create_identity_provider: false
    });
  });

  // @openspec ui/cloud-credentials#openplan-was-registered-there-already
  it("opens AWS again in a new tab when AWS says openplan is already registered", async () => {
    routesWith({ connection: json(waiting), more: { [`PUT ${CONNECTION}`]: json({ ...waiting, create_identity_provider: false }) } });
    const open = stubOpen();
    renderCloudCredentials();
    fireEvent.click(await screen.findByRole("button", { name: "It failed in AWS" }));

    fireEvent.click(screen.getByRole("button", { name: /^Tick “openplan is already registered in this account” and open AWS again/ }));

    await vi.waitFor(() => expect(open).toHaveBeenCalledWith(LINK, "_blank"));
  });

  // @openspec ui/cloud-credentials#a-stack-that-is-connected
  it("shows the account, both roles and their policies, who signs in with them, and who connected it", async () => {
    routesWith({ connection: json({ ...connected, connected_by: "user-2", connected_by_display_name: "Sam Park" }) });
    renderCloudCredentials();

    await screen.findByText("connected");

    expect(screen.getByRole("definition", { name: "Account" })).toHaveTextContent("123456789012");
    expect(screen.getByRole("definition", { name: "Plan role" })).toHaveTextContent("openplan-payments-9526eddd-planpolicy: ReadOnlyAccess");
    expect(screen.getByRole("definition", { name: "Apply role" })).toHaveTextContent("openplan-payments-9526eddd-applypolicy: PowerUserAccess");
    expect(screen.getByRole("definition", { name: "Who signs in with it" })).toHaveTextContent("Every template in Payments");
    expect(screen.getByRole("definition", { name: "Connected" })).toHaveTextContent(/ by Sam Park$/);
  });

  // @openspec ui/cloud-credentials#a-key-or-a-role-in-the-environment
  it("tells you keys in the Environment win over the roles", async () => {
    routesWith({ connection: json(connected), credentials: [buildCredential("AWS_ACCESS_KEY_ID", { sensitive: true, value: undefined })] });

    renderCloudCredentials();

    expect(await findSentence("Payments's Environment sets AWS_ACCESS_KEY_ID, which runs use ahead of these roles while it's there.")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#an-environment-that-cant-be-loaded
  it("shows the connection all the same when the Environment fails to load", async () => {
    routesWith({ connection: json(connected), more: { [CREDENTIALS]: serverError() } });

    renderCloudCredentials();

    expect(await screen.findByText("openplan-payments-9526eddd-plan")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#a-key-or-a-role-in-the-environment
  it("tells you a run role set by hand in the Environment wins over the roles", async () => {
    routesWith({ connection: json(connected), credentials: [buildCredential("OPENPLAN_AWS_RUN_ROLE_ARN", { value: "arn:aws:iam::123456789012:role/payments-terraform" })] });

    renderCloudCredentials();

    expect(await findSentence("Payments's Environment sets OPENPLAN_AWS_RUN_ROLE_ARN, which runs use ahead of these roles while it's there.")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#signing-in-turned-off-by-the-environment
  it("says runs don't sign in when the Environment turns AWS sign-in off", async () => {
    routesWith({ connection: json(connected), credentials: [buildCredential("OPENPLAN_AWS_PROVIDER_AUTH", { value: "false" })] });

    renderCloudCredentials();

    expect(await findSentence("Payments's Environment sets OPENPLAN_AWS_PROVIDER_AUTH to false, so runs don't sign in with these roles.")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#a-switch-kept-as-a-secret
  it("says runs sign in only if the switch is true when the Environment keeps it as a secret", async () => {
    routesWith({ connection: json(connected), credentials: [buildCredential("OPENPLAN_AWS_PROVIDER_AUTH", { sensitive: true, value: undefined })] });

    renderCloudCredentials();

    expect(await findSentence("Payments's Environment sets OPENPLAN_AWS_PROVIDER_AUTH as a secret, so runs sign in with these roles only if it is true.")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#a-setting-that-breaks-signing-in
  it("says runs can't sign in when the Environment asks AWS for another audience", async () => {
    routesWith({ connection: json(connected), credentials: [buildCredential("OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE", { value: "api://openplan" })] });

    renderCloudCredentials();

    expect(
      await findSentence("Payments's Environment sets OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE, so runs ask AWS for an audience these roles don't trust and can't sign in with them.")
    ).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#each-template
  it("lists which connection each template's plans and applies sign in with", async () => {
    const network = buildStackTemplate({ id: "st-1", workspace_name: "network" });
    const dns = buildStackTemplate({ id: "st-2", workspace_name: "dns" });
    routesWith({
      connection: json(connected),
      templates: [network, dns],
      more: {
        [TEMPLATE_CONNECTIONS]: list([buildAWSConnection({ scope: "stack_template", stack_template_id: "st-2", account_id: "444455556666" })])
      }
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "dns its own connection its own connection 444455556666" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#each-template
  it("gives a template no own connection when the stack's list holds only another's", async () => {
    const network = buildStackTemplate({ id: "st-1", workspace_name: "network" });
    const dns = buildStackTemplate({ id: "st-2", workspace_name: "dns" });
    routesWith({
      connection: json(connected),
      templates: [network, dns],
      more: { [TEMPLATE_CONNECTIONS]: list([buildAWSConnection({ scope: "stack_template", stack_template_id: "st-2", account_id: "444455556666" })]) }
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "network this connection this connection 123456789012" })).toBeInTheDocument();
  });

  it("gives a template none of another's Environment from the stack's list", async () => {
    const network = buildStackTemplate({ id: "st-1", workspace_name: "network" });
    const dns = buildStackTemplate({ id: "st-2", workspace_name: "dns" });
    routesWith({
      connection: json(connected),
      templates: [network, dns],
      more: { [TEMPLATE_CREDENTIALS]: list([buildCredential("AWS_ACCESS_KEY_ID", { stack_template_id: "st-2", scope: "stack_template", sensitive: true, value: undefined })]) }
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "network this connection this connection 123456789012" })).toBeInTheDocument();
  });

  // Issue #854: a request a row made 60 for a stack of 30 templates.
  it("reads every template's connection and Environment in one request each", async () => {
    const requests = routesWith({
      connection: json(connected),
      templates: [
        buildStackTemplate({ id: "st-1", workspace_name: "network" }),
        buildStackTemplate({ id: "st-2", workspace_name: "dns" }),
        buildStackTemplate({ id: "st-3", workspace_name: "queues" })
      ]
    });
    renderCloudCredentials();

    await screen.findByRole("row", { name: "queues this connection this connection 123456789012" });

    expect(requests.map((request) => request.url).filter((url) => url.startsWith(`${STACK}/template-`) || url.includes("/stack-templates/"))).toEqual([
      TEMPLATE_CONNECTIONS,
      TEMPLATE_CREDENTIALS
    ]);
  });

  it("shows a template's own connection made meanwhile when the window gets focus back", async () => {
    routesWith({
      connection: json(connected),
      templates: [buildStackTemplate({ id: "st-2", workspace_name: "dns" })],
      more: { [TEMPLATE_CONNECTIONS]: inTurn(list([]), list([buildAWSConnection({ scope: "stack_template", stack_template_id: "st-2", account_id: "444455556666" })])) }
    });
    renderCloudCredentials();
    await screen.findByRole("row", { name: "dns this connection this connection 123456789012" });

    refocus();

    expect(await screen.findByRole("row", { name: "dns its own connection its own connection 444455556666" })).toBeInTheDocument();
  });

  // A template's own connection waits on its own page, which polls it there.
  it("doesn't poll the templates' connections while one of them waits", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const requests = routesWith({
      connection: json(connected),
      templates: [buildStackTemplate({ id: "st-2", workspace_name: "dns" })],
      more: { [TEMPLATE_CONNECTIONS]: list([{ ...waiting, scope: "stack_template", stack_template_id: "st-2" }]) }
    });
    renderCloudCredentials();
    await screen.findByRole("row", { name: "dns this connection this connection 123456789012" });

    // Two of the stack's own waiting poll, 5 s each.
    await act(() => vi.advanceTimersByTimeAsync(10_000));

    expect(requests.filter((request) => request.url === TEMPLATE_CONNECTIONS)).toHaveLength(1);
  });

  // Two installs of one template share its catalogue name, whoami; their keys tell them apart.
  // @openspec ui/every-page#the-same-name-twice-on-a-stack
  it("tags two installs that share a name with their keys", async () => {
    const euWest = buildStackTemplate({ id: "st-1", key: "eu-west", display_name: "whoami" });
    const usEast = buildStackTemplate({ id: "st-2", key: "us-east", display_name: "whoami" });
    routesWith({
      connection: json(connected),
      templates: [euWest, usEast],
      more: {
        [TEMPLATE_CONNECTIONS]: list([buildAWSConnection({ scope: "stack_template", stack_template_id: "st-2", account_id: "444455556666" })])
      }
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "whoami · us-east its own connection its own connection 444455556666" })).toBeInTheDocument();
  });

  it("names the columns Plans and Applies", async () => {
    routesWith({ connection: json(connected), templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })] });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "Template Plans Applies Account" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#the-templates-connections-are-still-loading
  it("says a template's connection is still loading", async () => {
    routesWith({ connection: json(connected), templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })], more: { [TEMPLATE_CONNECTIONS]: never } });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "network loading" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#the-templates-connections-cant-be-loaded
  it("says when a template's connection couldn't be read", async () => {
    routesWith({
      connection: json(connected),
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })],
      more: { [TEMPLATE_CONNECTIONS]: problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500) }
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "network couldn't load" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#the-templates-connections-cant-be-loaded
  it("still names the Environment's key when a template's connection couldn't be read", async () => {
    routesWith({
      connection: json(connected),
      credentials: [buildCredential("AWS_ACCESS_KEY_ID", { sensitive: true, value: undefined })],
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })],
      more: { [TEMPLATE_CONNECTIONS]: serverError() }
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "network the Environment's key the Environment's key" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#something-set-on-another-page
  it("links a template's own connection to the template's tab", async () => {
    routesWith({
      connection: json(connected),
      templates: [buildStackTemplate({ id: "st-2", workspace_name: "dns" })],
      more: { [TEMPLATE_CONNECTIONS]: list([buildAWSConnection({ scope: "stack_template", stack_template_id: "st-2", account_id: "444455556666" })]) }
    });

    renderCloudCredentials();

    // One link for plans, one for applies.
    expect((await screen.findAllByRole("link", { name: "its own connection" })).map((link) => link.getAttribute("href"))).toEqual([
      "/stacks/stack-1/templates/st-2/cloud-credentials",
      "/stacks/stack-1/templates/st-2/cloud-credentials"
    ]);
  });

  // @openspec ui/cloud-credentials#each-template
  it("says a template signs in with the Environment's key when the stack's Environment sets one", async () => {
    routesWith({
      connection: json(connected),
      credentials: [buildCredential("AWS_ACCESS_KEY_ID", { sensitive: true, value: undefined })],
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })]
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "network the Environment's key the Environment's key" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#more-than-one-thing-could-sign-it-in
  it("says a key in a template's own Environment wins over its own connection", async () => {
    routesWith({
      connection: json(connected),
      templates: [buildStackTemplate({ id: "st-2", workspace_name: "dns" })],
      more: {
        [TEMPLATE_CONNECTIONS]: list([buildAWSConnection({ scope: "stack_template", stack_template_id: "st-2", account_id: "444455556666" })]),
        [TEMPLATE_CREDENTIALS]: list([buildCredential("AWS_ACCESS_KEY_ID", { stack_template_id: "st-2", scope: "stack_template", sensitive: true, value: undefined })])
      }
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "dns its Environment's key its Environment's key" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#more-than-one-thing-could-sign-it-in
  it("says a key in the stack's Environment wins over a template's own connection", async () => {
    routesWith({
      connection: json(connected),
      credentials: [buildCredential("AWS_ACCESS_KEY_ID", { sensitive: true, value: undefined })],
      templates: [buildStackTemplate({ id: "st-2", workspace_name: "dns" })],
      more: { [TEMPLATE_CONNECTIONS]: list([buildAWSConnection({ scope: "stack_template", stack_template_id: "st-2", account_id: "444455556666" })]) }
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "dns the Environment's key the Environment's key" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#more-than-one-thing-could-sign-it-in
  it("says a template's own connection wins over a role the stack's Environment sets", async () => {
    routesWith({
      connection: json(connected),
      credentials: [buildCredential("OPENPLAN_AWS_RUN_ROLE_ARN", { value: "arn:aws:iam::210987654321:role/payments-terraform" })],
      templates: [buildStackTemplate({ id: "st-2", workspace_name: "dns" })],
      more: { [TEMPLATE_CONNECTIONS]: list([buildAWSConnection({ scope: "stack_template", stack_template_id: "st-2", account_id: "444455556666" })]) }
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "dns its own connection its own connection 444455556666" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#more-than-one-thing-could-sign-it-in
  it("says a key in the stack's Environment wins over a role in a template's own", async () => {
    routesWith({
      connection: json(connected),
      credentials: [buildCredential("AWS_ACCESS_KEY_ID", { sensitive: true, value: undefined })],
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })],
      more: { [TEMPLATE_CREDENTIALS]: list([networkRunRole]) }
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "network the Environment's key the Environment's key" })).toBeInTheDocument();
  });

  // The roles the stack's Environment sets, those the template's sets, and
  // which sign its plans and its applies in.
  const stackPlanRole = buildCredential("OPENPLAN_AWS_PLAN_ROLE_ARN", { value: "arn:aws:iam::210987654321:role/payments-read" });
  const stackApplyRole = buildCredential("OPENPLAN_AWS_APPLY_ROLE_ARN", { value: "arn:aws:iam::210987654321:role/payments-deploy" });
  const stackRunRole = buildCredential("OPENPLAN_AWS_RUN_ROLE_ARN", { value: "arn:aws:iam::210987654321:role/payments-terraform" });
  const networkPlanRole = buildCredential("OPENPLAN_AWS_PLAN_ROLE_ARN", { stack_template_id: "st-1", scope: "stack_template", value: "arn:aws:iam::777788889999:role/network-read" });
  const networkApplyRole = buildCredential("OPENPLAN_AWS_APPLY_ROLE_ARN", { stack_template_id: "st-1", scope: "stack_template", value: "arn:aws:iam::777788889999:role/network-deploy" });
  it.each([
    // @openspec ui/cloud-credentials#one-role-for-both-set-on-the-template
    ["a template's role for both wins over the stack's for plans and for applies", [stackPlanRole, stackApplyRole], [networkRunRole], "network its Environment's role its Environment's role 444455556666"],
    // @openspec ui/cloud-credentials#a-role-for-plans-or-applies-alone
    ["a template's role for plans leaves applies to the stack's role for both", [stackRunRole], [networkPlanRole], "network its Environment's role the Environment's role 777788889999 210987654321"],
    // @openspec ui/cloud-credentials#a-role-for-plans-or-applies-alone
    ["a template's role for applies leaves plans to the stack's role for both", [stackRunRole], [networkApplyRole], "network the Environment's role its Environment's role 210987654321 777788889999"],
    // @openspec ui/cloud-credentials#two-roles-in-one-environment
    ["a role for plans wins over one for both in the same Environment", [], [networkPlanRole, networkRunRole], "network its Environment's role its Environment's role 777788889999 444455556666"]
  ])("says %s", async (_, ofStack, ofTemplate, row) => {
    routesWith({
      connection: json(connected),
      credentials: ofStack,
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })],
      more: { [TEMPLATE_CREDENTIALS]: list(ofTemplate) }
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: row })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#something-set-on-another-page
  it("links a template's key to the template's Environment", async () => {
    routesWith({
      connection: json(connected),
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })],
      more: {
        [TEMPLATE_CREDENTIALS]: list([buildCredential("AWS_ACCESS_KEY_ID", { stack_template_id: "st-1", scope: "stack_template", sensitive: true, value: undefined })])
      }
    });

    renderCloudCredentials();

    expect((await screen.findAllByRole("link", { name: "its Environment's key" })).map((link) => link.getAttribute("href"))).toEqual([
      "/stacks/stack-1/templates/st-1/environment",
      "/stacks/stack-1/templates/st-1/environment"
    ]);
  });

  // @openspec ui/cloud-credentials#each-template
  it("says plans sign in with a plan role the stack's Environment sets and applies with this connection", async () => {
    routesWith({
      connection: json(connected),
      credentials: [buildCredential("OPENPLAN_AWS_PLAN_ROLE_ARN", { value: "arn:aws:iam::123456789012:role/payments-read-only" })],
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })]
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "network the Environment's role this connection 123456789012" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#something-set-on-another-page
  it("links a role the stack's Environment sets to the stack's Environment", async () => {
    routesWith({
      connection: json(connected),
      credentials: [buildCredential("OPENPLAN_AWS_PLAN_ROLE_ARN", { value: "arn:aws:iam::123456789012:role/payments-read-only" })],
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })]
    });

    renderCloudCredentials();

    expect(await screen.findByRole("link", { name: "the Environment's role" })).toHaveAttribute("href", "/stacks/stack-1/environment");
  });

  // @openspec ui/cloud-credentials#each-template
  it("signs both phases in with a run role the stack's Environment sets, in the role's account", async () => {
    routesWith({
      connection: json(connected),
      credentials: [buildCredential("OPENPLAN_AWS_RUN_ROLE_ARN", { value: "arn:aws:iam::210987654321:role/payments-terraform" })],
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })]
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "network the Environment's role the Environment's role 210987654321" })).toBeInTheDocument();
  });

  it("lists both accounts when plans and applies sign in to different ones", async () => {
    routesWith({
      connection: json(connected),
      credentials: [buildCredential("OPENPLAN_AWS_APPLY_ROLE_ARN", { value: "arn:aws:iam::210987654321:role/payments-deploy" })],
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })]
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "network this connection the Environment's role 123456789012 210987654321" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#more-than-one-thing-could-sign-it-in
  it("says a role in a template's own Environment wins over its own connection's", async () => {
    routesWith({
      connection: json(connected),
      templates: [buildStackTemplate({ id: "st-2", workspace_name: "dns" })],
      more: {
        [TEMPLATE_CONNECTIONS]: list([buildAWSConnection({ scope: "stack_template", stack_template_id: "st-2", account_id: "444455556666" })]),
        [TEMPLATE_CREDENTIALS]: list([buildCredential("OPENPLAN_AWS_APPLY_ROLE_ARN", { stack_template_id: "st-2", scope: "stack_template", value: "arn:aws:iam::444455556666:role/dns-deploy" })])
      }
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "dns its own connection its Environment's role 444455556666" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#something-set-on-another-page
  it("links a role in a template's own Environment to the template's Environment", async () => {
    routesWith({
      connection: json(connected),
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })],
      more: {
        [TEMPLATE_CREDENTIALS]: list([buildCredential("OPENPLAN_AWS_PLAN_ROLE_ARN", { stack_template_id: "st-1", scope: "stack_template", value: "arn:aws:iam::123456789012:role/network-read" })])
      }
    });

    renderCloudCredentials();

    expect(await screen.findByRole("link", { name: "its Environment's role" })).toHaveAttribute("href", "/stacks/stack-1/templates/st-1/environment");
  });

  it("says a run role in a template's Environment replaces both of this connection's roles", async () => {
    routesWith({
      connection: json(connected),
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })],
      more: {
        [TEMPLATE_CREDENTIALS]: list([buildCredential("OPENPLAN_AWS_RUN_ROLE_ARN", { stack_template_id: "st-1", scope: "stack_template", value: "arn:aws:iam::123456789012:role/network-terraform" })])
      }
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "network its Environment's role its Environment's role 123456789012" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#signing-in-is-turned-off
  it("says a template doesn't sign in when the stack's Environment turns sign-in off", async () => {
    routesWith({
      connection: json(connected),
      credentials: [buildCredential("OPENPLAN_AWS_PROVIDER_AUTH", { value: "false" })],
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })]
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "network doesn't sign in doesn't sign in" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#signing-in-would-fail
  it("says a template can't sign in when the switch is neither true nor false, which fails its runs", async () => {
    routesWith({
      connection: json(connected),
      credentials: [buildCredential("OPENPLAN_AWS_PROVIDER_AUTH", { value: "yes" })],
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })]
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "network can't sign in can't sign in" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#signing-in-would-fail
  it("says a template can't sign in when the switch is neither true nor false, even with a key", async () => {
    routesWith({
      connection: json(connected),
      credentials: [buildCredential("AWS_ACCESS_KEY_ID", { sensitive: true, value: undefined }), buildCredential("OPENPLAN_AWS_PROVIDER_AUTH", { value: "yes" })],
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })]
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "network can't sign in can't sign in" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#signing-in-would-fail
  it("says a key wins over a connection's role that asks for another audience", async () => {
    routesWith({
      connection: json(connected),
      credentials: [buildCredential("AWS_ACCESS_KEY_ID", { sensitive: true, value: undefined }), buildCredential("OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE", { value: "api://openplan" })],
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })]
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "network the Environment's key the Environment's key" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#a-setting-that-breaks-signing-in
  it("says runs fail when the stack's Environment sets the switch to neither true nor false", async () => {
    routesWith({ connection: json(connected), credentials: [buildCredential("OPENPLAN_AWS_PROVIDER_AUTH", { value: "yes" })] });

    renderCloudCredentials();

    expect(await findSentence("Payments's Environment sets OPENPLAN_AWS_PROVIDER_AUTH to yes, which is neither true nor false, so runs fail before they sign in.")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#signing-in-would-fail
  it("says a template can't sign in with this connection's roles when the stack's Environment asks for another audience", async () => {
    routesWith({
      connection: json(connected),
      credentials: [buildCredential("OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE", { value: "api://openplan" })],
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })]
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "network can't sign in can't sign in" })).toBeInTheDocument();
  });

  it("leaves a role set by hand to trust the audience the stack's Environment asks for", async () => {
    routesWith({
      connection: json(connected),
      credentials: [
        buildCredential("OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE", { value: "api://openplan" }),
        buildCredential("OPENPLAN_AWS_RUN_ROLE_ARN", { value: "arn:aws:iam::123456789012:role/payments-terraform" })
      ],
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })]
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "network the Environment's role the Environment's role 123456789012" })).toBeInTheDocument();
  });

  it("says a template's own connection sits above the stack's Environment", async () => {
    routesWith({
      connection: json(connected),
      credentials: [buildCredential("OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE", { value: "api://openplan" })],
      templates: [buildStackTemplate({ id: "st-2", workspace_name: "dns" })],
      more: { [TEMPLATE_CONNECTIONS]: list([buildAWSConnection({ scope: "stack_template", stack_template_id: "st-2", account_id: "444455556666" })]) }
    });

    renderCloudCredentials();

    expect(await screen.findByRole("row", { name: "dns its own connection its own connection 444455556666" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#what-only-those-who-manage-access-are-told
  it("doesn't read a template's Environment for a viewer, who can't", async () => {
    const requests = routesWith({
      connection: json(connected),
      capabilities: {},
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })]
    });
    renderCloudCredentials();

    await screen.findByRole("row", { name: "network this connection this connection 123456789012" });

    expect(requests.map((request) => request.url)).not.toContain(TEMPLATE_CREDENTIALS);
  });

  // @openspec ui/every-page#before-it-does-it
  // @openspec ui/cloud-credentials#disconnecting-a-stack
  it("asks before disconnecting and says what stays in AWS", async () => {
    const requests = routesWith({ connection: json(connected) });
    renderCloudCredentials();

    fireEvent.click(await screen.findByRole("button", { name: "Disconnect" }));

    expect(screen.getByRole("group", { name: "Confirm" })).toHaveTextContent(
      "Disconnect Payments from AWS?Runs stop signing in with these roles. The roles stay in AWS until you delete the stack openplan-payments-9526eddd there, and openplan's identity provider stays even then, since other connections in this account may use it."
    );
    expect(sent(requests, "DELETE")).toHaveLength(0);
  });

  it("removes a connected connection outright", async () => {
    const requests = routesWith({ connection: json(connected), more: { [`DELETE ${CONNECTION}`]: noContent() } });
    renderCloudCredentials();
    fireEvent.click(await screen.findByRole("button", { name: "Disconnect" }));

    fireEvent.click(screen.getByRole("button", { name: "Disconnect AWS" }));

    await screen.findByText("Payments isn't connected to AWS");
    expect(sent(requests, "DELETE").map((request) => request.url)).toEqual([CONNECTION]);
  });

  // @openspec ui/cloud-credentials#once-a-stack-is-disconnected
  it("disconnects once you confirm", async () => {
    routesWith({ connection: json(connected), more: { [`DELETE ${CONNECTION}`]: noContent() } });
    renderCloudCredentials();
    fireEvent.click(await screen.findByRole("button", { name: "Disconnect" }));

    fireEvent.click(screen.getByRole("button", { name: "Disconnect AWS" }));

    expect(await screen.findByText("Payments isn't connected to AWS")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#someone-who-may-only-look
  it("shows a viewer the connection without the buttons", async () => {
    routesWith({ connection: json(connected), capabilities: {} });
    renderCloudCredentials();

    await screen.findByText("openplan-payments-9526eddd-plan");

    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#someone-who-may-only-look-while-it-waits
  it("shows a viewer who is finishing in AWS, and that runs wait for the roles, without the buttons", async () => {
    routesWith({ connection: json(othersWaiting), capabilities: {} });
    renderCloudCredentials();

    await screen.findByText("waiting for Sam Park to finish in AWS");

    expect(screen.getByText("Runs sign in with these roles only once the roles are created.")).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#what-only-those-who-manage-access-are-told
  it("says nothing to a viewer of what the Environment sets", async () => {
    routesWith({
      connection: json(connected),
      capabilities: {},
      credentials: [buildCredential("AWS_ACCESS_KEY_ID", { sensitive: true, value: undefined })],
      templates: [buildStackTemplate({ id: "st-1", workspace_name: "network" })]
    });
    renderCloudCredentials();

    await screen.findByRole("row", { name: "network this connection this connection 123456789012" });

    expect(screen.queryByText(/Environment sets/)).not.toBeInTheDocument();
  });

  it("doesn't read the Environment for a viewer, who can't", async () => {
    const requests = routesWith({ connection: json(connected), capabilities: {} });
    renderCloudCredentials();

    await screen.findByText("openplan-payments-9526eddd-plan");

    expect(requests.map((request) => request.url)).not.toContain(CREDENTIALS);
  });

  // @openspec ui/cloud-credentials#nothing-connected-and-you-may-only-look
  it("tells a viewer who can connect the stack, rather than what to do", async () => {
    routesWith({ capabilities: {} });

    renderCloudCredentials();

    expect(
      await screen.findByText("Someone who manages Payments's credentials can connect it, so its plans sign in to AWS with a read role and its applies with a write role.")
    ).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#a-stack-that-isnt-connected
  // @openspec ui/cloud-credentials#nothing-connected-and-you-may-only-look
  it("offers a viewer nothing to connect", async () => {
    routesWith({ capabilities: {} });
    renderCloudCredentials();

    await screen.findByText("Payments isn't connected to AWS");

    expect(screen.queryByRole("button", { name: "Connect AWS" })).not.toBeInTheDocument();
  });
});
