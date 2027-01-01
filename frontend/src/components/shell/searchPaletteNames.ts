import { closed } from "@peasant-labs/fairtrade/closed-value";

/** The names of the search palette and of the two actions it offers. */
export const SearchPaletteLabel = {
  Dialog: closed("search", "the palette, and the start of the button that opens it"),
  SwitchTheme: closed("switch theme", "the action that changes the theme"),
} as const;
