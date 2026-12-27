import { ChevronRight, Lock } from "lucide-react";
import type { Me } from "../../auth/types";
import CopyButton from "../../shared/CopyButton";
import { DOCS } from "../../shared/docs";
import EmptyState from "../../shared/EmptyState";
import ExternalLink from "../../shared/ExternalLink";

/**
 * What /stacks shows someone with no role anywhere: whom to ask, and, closed
 * until they open it, how whoever runs the server makes themselves an admin.
 * It is the same page on an install with no admin yet, since openplan can't
 * tell the two people apart.
 */
export default function NoAccess({ me }: { me: Me }) {
  const id = shellWord(me.sub);
  return (
    <div className="rounded-panel border bg-card">
      <EmptyState
        variant="page"
        className="border-0"
        icon={Lock}
        title="You don't have access to any stacks"
        titleAs="h2"
        description={`You're signed in as ${me.email || me.display_name}. Ask an openplan admin, or an owner of the stack you need, for access. Then reload this page.`}
      />
      <details className="group border-t border-divider text-meta text-muted-foreground">
        <summary className="flex min-h-10 cursor-pointer list-none items-center gap-2 px-5 outline-none group-not-open:rounded-b-panel hover:text-foreground focus-visible:inset-ring-2 focus-visible:inset-ring-ring [&::-webkit-details-marker]:hidden">
          <ChevronRight aria-hidden="true" className="size-3.5 shrink-0 text-subtle-foreground transition-transform group-open:rotate-90" />
          I run the server openplan is on
        </summary>
        <div className="flex flex-col gap-4 pt-1 pr-5 pb-5 pl-10.5">
          <p>
            Make yourself an admin by pasting one line into a terminal. There is nothing to install: the line runs a program that is
            already inside openplan's api container.
          </p>
          <Line name="Docker Compose" where="in a terminal on the server">
            {`docker compose -p openplan exec api openplan-api make-admin ${id}`}
          </Line>
          <Line name="Kubernetes" where="in a terminal where you use kubectl">
            {`kubectl -n openplan exec deployment/openplan-api -- openplan-api make-admin ${id}`}
          </Line>
          <p>Then reload this page.</p>
          <p>
            These lines use openplan's usual names. If you chose others, or run it from a git checkout:{" "}
            <ExternalLink href={`${DOCS}/operations.md#make-someone-an-admin`} site="GitHub" mono={false}>
              Find your line
            </ExternalLink>
          </p>
        </div>
      </details>
    </div>
  );
}

// One line for a terminal. A click selects the whole of it, for a browser
// without a clipboard (plain http), and it wraps only on screen, so a copy is
// still one line.
function Line({ name, where, children }: { name: string; where: string; children: string }) {
  return (
    <div className="flex flex-col gap-1.5">
      <p>
        <span className="font-medium text-foreground">{name}</span>, {where}:
      </p>
      <div className="flex items-start gap-3 rounded-lg border bg-canvas px-4 py-3">
        <code className="min-w-0 flex-1 font-mono text-meta whitespace-pre-wrap text-code-foreground select-all wrap-anywhere">{children}</code>
        <CopyButton value={children} label={`Copy the ${name} line`} className="-my-0.5 size-6" />
      </div>
    </div>
  );
}

// value as one word of a shell's line, whatever is in it. Dex's ids have only
// letters, digits, - and _, and stay as they are.
//
//	CiQ3YzRi  → CiQ3YzRi
//	a$b'c     → 'a$b'\''c'
function shellWord(value: string): string {
  return /^[\w-]+$/.test(value) ? value : `'${value.replace(/'/g, String.raw`'\''`)}'`;
}
