import type { FormEvent } from "react";
import { useNavigate } from "react-router";
import { useCreateStackMutation } from "../../api/queries";
import { useTenantID } from "../../auth/useTenantID";
import BusyIcon from "../../shared/BusyIcon";
import { buttonClass } from "../../shared/buttonClass";
import ErrorLine from "../../shared/ErrorLine";
import PageHeader from "../../shared/PageHeader";
import StackFields from "./StackFields";
import { useStackForm } from "./useStackForm";
import { cn } from "@/lib/utils";

// Create stack, on openplan UI: its header and trail on the canvas, and the
// form in one card at the width of a form column (the owner's pick on issue
// 524).
export default function CreateStackScreen() {
  const tenantID = useTenantID();
  const navigate = useNavigate();
  const mutation = useCreateStackMutation(tenantID);
  const form = useStackForm();

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault();
    if (form.values.name === "" || !form.check()) return;
    try {
      const result = await mutation.mutateAsync(form.values);
      navigate(`/stacks/${result.id}`);
    } catch (err) {
      form.refuse(err, "Failed to create stack");
    }
  };

  if (mutation.isSuccess && mutation.data) {
    return (
      <section className="mx-auto max-w-140">
        <p className="text-meta text-muted-foreground">Redirecting to your new stack…</p>
      </section>
    );
  }

  return (
    // Read by SessionProvider's proactive re-auth timer: it defers navigating
    // away while a `[data-unsaved='true']` element is mounted, so a
    // half-typed stack is never wiped out by a background sign-in redirect.
    <section className="mx-auto max-w-140" data-unsaved={form.changed ? "true" : undefined}>
      <PageHeader title="Create stack" trail={[{ label: "Stacks", to: "/stacks" }]} />

      <form
        className="flex flex-col items-start gap-5 rounded-panel border bg-card px-7 pt-6 pb-7"
        onSubmit={handleSubmit}
      >
        <StackFields form={form} busy={mutation.isPending} />
        <button
          type="submit"
          className={cn(buttonClass("primary"), "pointer-coarse:h-11")}
          disabled={form.values.name === "" || mutation.isPending}
        >
          <BusyIcon busy={mutation.isPending} />
          {mutation.isPending ? "Creating…" : "Create stack"}
        </button>
        {form.message && <ErrorLine>{form.message}</ErrorLine>}
      </form>
    </section>
  );
}
