import type { ReactNode } from "react";
import Breadcrumb from "./Breadcrumb";
import type { Crumb } from "./Breadcrumb";

// openplan UI's page header: a 24px title, an optional trail of
// the pages above it ending in this one, a line under the title (the attention
// summary), and the page's one action, right-aligned with the bottom of the
// title block. The title keeps at least 240px beside it; with less (a stack's
// four buttons in a 1024px window), the action goes under the title instead of
// squeezing it to a letter a line.
export default function PageHeader({
  title,
  trail,
  action,
  children
}: {
  title: string;
  /** The pages above this one, each a link. The trail ends with this page. */
  trail?: Crumb[];
  action?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <header className="mb-5 flex flex-wrap items-end justify-between gap-x-6 gap-y-4">
      <div className="flex min-w-0 flex-1 basis-60 flex-col gap-1.5">
        {trail && trail.length > 0 && <Breadcrumb crumbs={trail} current={title} className="mb-1" />}
        <h1 className="font-heading text-page-title wrap-anywhere">{title}</h1>
        {children}
      </div>
      {action}
    </header>
  );
}
