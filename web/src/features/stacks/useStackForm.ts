import { useState } from "react";
import { apiErrorMessage, fieldsShown } from "../../api/problems";
import type { Stack } from "../../api/types";
import { useFieldErrors } from "../../shared/useFieldErrors";
import { tagDrafts, tagField, tagsToSend, withRefusals, withRepeatedKeys, type TagDraft } from "./stackTags";

/** A stack's name, slug and tags as they are sent: an empty slug asks for the
    one the name gives. */
export interface StackValues {
  name: string;
  slug: string;
  tags: Record<string, string>;
}

export type StackForm = ReturnType<typeof useStackForm>;

/**
 * What is typed about a stack, a new one or the one given, and what was refused
 * about it. StackFields draws it. The stack is read once, so one that is read
 * again meanwhile changes nothing that is being typed.
 */
export function useStackForm(stack?: Pick<Stack, "name" | "slug" | "slug_is_derived" | "tags">) {
  const [tags, setTags] = useState<TagDraft[]>(() => tagDrafts(stack?.tags ?? {}));
  // As it would be sent untouched, not as the stack has it: the API keeps the
  // spaces around a tag, and dropping them alone is no change of anyone's.
  const [start] = useState<StackValues>(() => ({
    name: stack?.name ?? "",
    slug: stack && !stack.slug_is_derived ? stack.slug : "",
    tags: tagsToSend(tags)
  }));
  const [name, setName] = useState(start.name);
  const [slug, setSlug] = useState(start.slug);
  const { errors, show, clear } = useFieldErrors("#/");
  const [message, setMessage] = useState("");

  const values: StackValues = { name: name.trim(), slug: slug.trim(), tags: tagsToSend(tags) };
  const changes: Partial<StackValues> = {
    ...(values.name !== start.name && { name: values.name }),
    ...(values.slug !== start.slug && { slug: values.slug }),
    ...(!sameTags(values.tags, start.tags) && { tags: values.tags })
  };

  return {
    name,
    slug,
    tags,
    errors,
    /** What was refused about no field of the form, or "". */
    message,
    values,
    /** What of values isn't what the form started from. */
    changes,
    changed: Object.keys(changes).length > 0,
    setTags,
    setName: (next: string) => {
      setName(next);
      clear("name");
      // An empty slug comes from the name, so this may give one.
      if (slug.trim() === "") clear("slug");
    },
    setSlug: (next: string) => {
      setSlug(next);
      clear("slug");
      // A slug is a way out of a name whose own is taken.
      clear("name");
    },
    /** Before sending: forgets what was refused last time, and says whether
        what is typed can be sent. Of two tags with one key only one could be,
        which matters only if the tags are sent at all. */
    check: (): boolean => {
      setMessage("");
      clear();
      const checked = changes.tags ? withRepeatedKeys(tags) : tags.map((tag) => ({ ...tag, error: undefined }));
      setTags(checked);
      return !checked.some((tag) => tag.error);
    },
    /** Puts each reason on the field it is about, and the rest in message. */
    refuse: (refusal: unknown, fallback: string) => {
      show(refusal);
      setTags(withRefusals(tags, refusal));
      setMessage(apiErrorMessage(refusal, fallback, fieldsShown("#/", ["name", "slug", ...tags.map((tag) => tagField(tag.key))])));
    }
  };
}

/** Whether both hold the same tags, in any order. */
function sameTags(one: Record<string, string>, other: Record<string, string>): boolean {
  const keys = Object.keys(one);
  return keys.length === Object.keys(other).length && keys.every((key) => one[key] === other[key]);
}
