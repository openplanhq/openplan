import { useId, useRef } from "react";
import { Plus, X } from "lucide-react";
import { buttonClass } from "../../shared/buttonClass";
import ErrorLine from "../../shared/ErrorLine";
import { fieldLabelClass, inputClass } from "../../shared/fieldClass";
import { isEmptyTag, tagField, type TagDraft } from "./stackTags";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";

/**
 * A stack's tags as a form: a key box and a value box each, with Add tag under
 * them. Two boxes, not one for "env: production", because a key may hold a
 * colon itself (issue #1048, option A, the owner, 2027-01-01).
 */
export default function StackTagFields({
  tags,
  errors,
  onChange
}: {
  tags: TagDraft[];
  /** What was refused, by field (tagField). */
  errors: Record<string, string>;
  /** was is the tag an edit or a removal changed, as it stood before. */
  onChange: (tags: TagDraft[], was?: TagDraft) => void;
}) {
  const idPrefix = useId();
  const addRef = useRef<HTMLButtonElement>(null);

  const edit = (tag: TagDraft, change: Partial<TagDraft>) =>
    onChange(
      tags.map((other) => (other.id === tag.id ? { ...tag, ...change } : other)),
      tag
    );

  return (
    <fieldset className="flex min-w-0 flex-col gap-2 self-stretch">
      <legend className={cn(fieldLabelClass, "mb-1.5")}>Tags</legend>
      {tags.map((tag, index) => {
        const field = tagField(tag.key);
        // Of two tags with one key, the later one says so. An empty tag isn't
        // sent, so nothing is ever wrong with it.
        const sayLater = tags.slice(index + 1).some((other) => !isEmptyTag(other) && tagField(other.key) === field);
        const error = isEmptyTag(tag) || sayLater ? undefined : errors[field];
        const errorId = `${idPrefix}-${tag.id}-error`;
        return (
          <div key={tag.id} className="flex min-w-0 flex-col gap-1.5">
            <div className="flex items-center gap-2">
              <Input
                aria-label={`Tag ${index + 1} key`}
                aria-invalid={error ? true : undefined}
                aria-describedby={error ? errorId : undefined}
                value={tag.key}
                onChange={(event) => edit(tag, { key: event.target.value })}
                placeholder="Key"
                // Only a tag just added is empty as it appears, and that is
                // the one to type in next.
                autoFocus={isEmptyTag(tag)}
                autoComplete="off"
                autoCapitalize="off"
                spellCheck={false}
                className={cn(inputClass, "flex-1")}
              />
              <Input
                aria-label={`Tag ${index + 1} value`}
                value={tag.value}
                onChange={(event) => edit(tag, { value: event.target.value })}
                placeholder="Value"
                autoComplete="off"
                autoCapitalize="off"
                spellCheck={false}
                className={cn(inputClass, "flex-1")}
              />
              <button
                type="button"
                aria-label={`Remove tag ${tag.key.trim() || index + 1}`}
                className={buttonClass("icon")}
                onClick={() => {
                  onChange(
                    tags.filter((other) => other.id !== tag.id),
                    tag
                  );
                  // The button that had the focus is gone with its tag.
                  addRef.current?.focus();
                }}
              >
                <X aria-hidden="true" className="size-3.5" strokeWidth={2.25} />
              </button>
            </div>
            {error && (
              <ErrorLine id={errorId} live={false}>
                {error}
              </ErrorLine>
            )}
          </div>
        );
      })}
      <button
        ref={addRef}
        type="button"
        className={cn(buttonClass("outline", "sm"), "self-start pointer-coarse:h-11")}
        onClick={() => onChange([...tags, { id: Math.max(0, ...tags.map((tag) => tag.id)) + 1, key: "", value: "" }])}
      >
        <Plus data-icon="inline-start" aria-hidden="true" className="size-3.25" strokeWidth={2.42} />
        Add tag
      </button>
    </fieldset>
  );
}
