/**
 * The lowercase chrome a transcript list shows in place of a missing title:
 * the contribute page, its confirm dialog and receipt, the access dialog, and
 * the helper groups. The transcript page's own heading uses the title-case
 * `UNTITLED_TRANSCRIPT_LABEL` instead, because it stands where the title does.
 */
export const UNTITLED_TRANSCRIPT = "untitled transcript";

/**
 * The title a transcript list shows: the stored title as written, or
 * `UNTITLED_TRANSCRIPT` when there is none or it is blank. The stored title is
 * never trimmed or lowercased, because it is the owner's content.
 */
export function listedTranscriptTitle(title: string | null | undefined): string {
  return title !== null && title !== undefined && title.trim() !== "" ? title : UNTITLED_TRANSCRIPT;
}
