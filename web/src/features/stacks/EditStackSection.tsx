import { useId, useState, type FormEvent } from "react";
import { useUpdateStackMutation } from "../../api/queries";
import type { Stack } from "../../api/types";
import { useTenantID } from "../../auth/useTenantID";
import BusyIcon from "../../shared/BusyIcon";
import { buttonClass } from "../../shared/buttonClass";
import ErrorLine from "../../shared/ErrorLine";
import SettingsSection from "./SettingsSection";
import StackFields from "./StackFields";
import { useStackForm } from "./useStackForm";
import { cn } from "@/lib/utils";

const TITLE = "Name, slug and tags";

// What the stack is called and tagged, in its Settings: a row like the others
// there, whose Edit opens the fields in its place (issue #1049, option B, the
// owner, 2027-01-01).
export default function EditStackSection({ stack }: { stack: Stack }) {
  const [editing, setEditing] = useState<"not yet" | "now" | "done">("not yet");

  if (editing === "now") {
    return <EditStack stack={stack} onClose={() => setEditing("done")} />;
  }
  return (
    <SettingsSection
      title={TITLE}
      description="What this stack is called, and what it is found by."
      reason=""
      action={
        <button
          type="button"
          // Back from the fields, which took the focus with them.
          autoFocus={editing === "done"}
          className={cn(buttonClass("outline"), "pointer-coarse:h-11")}
          onClick={() => setEditing("now")}
        >
          Edit
        </button>
      }
    />
  );
}

// Mounted by Edit and unmounted as it closes, so it always opens as the stack
// is. Only what was changed is sent: the whole form would undo what someone
// else changed meanwhile.
function EditStack({ stack, onClose }: { stack: Stack; onClose: () => void }) {
  const headingId = useId();
  const form = useStackForm(stack);
  const mutation = useUpdateStackMutation(useTenantID(), stack.id);
  const ready = form.changed && form.values.name !== "";

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault();
    if (!ready || !form.check()) return;
    try {
      await mutation.mutateAsync(form.changes);
      onClose();
    } catch (err) {
      form.refuse(err, "Failed to save the changes");
    }
  };

  return (
    // data-unsaved: read by SessionProvider's proactive re-auth timer, which
    // defers navigating away while it is there.
    <section aria-labelledby={headingId} className="flex flex-col gap-4 rounded-lg border px-5 pt-4 pb-5" data-unsaved={form.changed ? "true" : undefined}>
      <h3 id={headingId} className="text-section-title">
        {TITLE}
      </h3>
      <form className="flex max-w-140 flex-col items-start gap-5" onSubmit={handleSubmit}>
        <StackFields form={form} busy={mutation.isPending} />
        <div className="flex gap-2">
          <button type="submit" className={cn(buttonClass("primary"), "pointer-coarse:h-11")} disabled={!ready || mutation.isPending}>
            <BusyIcon busy={mutation.isPending} />
            {mutation.isPending ? "Saving…" : "Save changes"}
          </button>
          <button type="button" className={cn(buttonClass("outline"), "pointer-coarse:h-11")} disabled={mutation.isPending} onClick={onClose}>
            Cancel
          </button>
        </div>
        {form.message && <ErrorLine>{form.message}</ErrorLine>}
      </form>
    </section>
  );
}
