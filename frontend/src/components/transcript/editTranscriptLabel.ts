import { closed } from "@peasant-labs/fairtrade/closed-value";

/** What the dialog that changes a transcript's title and visibility is called, and its controls. */
export const EditTranscriptLabel = {
  Open: closed("edit title", "the row in the transcript page's more menu that opens it"),
  Dialog: closed("edit transcript", "the dialog, and the pencil on a row that opens it"),
  Title: closed("title", "the box for the transcript's title"),
  Visibility: closed("visibility", "the choice of who can read the transcript"),
  Cancel: closed("cancel", "close it and change nothing"),
  Save: closed("save", "save the changes and close it"),
} as const;
