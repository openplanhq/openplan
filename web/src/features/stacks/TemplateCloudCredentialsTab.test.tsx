import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { CredentialMetadata } from "../../api/types";
import type { StackCapabilities } from "../../auth/types";
import { buildAWSConnection, buildCredential, buildStackTemplate, buildStackView } from "../../test/builders";
import { inTurn, json, noContent, problem, stubRoutes } from "../../test/fetch";
import { renderTemplateSection } from "../../test/render";
import TemplateCloudCredentialsTab from "./TemplateCloudCredentialsTab";

// A template's Cloud credentials tab: the stack's connection it signs in
// with, or one of its own, through the same form and views as the stack's
// page (CloudCredentialsScreen.test.tsx covers those in full).

const STACK = "/v1/tenants/tenant-1/stacks/stack-1";
const STACK_CONNECTION = `${STACK}/aws-connection`;
const CONNECTION = "/v1/tenants/tenant-1/stack-templates/st-1/aws-connection";
const CREDENTIALS = "/v1/tenants/tenant-1/stack-templates/st-1/credentials";

const LINK = "https://console.aws.amazon.com/cloudformation/home?region=us-east-1#/stacks/quickcreate?stackName=openplan-payments-1d3f20c1";
const stackConnected = buildAWSConnection();
const ownWaiting = buildAWSConnection({
  scope: "stack_template",
  status: "waiting",
  connected_by: null,
  connected_by_display_name: null,
  connected_at: null,
  quick_create_url: LINK
});
const ownConnected = buildAWSConnection({ scope: "stack_template", account_id: "444455556666", plan_role_name: "openplan-payments-1d3f20c1-plan" });
const stackWaiting = buildAWSConnection({ status: "waiting", connected_by: null, connected_by_display_name: null, connected_at: null, started_by: "user-2", started_by_display_name: "Sam Park" });
const notFound = () => problem({ type: "about:blank", title: "Not Found", status: 404 }, 404);
// The stack's Environment signing in with a run role by itself.
const handSet = [
  buildCredential("OPENPLAN_AWS_PROVIDER_AUTH", { value: "true" }),
  buildCredential("OPENPLAN_AWS_RUN_ROLE_ARN", { value: "arn:aws:iam::123456789012:role/payments-terraform" })
];

type Answer = Response | (() => Response | Promise<Response>);

/** Payments with network (st-1) installed, the stack's connection and the template's (none by default), no account openplan is registered in, for its owner unless capabilities say otherwise. */
function routesWith({
  stackConnection = notFound(),
  connection = notFound(),
  credentials = [],
  capabilities = { can_manage_access: true },
  more = {}
}: {
  stackConnection?: Answer;
  connection?: Answer;
  credentials?: CredentialMetadata[];
  capabilities?: Partial<StackCapabilities>;
  more?: Record<string, Answer>;
} = {}) {
  return stubRoutes({
    [STACK]: json(buildStackView(capabilities, [buildStackTemplate({ id: "st-1", workspace_name: "network" })])),
    "/v1/tenants/tenant-1/attention": json({ items: [], next_cursor: null }),
    "/v1/tenants/tenant-1/stack-templates/st-1/runs": json({ items: [], next_cursor: null }),
    [STACK_CONNECTION]: stackConnection,
    [CONNECTION]: connection,
    [CREDENTIALS]: json({ items: credentials, next_cursor: null }),
    [`${STACK}/credentials`]: json({ items: [], next_cursor: null }),
    [`${CONNECTION}/identity-provider`]: json({ account_id: "123456789012", registered: false }),
    ...more
  });
}

function renderTab() {
  return renderTemplateSection("cloud-credentials", <TemplateCloudCredentialsTab />);
}

function type(box: HTMLElement, value: string) {
  fireEvent.change(box, { target: { value } });
}

/** A paragraph whose whole text, mono names included, is sentence. */
function findSentence(sentence: string) {
  return screen.findByText((_, element) => element?.tagName === "P" && element.textContent === sentence);
}

