/** One stretch of a label: the words the person typed, or the text between them. */
export type Run = { text: string; matched: boolean };

/** What was typed, as the words to look for, ignoring case. */
export function searchWords(typed: string): string[] {
  return typed.toLowerCase().split(/\s+/).filter(Boolean);
}

/** Whether every word is somewhere in the text. No words match everything. */
export function matchesEvery(text: string, words: readonly string[]): boolean {
  const lower = text.toLowerCase();
  return words.every((word) => lower.includes(word));
}

/** The text cut where a word matches, so a row can mark what was found. */
export function matchedRuns(text: string, words: readonly string[]): Run[] {
  if (words.length === 0) return [{ text, matched: false }];
  const pattern = new RegExp(words.map((word) => word.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("|"), "gi");
  const runs: Run[] = [];
  let from = 0;
  for (const match of text.matchAll(pattern)) {
    if (match.index > from) runs.push({ text: text.slice(from, match.index), matched: false });
    runs.push({ text: match[0], matched: true });
    from = match.index + match[0].length;
  }
  if (from < text.length) runs.push({ text: text.slice(from), matched: false });
  return runs;
}
