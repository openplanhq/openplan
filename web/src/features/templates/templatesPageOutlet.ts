/**
 * The list's filter and its setter, held by TemplatesLayout above /templates
 * and the pages below it, so the list keeps it while a template is open.
 */
export type TemplatesFilter = [filter: string, setFilter: (filter: string) => void];
