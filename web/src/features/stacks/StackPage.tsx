import { useState } from "react";
import { Outlet, useLocation, useMatch, useParams } from "react-router";
import { useAttentionQuery, useStackQuery } from "../../api/queries";
import { useTenantID } from "../../auth/useTenantID";
import PageHeader from "../../shared/PageHeader";
import SplitView from "../../shared/SplitView";
import { useOpensAtTop } from "../../shared/useOpensAtTop";
import StackSectionLinks from "./StackSectionLinks";
import { attentionByStackTemplate } from "./attention";
import StackMeta from "./StackMeta";
import type { IndexOutletContext } from "../../shared/indexOutlet";
import StackTemplateList from "./StackTemplateList";
import { defaultStackTemplate, stackSectionOf } from "./templateSelection";

// /stacks/:stackId: the stack's one page. Its templates in the rail, under
// the way back to the stacks; beside them the stack's header over the
// selected template's panel, which is the route below rendered into
// <Outlet />. With no template in the URL, the index draws the default one
// (see defaultStackTemplate) without changing the URL.
//
// The stack's own sections (Environment, Cloud credentials, Access, Settings)
// draw into the same panel, so the rail and the header stay put and the person
// keeps their place: the header marks the section, and no template is selected.
//
// The default is picked once, when the stack's own path opens, and kept while
// the person stays on it: a plan approved underneath must not swap the panel
// to another template mid-read. It gives way only if its template goes, and
// is picked afresh on coming back to the path.
//
// The canView guard above this route has loaded the stack.
export default function StackPage() {
  const tenantID = useTenantID();
  const { stackId = "" } = useParams<{ stackId: string }>();
  useOpensAtTop(stackId);
  const stackView = useStackQuery(tenantID, stackId).data;
  const attention = attentionByStackTemplate((useAttentionQuery(tenantID).data ?? []).filter((item) => item.stack.id === stackId));
  const templateMatch = useMatch("/stacks/:stackId/templates/:stackTemplateId/*");
  const section = stackSectionOf(useLocation().pathname);
  const onPanel = templateMatch !== null;
  const onIndex = !onPanel && section === null;
  const templates = stackView?.templates ?? [];

  const [pinnedId, setPinnedId] = useState<string | null>(null);
  const pinnedStays = pinnedId !== null && templates.some((stackTemplate) => stackTemplate.id === pinnedId);
  const indexTemplateId = onIndex ? (pinnedStays ? pinnedId : defaultStackTemplate(templates)?.id ?? null) : null;
  if (indexTemplateId !== pinnedId) {
    setPinnedId(indexTemplateId);
  }

  if (!stackView) {
    return null;
  }

  const { stack } = stackView;
  const adding = templateMatch?.params.stackTemplateId === "new";
  const selectedId = onPanel ? (adding ? null : templateMatch.params.stackTemplateId ?? null) : indexTemplateId;
  const outletContext: IndexOutletContext = { indexTemplateId };

  return (
    <SplitView
      list={<StackTemplateList stackId={stackId} templates={templates} selectedId={selectedId} adding={adding} attention={attention} />}
      header={
        <PageHeader title={stack.name} action={<StackSectionLinks stackId={stackId} current={section} />}>
          <StackMeta stack={stack} />
        </PageHeader>
      }
    >
      <Outlet context={outletContext} />
    </SplitView>
  );
}
