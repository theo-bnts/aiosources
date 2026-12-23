// Keep saved definitions editable without rewriting their original identifier.
// New templates and selections use json; http_json remains readable on upgrade.
export function isJSONAdapter(adapter: unknown): boolean {
  return adapter === 'json' || adapter === 'http_json'
}

export const responseChecksHelp =
  'Stops the import when the source announces another position or fewer records than before. If the total rises, new records are arriving: the import completes and keeps published torrents that are missing from the listing until another (Re)build.'
