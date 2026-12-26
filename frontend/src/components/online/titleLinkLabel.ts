import { closed } from "@peasant-labs/fairtrade/closed-value";

/** The control beside a title too long for its two lines. */
export const TitleLinkLabel = {
  Open: closed("show full title", "shows every line of the title"),
  Close: closed("shorten title", "puts the title back to two lines"),
} as const;
