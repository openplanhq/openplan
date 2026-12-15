import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { CredentialMetadata } from "../../api/types";
import type { StackCapabilities } from "../../auth/types";
import { buildAWSConnection, buildCredential, buildStackTemplate, buildStackView } from "../../test/builders";
import { json, noContent, problem, stubRoutes } from "../../test/fetch";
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

type Answer = Response | (() => Response);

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

  it("points to the stack's page when the stack isn't connected", async () => {
    routesWith();

    renderTab();

    expect(await screen.findByRole("link", { name: /^Connect every template in Payments/ })).toHaveAttribute("href", "/stacks/stack-1/cloud-credentials");
  });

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

  it("shows the stack's roles on a template that inherits them", async () => {
    routesWith({ stackConnection: json(stackConnected) });

    renderTab();

    expect(await screen.findByText("openplan-payments-9526eddd-plan")).toBeInTheDocument();
  });

  it("links an inherited connection to the stack's page", async () => {
    routesWith({ stackConnection: json(stackConnected) });

    renderTab();

    expect(await screen.findByRole("link", { name: "Payments's Cloud credentials page" })).toHaveAttribute("href", "/stacks/stack-1/cloud-credentials");
  });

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

  it("shows its own connection over the stack's", async () => {
    routesWith({ stackConnection: json(stackConnected), connection: json(ownConnected) });

    renderTab();

    expect(await screen.findByText("Only network")).toBeInTheDocument();
  });

  it("signs in with the stack's roles again once its own is disconnected", async () => {
    routesWith({ stackConnection: json(stackConnected), connection: json(ownConnected), more: { [`DELETE ${CONNECTION}`]: noContent() } });
    renderTab();
    fireEvent.click(await screen.findByRole("button", { name: "Disconnect" }));

    fireEvent.click(screen.getByRole("button", { name: "Disconnect AWS" }));

    expect(await screen.findByRole("link", { name: "Payments's Cloud credentials page" })).toBeInTheDocument();
  });

  it("tells you keys in the template's Environment win over the stack's roles", async () => {
    routesWith({ stackConnection: json(stackConnected), credentials: [buildCredential("AWS_ACCESS_KEY_ID", { scope: "stack_template", sensitive: true, value: undefined })] });

    renderTab();

    expect(await findSentence("network's Environment sets AWS_ACCESS_KEY_ID, which runs use ahead of these roles while it's there.")).toBeInTheDocument();
  });

  it("leaves the stack's run role out of what wins over the template's own connection", async () => {
    routesWith({
      connection: json(ownConnected),
      more: { [`${STACK}/credentials`]: json({ items: [buildCredential("OPENPLAN_AWS_RUN_ROLE_ARN", { value: "arn:aws:iam::123456789012:role/payments-terraform" })], next_cursor: null }) }
    });
    renderTab();

    await screen.findByText("Only network");

    expect(screen.queryByText(/OPENPLAN_AWS_RUN_ROLE_ARN/)).not.toBeInTheDocument();
  });

  it("says the template signs in with roles set by hand in the stack's Environment", async () => {
    routesWith({ more: { [`${STACK}/credentials`]: json({ items: handSet, next_cursor: null }) } });

    renderTab();

    expect(await screen.findByText("signs in with roles set by hand in Payments's Environment")).toBeInTheDocument();
  });

  it("starts “already registered” ticked over roles set by hand in the stack's Environment", async () => {
    routesWith({ more: { [`${STACK}/credentials`]: json({ items: handSet, next_cursor: null }) } });
    renderTab();

    fireEvent.click(await screen.findByRole("button", { name: "Connect AWS" }));

    expect(screen.getByRole("checkbox", { name: "openplan is already registered in this account" })).toBeChecked();
  });

  it("says the stack's connection is waiting for someone to finish in AWS", async () => {
    routesWith({ stackConnection: json(stackWaiting) });

    renderTab();

    expect(await screen.findByText("waiting for Sam Park to finish in AWS")).toBeInTheDocument();
  });

  it("links a waiting stack connection to the stack's page rather than offer to connect the stack", async () => {
    routesWith({ stackConnection: json(stackWaiting) });

    renderTab();

    expect(await screen.findByRole("link", { name: "Payments's Cloud credentials page" })).toHaveAttribute("href", "/stacks/stack-1/cloud-credentials");
  });

  it("notes the stack's keys over the template's own connection", async () => {
    routesWith({
      connection: json(ownConnected),
      more: { [`${STACK}/credentials`]: json({ items: [buildCredential("AWS_ACCESS_KEY_ID", { sensitive: true, value: undefined })], next_cursor: null }) }
    });

    renderTab();

    expect(await findSentence("Payments's Environment sets AWS_ACCESS_KEY_ID, which runs use ahead of these roles while it's there.")).toBeInTheDocument();
  });

  it("says disconnecting sends runs back to the stack's roles", async () => {
    routesWith({ stackConnection: json(stackConnected), connection: json(ownConnected) });
    renderTab();

    fireEvent.click(await screen.findByRole("button", { name: "Disconnect" }));

    expect(screen.getByRole("group", { name: "Confirm" })).toHaveTextContent(/^Disconnect network from AWS\?Runs go back to signing in with Payments's roles\./);
  });

  it("offers a viewer nothing to connect", async () => {
    routesWith({ capabilities: {} });
    renderTab();

    await screen.findByText("network isn't connected to AWS");

    expect(screen.queryByRole("button", { name: "Connect only network" })).not.toBeInTheDocument();
  });
});
