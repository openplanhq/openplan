import { useId, useRef, type KeyboardEvent } from "react";
import { Plus, X } from "lucide-react";
import { buttonClass } from "../../shared/buttonClass";
import ErrorLine from "../../shared/ErrorLine";
import { fieldLabelClass, inputClass } from "../../shared/fieldClass";
import { isEmptyTag, withFreedKeys, type TagDraft } from "./stackTags";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";

/**
 * A stack's tags as a form: a key box and a value box each, with Add tag under
 * them. Two boxes, not one for "env: production", because a key may hold a
 * colon itself (issue #1048, option A, the owner, 2027-01-01).
 */
export default function StackTagFields({
  tags,
  onChange,
  busy
}: {
  tags: TagDraft[];
  onChange: (tags: TagDraft[]) => void;
  /** The tags are being sent, and can't be changed until there is an answer. */
  busy: boolean;
}) {
  const idPrefix = useId();
  const addRef = useRef<HTMLButtonElement>(null);

  const edit = (tag: TagDraft, change: Partial<TagDraft>) =>
    onChange(withFreedKeys(tags.map((other) => (other.id === tag.id ? { ...tag, error: undefined, ...change } : other))));

  const add = () => onChange([...tags, { id: Math.max(0, ...tags.map((tag) => tag.id)) + 1, key: "", value: "" }]);

  // Enter in a form's box sends the form, and a stack half tagged with it. In a
  // tag it goes on to the next box instead, as someone adding several means it.
  function onEnter(event: KeyboardEvent<HTMLInputElement>, next: () => void) {
    // isComposing: Enter that commits an input method's text isn't one.
    if (event.key !== "Enter" || event.nativeEvent.isComposing) return;
    event.preventDefault();
    next();
  }

  return (
    <fieldset className="flex min-w-0 flex-col gap-2 self-stretch">
      <legend className={cn(fieldLabelClass, "mb-1.5")}>Tags</legend>
      {tags.map((tag, index) => {
        const errorId = `${idPrefix}-${tag.id}-error`;
        const valueId = `${idPrefix}-${tag.id}-value`;
        return (
          <div key={tag.id} className="flex min-w-0 flex-col gap-1.5">
            <div className="flex items-center gap-2">
              <Input
                aria-label={`Tag ${index + 1} key`}
                aria-invalid={tag.error ? true : undefined}
                aria-describedby={tag.error ? errorId : undefined}
                value={tag.key}
                onChange={(event) => edit(tag, { key: event.target.value })}
                onKeyDown={(event) => onEnter(event, () => document.getElementById(valueId)?.focus())}
                readOnly={busy}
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
                id={valueId}
                aria-label={`Tag ${index + 1} value`}
                value={tag.value}
                onChange={(event) => edit(tag, { value: event.target.value })}
                onKeyDown={(event) =>
                  onEnter(event, () => {
                    // A new tag's key takes the focus as it appears.
                    if (!busy && !isEmptyTag(tag)) add();
                  })
                }
                readOnly={busy}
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
                disabled={busy}
                onClick={() => {
                  onChange(withFreedKeys(tags.filter((other) => other.id !== tag.id)));
                  // The button that had the focus is gone with its tag.
                  addRef.current?.focus();
                }}
              >
                <X aria-hidden="true" className="size-3.5" strokeWidth={2.25} />
              </button>
            </div>
            {tag.error && (
              <ErrorLine id={errorId} live={false}>
                {tag.error}
              </ErrorLine>
            )}
          </div>
        );
      })}
      <button
        ref={addRef}
        type="button"
        className={cn(buttonClass("outline", "sm"), "self-start pointer-coarse:h-11")}
        disabled={busy}
        onClick={add}
      >
        <Plus data-icon="inline-start" aria-hidden="true" className="size-3.25" strokeWidth={2.42} />
        Add tag
      </button>
    </fieldset>
  );
}
