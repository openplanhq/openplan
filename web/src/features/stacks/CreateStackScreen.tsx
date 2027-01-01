import { useState, type FormEvent } from "react";
import { useNavigate } from "react-router";
import { apiErrorMessage, fieldsShown } from "../../api/problems";
import { useCreateStackMutation } from "../../api/queries";
import { useTenantID } from "../../auth/useTenantID";
import { buttonClass } from "../../shared/buttonClass";
import ErrorLine from "../../shared/ErrorLine";
import Field from "../../shared/Field";
import { inputClass } from "../../shared/fieldClass";
import PageHeader from "../../shared/PageHeader";
import { useFieldErrors } from "../../shared/useFieldErrors";
import BusyIcon from "../../shared/BusyIcon";
import { slugFromName } from "./stackWorkflow";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";

// Create stack, on openplan UI: its header and trail on the canvas, and the
// form in one card at the width of a form column (the owner's pick on issue
// 524).
export default function CreateStackScreen() {
  const tenantID = useTenantID();
  const navigate = useNavigate();
  const mutation = useCreateStackMutation(tenantID);
  const [name, setName] = useState("");
  const [slug, setSlug] = useState("");
  const [errorMessage, setErrorMessage] = useState("");
  const { errors, show, clear } = useFieldErrors("#/");

  const trimmed = name.trim();
  const unsaved = trimmed !== "" || slug.trim() !== "";

  // A slug left empty is made from the name, so either one can be the way out
  // of what was wrong with the other.
  const clearNameAndSlug = () => {
    clear("name");
    clear("slug");
  };

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault();
    if (trimmed === "") return;
    setErrorMessage("");
    clear();
    try {
      const result = await mutation.mutateAsync({ name: trimmed, slug: slug.trim(), tags: {} });
      navigate(`/stacks/${result.id}`);
    } catch (err) {
      // Each field's problem shows under it; the line under the button says
      // anything else.
      show(err);
      setErrorMessage(apiErrorMessage(err, "Failed to create stack", fieldsShown("#/", ["name", "slug"])));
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
    <section className="mx-auto max-w-140" data-unsaved={unsaved ? "true" : undefined}>
      <PageHeader title="Create stack" trail={[{ label: "Stacks", to: "/stacks" }]} />

      <form
        className="flex flex-col items-start gap-5 rounded-panel border bg-card px-7 pt-6 pb-7"
        onSubmit={handleSubmit}
      >
        <Field id="create-stack-name" label="Name" error={errors.name} className="self-stretch">
          {(control) => (
            <Input
              {...control}
              value={name}
              onChange={(event) => {
                setName(event.target.value);
                clearNameAndSlug();
              }}
              placeholder="prod"
              autoComplete="off"
              autoFocus
              className={inputClass}
            />
          )}
        </Field>
        <Field id="create-stack-slug" label="Slug" error={errors.slug} className="self-stretch">
          {(control) => (
            <Input
              {...control}
              value={slug}
              onChange={(event) => {
                setSlug(event.target.value);
                clearNameAndSlug();
              }}
              // The slug it gets if this stays empty; "prod" goes with Name's own.
              placeholder={slugFromName(trimmed || "prod")}
              autoComplete="off"
              autoCapitalize="off"
              spellCheck={false}
              className={inputClass}
            />
          )}
        </Field>
        <button
          type="submit"
          className={cn(buttonClass("primary"), "pointer-coarse:h-11")}
          disabled={trimmed === "" || mutation.isPending}
        >
          <BusyIcon busy={mutation.isPending} />
          {mutation.isPending ? "Creating…" : "Create stack"}
        </button>
        {errorMessage && <ErrorLine>{errorMessage}</ErrorLine>}
      </form>
    </section>
  );
}
