import { useId } from "react";
import Field from "../../shared/Field";
import { inputClass } from "../../shared/fieldClass";
import StackTagFields from "./StackTagFields";
import { slugFromName } from "./stackWorkflow";
import type { StackForm } from "./useStackForm";
import { Input } from "@/components/ui/input";

/**
 * A stack's name, slug and tags, for a new stack and in a stack's Settings.
 * busy holds them as they were sent until there is an answer: typed over
 * meanwhile, a refusal would have nowhere to go.
 */
export default function StackFields({ form, busy }: { form: StackForm; busy: boolean }) {
  const id = useId();
  return (
    <>
      <Field id={`${id}-name`} label="Name" error={form.errors.name} className="self-stretch">
        {(control) => (
          <Input
            {...control}
            value={form.name}
            onChange={(event) => form.setName(event.target.value)}
            readOnly={busy}
            placeholder="prod"
            autoComplete="off"
            autoFocus
            className={inputClass}
          />
        )}
      </Field>
      <Field id={`${id}-slug`} label="Slug" error={form.errors.slug} className="self-stretch">
        {(control) => (
          <Input
            {...control}
            value={form.slug}
            onChange={(event) => form.setSlug(event.target.value)}
            readOnly={busy}
            // The slug it gets if this stays empty; "prod" goes with Name's own.
            placeholder={slugFromName(form.values.name || "prod")}
            autoComplete="off"
            autoCapitalize="off"
            spellCheck={false}
            className={inputClass}
          />
        )}
      </Field>
      <StackTagFields tags={form.tags} onChange={form.setTags} busy={busy} />
    </>
  );
}