function sentTo(requests: { method: string; url: string; body: unknown }[], method: string, url: string) {
  return requests.filter((request) => request.method === method && request.url === url);
}

describe("TemplateCloudCredentialsTab", () => {
  it("is the lit tab", async () => {
    routesWith();

    renderTab();

    expect(await screen.findByRole("link", { name: "Cloud credentials" })).toHaveAttribute("aria-current", "page");
  });

  // @openspec ui/cloud-credentials#nothing-is-connected
  it("points to the stack's page when the stack isn't connected", async () => {
    routesWith();

    renderTab();

    expect(await screen.findByRole("link", { name: /^Connect every template in Payments/ })).toHaveAttribute("href", "/stacks/stack-1/cloud-credentials");
  });

  // @openspec ui/cloud-credentials#nothing-is-connected
  it("offers to connect every template before only this one", async () => {
    routesWith();
    renderTab();

    const everyTemplate = await screen.findByRole("link", { name: /^Connect every template in Payments/ });

    const onlyThisOne = screen.getByRole("button", { name: "Connect only network" });
    expect(everyTemplate.compareDocumentPosition(onlyThisOne)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  });

  // @openspec ui/cloud-credentials#setting-it-up-yourself
  it("leads to how to set AWS up by hand while nothing is connected", async () => {
    routesWith();

    renderTab();

    expect(await screen.findByRole("link", { name: /^Set it up yourself, with Terraform or the CLI/ })).toHaveAttribute("href", expect.stringMatching(/workload-identity\.md#set-up-aws-by-hand$/));
  });

  // @openspec ui/cloud-credentials#still-loading
  it("says it is loading, rather than that nothing is connected, until its own connection arrives", async () => {
    routesWith({ connection: () => new Promise<Response>(() => {}) });
    const { queryClient } = renderTab();

    // Everything else the tab reads has arrived.
    await waitFor(() => expect(queryClient.isFetching()).toBe(1));

    expect(screen.getByText("Loading cloud credentials…")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#the-connection-cant-be-loaded
  it("says when the template's cloud credentials fail to load, rather than that nothing is connected", async () => {
    routesWith({ connection: problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500) });

    renderTab();

    expect(await screen.findByText("Something went wrong while loading this template's cloud credentials.")).toBeInTheDocument();
    expect(screen.queryByText("network isn't connected to AWS")).not.toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#connecting-one-template
  it("connects only this template", async () => {
    const requests = routesWith({ more: { [`PUT ${CONNECTION}`]: json(ownWaiting) } });
    vi.spyOn(window, "open").mockReturnValue({ opener: window } as unknown as Window);
    renderTab();
    fireEvent.click(await screen.findByRole("button", { name: "Connect only network" }));
    type(screen.getByRole("textbox", { name: "AWS account ID" }), "123456789012");
    fireEvent.click(screen.getByRole("radio", { name: /^Change everything but IAM/ }));

    fireEvent.click(screen.getByRole("button", { name: /^Open AWS to create the roles/ }));

    await screen.findByText("waiting for you to finish in AWS");
    expect(sentTo(requests, "PUT", CONNECTION)).toHaveLength(1);
  });

  // @openspec ui/cloud-credentials#a-template-with-none-of-its-own
  it("shows the stack's roles on a template that inherits them", async () => {
    routesWith({ stackConnection: json(stackConnected) });

    renderTab();

    expect(await screen.findByText("openplan-payments-9526eddd-plan")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#a-template-with-none-of-its-own
  it("links an inherited connection to the stack's page", async () => {
    routesWith({ stackConnection: json(stackConnected) });

    renderTab();

    expect(await screen.findByRole("link", { name: "Payments's Cloud credentials page" })).toHaveAttribute("href", "/stacks/stack-1/cloud-credentials");
  });

  // @openspec ui/cloud-credentials#starting-from-a-connected-stack
  it("starts connecting separately in the stack's account, already registered there", async () => {
    routesWith({ stackConnection: json(stackConnected) });
    renderTab();

    fireEvent.click(await screen.findByRole("button", { name: "Connect network separately" }));

    expect(screen.getByRole("textbox", { name: "AWS account ID" })).toHaveValue("123456789012");
    expect(screen.getByRole("checkbox", { name: "openplan is already registered in this account" })).toBeChecked();
  });

  it("unticks “already registered” for an account the stack isn't connected to", async () => {
    routesWith({ stackConnection: json(stackConnected) });
    renderTab();
    fireEvent.click(await screen.findByRole("button", { name: "Connect network separately" }));

    type(screen.getByRole("textbox", { name: "AWS account ID" }), "444455556666");

    expect(screen.getByRole("checkbox", { name: "openplan is already registered in this account" })).not.toBeChecked();
  });

  it("tells openplan not to register itself again in the stack's account", async () => {
    const requests = routesWith({ stackConnection: json(stackConnected), more: { [`PUT ${CONNECTION}`]: json(ownWaiting) } });
    vi.spyOn(window, "open").mockReturnValue({ opener: window } as unknown as Window);
    renderTab();
    fireEvent.click(await screen.findByRole("button", { name: "Connect network separately" }));
    fireEvent.click(screen.getByRole("radio", { name: /^Change everything\s*AdministratorAccess$/ }));

    fireEvent.click(screen.getByRole("button", { name: /^Open AWS to create the roles/ }));

    await screen.findByText("waiting for you to finish in AWS");
    expect(sentTo(requests, "PUT", CONNECTION)[0].body).toMatchObject({ account_id: "123456789012", create_identity_provider: false });
  });

  it("cancels its own waiting connection only while it is still waiting", async () => {
    const requests = routesWith({ connection: json(ownWaiting), more: { [`DELETE ${CONNECTION}`]: noContent() } });
    renderTab();

    fireEvent.click(await screen.findByRole("button", { name: "Cancel" }));

    await screen.findByText("network isn't connected to AWS");
    expect(sentTo(requests, "DELETE", `${CONNECTION}?status=waiting`)).toHaveLength(1);
  });

  // @openspec ui/cloud-credentials#someone-cancelled-it-before-you-confirmed
  it("shows the stack's connection when confirming finds its own was cancelled", async () => {
    routesWith({ stackConnection: json(stackConnected), connection: inTurn(json(ownWaiting), notFound()), more: { [`POST ${CONNECTION}/confirm`]: notFound() } });
    renderTab();

    fireEvent.click(await screen.findByRole("button", { name: "The roles are created" }));

    expect(await screen.findByRole("link", { name: "Payments's Cloud credentials page" })).toBeInTheDocument();
    expect(screen.getByText("It was cancelled meanwhile, so nothing was confirmed.")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#a-template-with-its-own
  it("shows its own connection over the stack's", async () => {
    routesWith({ stackConnection: json(stackConnected), connection: json(ownConnected) });

    renderTab();

    expect(await screen.findByText("Only network")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#once-a-template-is-disconnected
  it("signs in with the stack's roles again once its own is disconnected", async () => {
    routesWith({ stackConnection: json(stackConnected), connection: json(ownConnected), more: { [`DELETE ${CONNECTION}`]: noContent() } });
    renderTab();
    fireEvent.click(await screen.findByRole("button", { name: "Disconnect" }));

    fireEvent.click(screen.getByRole("button", { name: "Disconnect AWS" }));

    expect(await screen.findByRole("link", { name: "Payments's Cloud credentials page" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#an-environment-that-cant-be-loaded
  it("shows the connection all the same when the template's Environment fails to load", async () => {
    routesWith({ stackConnection: json(stackConnected), more: { [CREDENTIALS]: problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500) } });

    renderTab();

    expect(await screen.findByText("openplan-payments-9526eddd-plan")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#on-a-template
  it("tells you keys in the template's Environment win over the stack's roles", async () => {
    routesWith({ stackConnection: json(stackConnected), credentials: [buildCredential("AWS_ACCESS_KEY_ID", { scope: "stack_template", sensitive: true, value: undefined })] });

    renderTab();

    expect(await findSentence("network's Environment sets AWS_ACCESS_KEY_ID, which runs use ahead of these roles while it's there.")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#on-a-template
  it("tells you a key and a role in the stack's Environment win over the stack's roles", async () => {
    const key = buildCredential("AWS_ACCESS_KEY_ID", { sensitive: true, value: undefined });
    const role = buildCredential("OPENPLAN_AWS_RUN_ROLE_ARN", { value: "arn:aws:iam::123456789012:role/payments-terraform" });
    routesWith({ stackConnection: json(stackConnected), more: { [`${STACK}/credentials`]: json({ items: [key, role], next_cursor: null }) } });

    renderTab();

    expect(await findSentence("Payments's Environment sets AWS_ACCESS_KEY_ID and OPENPLAN_AWS_RUN_ROLE_ARN, which runs use ahead of these roles while they're there.")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#on-a-template
  it("tells you a role in the template's Environment wins over its own connection's", async () => {
    routesWith({
      connection: json(ownConnected),
      credentials: [buildCredential("OPENPLAN_AWS_PLAN_ROLE_ARN", { scope: "stack_template", value: "arn:aws:iam::123456789012:role/network-read" })]
    });

    renderTab();

    expect(await findSentence("network's Environment sets OPENPLAN_AWS_PLAN_ROLE_ARN, which runs use ahead of these roles while it's there.")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#signing-in-turned-off-on-a-template
  it("says runs don't sign in when the template's Environment turns AWS sign-in off", async () => {
    routesWith({ stackConnection: json(stackConnected), credentials: [buildCredential("OPENPLAN_AWS_PROVIDER_AUTH", { scope: "stack_template", value: "false" })] });

    renderTab();

    expect(await findSentence("network's Environment sets OPENPLAN_AWS_PROVIDER_AUTH to false, so runs don't sign in with these roles.")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#on-a-template
  it("leaves the stack's run role out of what wins over the template's own connection", async () => {
    routesWith({
      connection: json(ownConnected),
      more: { [`${STACK}/credentials`]: json({ items: [buildCredential("OPENPLAN_AWS_RUN_ROLE_ARN", { value: "arn:aws:iam::123456789012:role/payments-terraform" })], next_cursor: null }) }
    });
    renderTab();

    await screen.findByText("Only network");

    expect(screen.queryByText(/OPENPLAN_AWS_RUN_ROLE_ARN/)).not.toBeInTheDocument();
  });

  // The roles the stack's Environment sets, and the template's own that replace them.
  const PLAN = "OPENPLAN_AWS_PLAN_ROLE_ARN";
  const APPLY = "OPENPLAN_AWS_APPLY_ROLE_ARN";
  const RUN = "OPENPLAN_AWS_RUN_ROLE_ARN";
  // @openspec ui/cloud-credentials#on-a-template
  it.each([
    ["for plans and for applies", "for both", [PLAN, APPLY], [RUN]],
    ["for both", "for plans and for applies", [RUN], [PLAN, APPLY]],
    ["for plans", "for plans", [PLAN], [PLAN]]
  ])("says nothing of the stack's role %s where the template sets its own %s", async (_, __, ofStack, ofTemplate) => {
    const role = (name: string) => buildCredential(name, { value: "arn:aws:iam::444455556666:role/set-by-hand" });
    routesWith({
      stackConnection: json(stackConnected),
      credentials: ofTemplate.map(role),
      more: { [`${STACK}/credentials`]: json({ items: ofStack.map(role), next_cursor: null }) }
    });
    renderTab();

    await screen.findByText(/^network's Environment sets/);

    expect(screen.queryByText(/^Payments's Environment sets/)).not.toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#roles-set-by-hand-seen-from-a-template
  it("says the template signs in with roles set by hand in the stack's Environment", async () => {
    routesWith({ more: { [`${STACK}/credentials`]: json({ items: handSet, next_cursor: null }) } });

    renderTab();

    expect(await screen.findByText("signs in with roles set by hand in Payments's Environment")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#roles-set-by-hand-on-a-template
  it("shows the roles set by hand in the template's own Environment, and says they win until you remove them", async () => {
    // The stack's Environment signs in with a role of its own too: the template's is the one shown.
    routesWith({
      credentials: [
        buildCredential("OPENPLAN_AWS_PROVIDER_AUTH", { scope: "stack_template", value: "true" }),
        buildCredential("OPENPLAN_AWS_RUN_ROLE_ARN", { scope: "stack_template", value: "arn:aws:iam::444455556666:role/network-terraform" })
      ],
      more: { [`${STACK}/credentials`]: json({ items: handSet, next_cursor: null }) }
    });

    renderTab();

    expect(await screen.findByText("signs in with roles set by hand in network's Environment")).toBeInTheDocument();
    expect(screen.getByRole("definition", { name: "Plan role" })).toHaveTextContent("arn:aws:iam::444455556666:role/network-terraform");
    expect(await findSentence("Entries in network's Environment win over a connection, so after you connect, runs keep these roles until you remove them there.")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#roles-set-by-hand-on-a-template
  it("shows a role the template's Environment sets for both over the stack's, though the stack's turns sign-in on", async () => {
    routesWith({
      credentials: [buildCredential("OPENPLAN_AWS_RUN_ROLE_ARN", { scope: "stack_template", value: "arn:aws:iam::444455556666:role/network-terraform" })],
      more: {
        [`${STACK}/credentials`]: json({
          items: [buildCredential("OPENPLAN_AWS_PROVIDER_AUTH", { value: "true" }), buildCredential("OPENPLAN_AWS_PLAN_ROLE_ARN", { value: "arn:aws:iam::123456789012:role/payments-read" })],
          next_cursor: null
        })
      }
    });

    renderTab();

    expect(await screen.findByText("signs in with roles set by hand in network's Environment")).toBeInTheDocument();
    expect(screen.getByRole("definition", { name: "Plan role" })).toHaveTextContent("arn:aws:iam::444455556666:role/network-terraform");
  });

  // @openspec ui/cloud-credentials#nothing-is-connected
  it("says the template isn't connected when its own Environment turns off the stack's roles set by hand", async () => {
    routesWith({
      credentials: [buildCredential("OPENPLAN_AWS_PROVIDER_AUTH", { scope: "stack_template", value: "false" })],
      more: { [`${STACK}/credentials`]: json({ items: handSet, next_cursor: null }) }
    });

    renderTab();

    expect(await screen.findByRole("heading", { name: "network isn't connected to AWS" })).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#roles-set-by-hand-in-both
  it("shows a role from each Environment when the template's sets one for plans alone", async () => {
    routesWith({
      credentials: [buildCredential("OPENPLAN_AWS_PLAN_ROLE_ARN", { scope: "stack_template", value: "arn:aws:iam::444455556666:role/network-read" })],
      more: { [`${STACK}/credentials`]: json({ items: handSet, next_cursor: null }) }
    });

    renderTab();

    expect(await screen.findByText("signs in with roles set by hand in network's and Payments's Environments")).toBeInTheDocument();
    expect(screen.getByRole("definition", { name: "Plan role" })).toHaveTextContent("arn:aws:iam::444455556666:role/network-read");
    expect(screen.getByRole("definition", { name: "Apply role" })).toHaveTextContent("arn:aws:iam::123456789012:role/payments-terraform");
    // A connection started here would win over the stack's.
    expect(screen.queryByText(/runs keep these roles/)).not.toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#roles-already-set-by-hand
  it("starts “already registered” ticked over roles set by hand in the stack's Environment", async () => {
    routesWith({ more: { [`${STACK}/credentials`]: json({ items: handSet, next_cursor: null }) } });
    renderTab();

    fireEvent.click(await screen.findByRole("button", { name: "Connect AWS" }));

    expect(screen.getByRole("checkbox", { name: "openplan is already registered in this account" })).toBeChecked();
  });

  // The roles set by hand say that the stack's account trusts openplan, though
  // this template's own switch is off.
  // @openspec ui/cloud-credentials#roles-already-set-by-hand
  it("starts “already registered” ticked over the stack's roles where the template turns sign-in off", async () => {
    routesWith({
      credentials: [buildCredential("OPENPLAN_AWS_PROVIDER_AUTH", { scope: "stack_template", value: "false" })],
      more: { [`${STACK}/credentials`]: json({ items: handSet, next_cursor: null }) }
    });
    renderTab();

    fireEvent.click(await screen.findByRole("button", { name: "Connect only network" }));

    expect(screen.getByRole("checkbox", { name: "openplan is already registered in this account" })).toBeChecked();
  });

  // @openspec ui/cloud-credentials#roles-set-by-hand-seen-from-a-template
  it("says the template signs in with the stack's roles set by hand while the stack's connection waits", async () => {
    routesWith({ stackConnection: json(stackWaiting), more: { [`${STACK}/credentials`]: json({ items: handSet, next_cursor: null }) } });

    renderTab();

    expect(await screen.findByText("signs in with roles set by hand in Payments's Environment")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#the-stacks-connection-still-waits
  it("says the stack's connection is waiting for someone to finish in AWS", async () => {
    routesWith({ stackConnection: json(stackWaiting) });

    renderTab();

    expect(await screen.findByText("waiting for Sam Park to finish in AWS")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#the-stacks-connection-still-waits
  it("links a waiting stack connection to the stack's page rather than offer to connect the stack", async () => {
    routesWith({ stackConnection: json(stackWaiting) });

    renderTab();

    expect(await screen.findByRole("link", { name: "Payments's Cloud credentials page" })).toHaveAttribute("href", "/stacks/stack-1/cloud-credentials");
  });

  // @openspec ui/cloud-credentials#on-a-template
  it("notes the stack's keys over the template's own connection", async () => {
    routesWith({
      connection: json(ownConnected),
      more: { [`${STACK}/credentials`]: json({ items: [buildCredential("AWS_ACCESS_KEY_ID", { sensitive: true, value: undefined })], next_cursor: null }) }
    });

    renderTab();

    expect(await findSentence("Payments's Environment sets AWS_ACCESS_KEY_ID, which runs use ahead of these roles while it's there.")).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#disconnecting-a-template-on-a-connected-stack
  it("says disconnecting sends runs back to the stack's roles", async () => {
    routesWith({ stackConnection: json(stackConnected), connection: json(ownConnected) });
    renderTab();

    fireEvent.click(await screen.findByRole("button", { name: "Disconnect" }));

    expect(screen.getByRole("group", { name: "Confirm" })).toHaveTextContent(/^Disconnect network from AWS\?Runs go back to signing in with Payments's roles\./);
  });

  // @openspec ui/cloud-credentials#nothing-connected-and-you-may-only-look
  it("tells a viewer who can connect it, rather than what to do", async () => {
    routesWith({ capabilities: {} });

    renderTab();

    expect(
      await screen.findByText("Someone who manages Payments's credentials can connect it, so its plans sign in to AWS with a read role and its applies with a write role.")
    ).toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#someone-who-may-only-look
  it("shows a viewer the stack's connection without the buttons", async () => {
    routesWith({ stackConnection: json(stackConnected), capabilities: {} });
    renderTab();

    await screen.findByText("openplan-payments-9526eddd-plan");

    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#what-only-those-who-manage-access-are-told
  it("says nothing to a viewer of what either Environment sets", async () => {
    const key = buildCredential("AWS_ACCESS_KEY_ID", { sensitive: true, value: undefined });
    routesWith({ stackConnection: json(stackConnected), capabilities: {}, credentials: [key], more: { [`${STACK}/credentials`]: json({ items: [key], next_cursor: null }) } });
    renderTab();

    await screen.findByText("openplan-payments-9526eddd-plan");

    expect(screen.queryByText(/Environment sets/)).not.toBeInTheDocument();
  });

  // @openspec ui/cloud-credentials#nothing-connected-and-you-may-only-look
  it("offers a viewer nothing to connect", async () => {
    routesWith({ capabilities: {} });
    renderTab();

    await screen.findByText("network isn't connected to AWS");

    expect(screen.queryByRole("button", { name: "Connect only network" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /^Connect every template/ })).not.toBeInTheDocument();
  });
});
