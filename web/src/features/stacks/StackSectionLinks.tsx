import { Cloud, KeyRound, Settings, Users } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router";
import RequireCapability from "../../auth/RequireCapability";
import { buttonClass } from "../../shared/buttonClass";
import { cn } from "@/lib/utils";
import type { StackSection } from "./templateSelection";

const stackHeaderLinkClass = cn(buttonClass("outline", "lg"), "pointer-coarse:h-11");

// The section the panel shows: the soft primary fill and border a selected
// rail row has, so the header says where the person is as the rail does.
const currentLinkClass = "border-primary/35 bg-primary-soft text-primary-strong hover:bg-primary-soft hover:text-primary-strong";

// A stack's sections, in its page's header, the one the panel shows marked
// current. Environment, Access and Settings are for the people who manage its
// access; Cloud credentials is for everyone who can view the stack, who read
// how it signs in to AWS there. In a header without room for the row beside
// the stack's name it goes under the name, and wraps there when it is wider
// than the panel.
export default function StackSectionLinks({ stackId, current }: { stackId: string; current: StackSection | null }) {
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
      {gate(link("settings", <Settings data-icon="inline-start" aria-hidden="true" />, "Settings"))}
    </div>
  );
}
