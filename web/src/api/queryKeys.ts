import type { CredentialOwner } from "./types";

export const queryKeys = {
  me: ["me"] as const,
  version: ["version"] as const,
  stacks: (tenantID: string) => ["stacks", tenantID] as const,
  // One search's pages of the stacks list; invalidating stacks() reaches every one.
  stackList: (tenantID: string, q: string) => ["stacks", tenantID, q] as const,
  // One part longer, so no search is ever it.
  anyStack: (tenantID: string) => ["stacks", tenantID, "", "any"] as const,
  attention: (tenantID: string) => ["attention", tenantID] as const,
  // One template sits under the list, so invalidating templates() refreshes
  // both.
  templates: (tenantID: string) => ["templates", tenantID] as const,
  template: (tenantID: string, templateID: string) => ["templates", tenantID, templateID] as const,
  templateRevisions: (tenantID: string, templateID: string) => ["templateRevisions", tenantID, templateID] as const,
  stack: (tenantID: string, stackID: string) => ["stack", tenantID, stackID] as const,
  credentials: (tenantID: string, scope: CredentialOwner["scope"], id: string) => ["credentials", tenantID, scope, id] as const,
  awsConnection: (tenantID: string, scope: CredentialOwner["scope"], id: string) => ["aws-connection", tenantID, scope, id] as const,
  // Every template's credentials, or own AWS connections, in one stack, as
  // its Cloud credentials page reads them.
  stackTemplateCredentials: (tenantID: string, stackID: string) => ["template-credentials", tenantID, stackID] as const,
  stackTemplateAwsConnections: (tenantID: string, stackID: string) => ["template-aws-connections", tenantID, stackID] as const,
  // The answer is the tenant's, whichever form asked.
  awsIdentityProvider: (tenantID: string, account: string) => ["aws-identity-provider", tenantID, account] as const,
  templateRevisionVariables: (tenantID: string, templateRevisionID: string) =>
    ["templateRevisionVariables", tenantID, templateRevisionID] as const,
  templateRun: (tenantID: string, runID: string) => ["templateRun", tenantID, runID] as const,
  templateRuns: (tenantID: string, stackTemplateID: string) => ["templateRuns", tenantID, stackTemplateID] as const,
  templateRunByNumber: (tenantID: string, stackTemplateID: string, runNumber: string) =>
    ["templateRunByNumber", tenantID, stackTemplateID, runNumber] as const,
  templateRunLogs: (tenantID: string, runID: string, statusTag: string) =>
    ["templateRunLogs", tenantID, runID, statusTag] as const,
  // The list is recorded once, when the plan finishes, so the key carries
  // its state: it is read again only when that moves.
  templateRunChanges: (tenantID: string, runID: string, state: string) => ["templateRunChanges", tenantID, runID, state] as const,
  templateRunLog: (tenantID: string, runID: string, name: string) => ["templateRunLog", tenantID, runID, name] as const,
  stackGrants: (tenantID: string, stackID: string) => ["stackGrants", tenantID, stackID] as const,
  platformGrants: (tenantID: string) => ["platformGrants", tenantID] as const,
  // The query stays at [2]: useSearchUsersQuery's placeholder reads it there.
  userSearch: (tenantID: string, stackID: string, query: string) => ["userSearch", tenantID, query, stackID] as const
};
