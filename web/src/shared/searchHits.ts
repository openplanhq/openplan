/**
 * Where a filter query is found in text, as the indices of every matching
 * character, so the list can mark what made a row match. Case and the spaces
 * around the query are ignored. The query is one phrase, spaces and all, as
 * matchesTemplateFilter takes it; a search by words is searchHits.
 */
export function filterHits(text: string, query: string): number[] {
  const needle = query.trim().toLowerCase();
  if (needle === "") {
    return [];
  }
  const haystack = text.toLowerCase();
  const hits: number[] = [];
  for (let at = haystack.indexOf(needle); at !== -1; at = haystack.indexOf(needle, at + needle.length)) {
    for (let index = at; index < at + needle.length; index++) {
      hits.push(index);
    }
  }
  return hits;
}

/**
 * Where the words of a search are found in text, each wherever it is, as the
 * indices of every matching character, in order and each once.
 */
export function searchHits(text: string, query: string): number[] {
  const hits = query.split(/\s+/).flatMap((word) => filterHits(text, word));
  return [...new Set(hits)].sort((a, b) => a - b);
}

/**
 * searchHits for a stack's tag, as indices into how it is drawn, "env: prod".
 * The search knows it without the space, so "env:prod" is found across it.
 */
export function tagHits(key: string, value: string, query: string): number[] {
  return searchHits(`${key}:${value}`, query).map((index) => (index > key.length ? index + 1 : index));
}
