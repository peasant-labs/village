/** One transcript and the transcript the server says started it, if any. */
export interface TranscriptParent {
  id: string;
  parentId: string | null | undefined;
}

/**
 * The ids of the subagent transcripts under `id`, at any depth, among `rows`:
 * everything its owner has published.
 *
 * They are counted for a sentence. What a deletion takes is the server's to decide
 * (`ListOwnedSubagentTranscripts`), and this follows the same links in the same
 * way: when transcripts name each other in a circle, none is under another, so
 * a step never goes back to one above `id`.
 */
export function subagentTranscriptsUnder(rows: readonly TranscriptParent[], id: string): string[] {
  const parentOf = new Map(rows.map((row) => [row.id, row.parentId]));
  const children = new Map<string, string[]>();
  for (const { id: child, parentId } of rows) {
    if (parentId) children.set(parentId, [...(children.get(parentId) ?? []), child]);
  }
  const seen = new Set<string>([id]);
  for (let above = parentOf.get(id); above && !seen.has(above); above = parentOf.get(above)) seen.add(above);
  const under: string[] = [];
  const reached = [id];
  for (let next = reached.pop(); next !== undefined; next = reached.pop()) {
    for (const child of children.get(next) ?? []) {
      if (seen.has(child)) continue;
      seen.add(child);
      under.push(child);
      reached.push(child);
    }
  }
  return under.sort();
}
