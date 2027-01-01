/** One tag as it is being typed. id only tells the rows apart. */
export interface TagDraft {
  id: number;
  key: string;
  value: string;
}

/** Whether nothing is typed in a tag: it is left out, not refused. */
export function isEmptyTag(tag: TagDraft): boolean {
  return tag.key.trim() === "" && tag.value.trim() === "";
}

/** Where useFieldErrors keeps what is wrong with a tag, for the prefix "#/". */
export function tagField(key: string): string {
  return `tags/${key.trim()}`;
}

/** The tags to send. A value with no key is sent too, for the server to
    refuse: dropping it would lose what someone typed without a word. */
export function tagsToSend(tags: TagDraft[]): Record<string, string> {
  return Object.fromEntries(tags.filter((tag) => !isEmptyTag(tag)).map((tag) => [tag.key.trim(), tag.value.trim()]));
}

/** What is wrong before anything is sent: a key given twice, of which an
    object holds one. By field, as the server's refusals are. */
export function repeatedKeys(tags: TagDraft[]): Record<string, string> {
  const keys = tags.map((tag) => tag.key.trim()).filter((key) => key !== "");
  const repeated = keys.filter((key, index) => keys.indexOf(key) !== index);
  return Object.fromEntries(repeated.map((key) => [tagField(key), "another tag already has this key"]));
}
