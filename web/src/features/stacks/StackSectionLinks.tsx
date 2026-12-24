import { Cloud, KeyRound, Settings, Users } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router";
import RequireCapability from "../../auth/RequireCapability";
import { buttonClass } from "../../shared/buttonClass";
import { cn } from "@/lib/utils";
import type { StackSection } from "./templateSelection";

/** A stack header's buttons: its section links and the preview's Open stack. */
export const stackHeaderLinkClass = cn(buttonClass("outline", "lg"), "pointer-coarse:h-11");

// The section the panel shows: the soft primary fill and border a selected
// rail row has, so the header says where the person is as the rail does.
const currentLinkClass = "border-primary/35 bg-primary-soft text-primary-strong hover:bg-primary-soft hover:text-primary-strong";

// A stack's sections, in the stack page's header and in the stacks index's
// preview, so the preview and the page it leads to agree. Environment, Access
// and Settings are for the people who manage its access; Cloud credentials is
// for everyone who can view the stack, who read how it signs in to AWS there.
// On the stack's page the section it shows is marked current. What follows
// them (the preview's Open stack) shares their row. In a header without
// room for the row beside the stack's name it goes under the name, and wraps
// there when it is wider than the panel (the preview in a 1024px window).
//
// Settings is on the stack's own page alone, which passes current: it holds
// only what ends the stack, so it isn't a click away from every stack looked
// at in the index, whose Open stack leads to it.
export default function StackSectionLinks({ stackId, current, children }: { stackId: string; current?: StackSection | null; children?: ReactNode }) {
  const gate = (content: ReactNode) => <RequireCapability capability="can_manage_access" stackId={stackId}>{content}</RequireCapability>;
  const link = (section: StackSection, icon: ReactNode, label: string) => (
    <Link
      to={`/stacks/${stackId}/${section}`}
      aria-current={section === current ? "page" : undefined}
      className={cn(stackHeaderLinkClass, section === current && currentLinkClass)}
    >
      {icon}
      {label}
    </Link>
  );
  return (
    <div className="flex flex-wrap items-center gap-2">
      {gate(link("environment", <KeyRound data-icon="inline-start" aria-hidden="true" />, "Environment"))}
      {link("cloud-credentials", <Cloud data-icon="inline-start" aria-hidden="true" />, "Cloud credentials")}
      {gate(link("access", <Users data-icon="inline-start" aria-hidden="true" />, "Access"))}
      {current !== undefined && gate(link("settings", <Settings data-icon="inline-start" aria-hidden="true" />, "Settings"))}
      {children}
    </div>
  );
}
