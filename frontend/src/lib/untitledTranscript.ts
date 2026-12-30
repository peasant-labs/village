/**
 * The lowercase chrome a transcript list shows in place of a missing title:
 * the contribute and review pages, the confirm dialog and receipt, the access
 * dialog, the submissions on a profile, and the helper groups. The transcript
 * page's own heading uses the title-case `UNTITLED_TRANSCRIPT_LABEL` instead,
 * because it stands where the title does.
 */
export const UNTITLED_TRANSCRIPT = "untitled transcript";

/**
 * The title a transcript list shows: the stored title as written, or
 * `UNTITLED_TRANSCRIPT` when there is none or it is blank. The stored title is
 * never trimmed or lowercased, because it is the owner's content.
 */
export function listedTranscriptTitle(title: string | null | undefined): string {
  return hasTitle(title) ? title : UNTITLED_TRANSCRIPT;
}

function hasTitle(title: string | null | undefined): title is string {
  return title !== null && title !== undefined && title.trim() !== "";
}

/** The start of a transcript's id, enough to tell the rows of one list apart. */
const SHORT_ID_LENGTH = 8;

/**
 * The short id a list shows beside the name of a transcript without a title,
 * where nothing else on the row is sure to tell two of them apart. Null for a
 * transcript with a title.
 */
export function untitledShortID(title: string | null | undefined, id: string): string | null {
  return hasTitle(title) ? null : id.slice(0, SHORT_ID_LENGTH);
}

/** The name and, without a title, the short id in one line of text, for the name of a control. */
export function distinctTranscriptTitle(title: string | null | undefined, id: string): string {
  const shortID = untitledShortID(title, id);
  return shortID === null ? listedTranscriptTitle(title) : `${listedTranscriptTitle(title)} ${shortID}`;
}
