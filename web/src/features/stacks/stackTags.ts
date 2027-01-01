import { fieldErrors } from "../../api/problems";

/** One tag as it is being typed. */
export interface TagDraft {
  /** Only tells the rows apart. */
  id: number;
  key: string;
  value: string;
  /** Why it was refused, until it is edited. Kept with the tag, not by its
      key: two tags can share one, and a key can be typed again elsewhere. */
  error?: string;
}

/** The tags a stack has, to be typed over. */
export function tagDrafts(tags: Record<string, string>): TagDraft[] {
  return Object.entries(tags).map(([key, value], index) => ({ id: index + 1, key, value }));
}

/** Whether nothing is typed in a tag: it is left out, not refused. */
export function isEmptyTag(tag: TagDraft): boolean {
  return tag.key.trim() === "" && tag.value.trim() === "";
}

/** Where the server says what is wrong with a tag, under the prefix "#/". */
export function tagField(key: string): string {
  return `tags/${key.trim()}`;
}

/** The tags to send. A value with no key is sent too, for the server to
    refuse: dropping it would lose what someone typed without a word. */
export function tagsToSend(tags: TagDraft[]): Record<string, string> {
  return Object.fromEntries(tags.filter((tag) => !isEmptyTag(tag)).map((tag) => [tag.key.trim(), tag.value.trim()]));
}

/** The tags that were sent, each with what the server refused about it. */
export function withRefusals(tags: TagDraft[], refusal: unknown): TagDraft[] {
  const errors = fieldErrors(refusal, "#/");
  return tags.map((tag) => ({ ...tag, error: isEmptyTag(tag) ? undefined : errors[tagField(tag.key)] }));
}

const KEY_TAKEN = "another tag already has this key";

/** Whether an earlier tag has this one's key: what is sent holds one of them. */
function repeatsAKey(tag: TagDraft, index: number, tags: TagDraft[]): boolean {
  const key = tag.key.trim();
  return key !== "" && tags.findIndex((other) => other.key.trim() === key) < index;
}

/** The tags as they stand before they are sent: each that repeats a key says
    so, and nothing else is known to be wrong. */
export function withRepeatedKeys(tags: TagDraft[]): TagDraft[] {
  return tags.map((tag, index) => ({ ...tag, error: repeatsAKey(tag, index, tags) ? KEY_TAKEN : undefined }));
}

/** The tags after one was edited or removed, which can free another's key. */
export function withFreedKeys(tags: TagDraft[]): TagDraft[] {
  return tags.map((tag, index) => (tag.error === KEY_TAKEN && !repeatsAKey(tag, index, tags) ? { ...tag, error: undefined } : tag));
}
