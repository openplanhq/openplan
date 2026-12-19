/**
 * What a move to /templates carries: after a delete, the name of the
 * template that is gone, so the page can say so; the panel that asked for it
 * is gone with it.
 */
export interface TemplatesLocationState {
  deletedTemplate?: string;
}

/**
 * The list's filter and its setter, held by TemplatesLayout above /templates
 * and the pages below it, so the list keeps it while a template is open.
 */
export type TemplatesFilter = [filter: string, setFilter: (filter: string) => void];
