import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia } from "@/components/ui/empty";
import { buttonClass } from "../shared/buttonClass";

/**
 * A page that is only a message: not found, not permitted, a service that is
 * down. It renders inside the app shell, in place of the screen that couldn't
 * render, and offers the one way on: back to the stacks, unless the page has
 * a better one.
 *
 * shadcn's Empty with a real h1: the message is the page's heading, and
 * EmptyTitle renders a div. Preflight leaves a heading with the body's type,
 * so the h1 sets its own family, size, weight and tracking. The icon is drawn
 * plain, as openplan UI's page-level EmptyState draws it, not on a tile.
 */
export default function RouteMessage({
  icon: Icon,
  title,
  description,
  action = (
    <Link to="/stacks" className={buttonClass("outline")}>
      Back to stacks
    </Link>
  ),
}: {
  icon: LucideIcon;
  title: string;
  description: string;
  action?: ReactNode;
}) {
  return (
    <Empty className="py-24">
      <EmptyHeader>
        <EmptyMedia>
          <Icon aria-hidden="true" className="size-5 text-muted-foreground" />
        </EmptyMedia>
        <h1 className="font-heading text-title">{title}</h1>
        <EmptyDescription>{description}</EmptyDescription>
      </EmptyHeader>
      {action}
    </Empty>
  );
}
