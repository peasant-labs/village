/**
 * Canonical typed barrel for the fairtrade `/ui` components consumed by this app.
 *
 * fairtrade's `/ui` components forward unrecognised props onto their underlying
 * DOM node via `{...rest}` at runtime, but their published `.d.ts` files declare
 * only the design-system props — so native DOM attributes (`onClick`, `type`,
 * `value`, `aria-*`, …) are invisible to TypeScript at the call site. The few
 * components that need those native attributes are re-exported here intersected
 * with the DOM surface they actually forward; the rest are re-exported as-is.
 *
 * Import fairtrade `/ui` through this module (`@/lib/ft-ui`), never directly
 * from `@peasant-labs/fairtrade/ui`, and extend it as more components are
 * adopted. (A future fairtrade `.d.ts` fix removes the need for the widenings.)
 */
import type {
  AnchorHTMLAttributes,
  ButtonHTMLAttributes,
  ChangeEvent,
  ComponentProps,
  ComponentType,
  CSSProperties,
  InputHTMLAttributes,
  ReactNode,
  RefObject,
  TextareaHTMLAttributes,
} from "react";
import {
  Button as FtButton,
  Dialog as FtDialog,
  Checkbox as FtCheckbox,
  Input as FtInput,
  PromptDigest as FtPromptDigest,
  Radio as FtRadio,
  RadioGroup as FtRadioGroup,
  RailSection as FtRailSection,
  RailShell as FtRailShell,
  SessionGroupDisclosure as FtSessionGroupDisclosure,
  OverflowList as FtOverflowList,
  Select as FtSelect,
  SettingGroup as FtSettingGroup,
  SettingRow as FtSettingRow,
  Switch as FtSwitch,
  TeachingEmptyState as FtTeachingEmptyState,
  Textarea as FtTextarea,
} from "@peasant-labs/fairtrade/ui";

/**
 * fairtrade Button. Renders a real `<button>` (default) and forwards native
 * button attributes (`onClick`, `type`, `form`, `aria-*`, …) via `{...rest}`;
 * widen its published type to expose them.
 */
export const Button = FtButton as ComponentType<
  ComponentProps<typeof FtButton> & ButtonHTMLAttributes<HTMLButtonElement>
>;

/**
 * fairtrade Button rendered as a real `<a>` (`as="a"`). It forwards native
 * anchor attributes (`href`, `target`, `rel`, …) via `{...rest}`; widen its
 * published type to expose them. Use it for a control that navigates.
 */
export const LinkButton = FtButton as ComponentType<
  Omit<ComponentProps<typeof FtButton>, "as"> & { as: "a" } & AnchorHTMLAttributes<HTMLAnchorElement>
>;

/**
 * fairtrade Input. Renders a real `<input>` and forwards native input
 * attributes (`value`, `onChange`, `name`, `placeholder`, …) via `{...rest}`.
 */
export const Input = FtInput as ComponentType<
  ComponentProps<typeof FtInput> & InputHTMLAttributes<HTMLInputElement>
>;

/**
 * fairtrade Textarea. Renders a real `<textarea>` and forwards native textarea
 * attributes (`value`, `onChange`, `placeholder`, `rows`, …) via `{...rest}`.
 */
export const Textarea = FtTextarea as ComponentType<
  ComponentProps<typeof FtTextarea> & TextareaHTMLAttributes<HTMLTextAreaElement>
>;

/**
 * fairtrade Select. Renders a real `<select>` (its declared type already covers
 * `value`/`onChange`/`<option>` children); widen it to also expose the native
 * `aria-label` it forwards via `{...rest}`.
 */
export const Select = FtSelect as ComponentType<
  ComponentProps<typeof FtSelect> & { "aria-label"?: string }
>;

/**
 * Components whose published types are already sufficient at this app's
 * call-sites — re-exported as shipped:
 *  - `Pagination` — windowed numbered pager.
 *  - `ProviderTag` / `ProviderName` — brand-marked harness identity.
 *  - `Tag` / `Chip` — neutral / semantic pills.
 *  - `Card` / `Tooltip` / `DataTable` — layout & data chrome.
 *  - `VisibilityEye` — transcript visibility glyph + tooltip.
 *  - `SessionGroupDisclosure` — the collapsed count control for a session
 *    list (0.0.21+); replaces the former local copy.
 *  - `Toast` — the one-line result of an action on the collective pages
 *    (saved, or what went wrong), with its own status or alert role.
 *  - `Segmented` — one track of mutually exclusive options (aria-pressed).
 *  - `ButtonGroup` — one track of related `Button`s sharing their seams; a
 *    `Button` with `pressed` in it is a toggle that can also be disabled.
 *  - `AppPage` — the frame for one page beside the app sidebar: the full
 *    width of the main column, the same padding on the left and the right.
 *  - `SettingsLayout` — a settings page body: fairtrade's settings section
 *    bar beside the sections on a wide page, above them on a narrow one.
 */
export {
  AppPage,
  ButtonGroup,
  Card,
  Chip,
  DataTable,
  Pagination,
  ProviderIcon,
  ProviderName,
  ProviderTag,
  Segmented,
  SettingsLayout,
  Tag,
  Toast,
  Tooltip,
  VisibilityEye,
} from "@peasant-labs/fairtrade/ui";

/**
 * SessionGroupDisclosure, widened. The published `.d.ts` (0.9.1) stops reading
 * the JSDoc after the deprecated `indent` entry, so it drops `testID` and
 * `children`, which the component still takes and renders. The control is
 * compact in every form; `indent` and `showActionHint` are ignored, so this
 * type leaves them out. Remove this widening once fairtrade's published types
 * declare `testID` and `children`.
 */
export const SessionGroupDisclosure = FtSessionGroupDisclosure as ComponentType<{
  label: ReactNode;
  collapsedLabel: ReactNode;
  expanded: boolean;
  onToggle: () => void;
  rowsID: string;
  bare?: boolean;
  testID?: string;
  children?: ReactNode;
}>;

// ── Layout shell ──────────────────────────────────────────────────────────────

/**
 * RailShell — two-column canvas + sticky-rail layout (desktop: 320 px hairline
 *   rail card alongside a scrollable main column; below 880 px: rail collapses
 *   into a fixed bottom-sheet). Compose the `rail` prop with <RailSection>
 *   children.
 * RailSection — one titled hairline section inside a rail. When `collapsible`,
 *   the header becomes a button that toggles the body; the chevron rotates open.
 * SplitRail   — dual-rail variant (outline-left / filters-right), each column
 *   independently collapsible. Use as the `rail` prop of <RailShell> or standalone.
 *
 * Note: RailShell and RailSection are widened because the published `.d.ts`
 * declares optional props (`toolbar`, `sheetMeta`, `title`, `icon`, `meta`) as
 * required `any` in the function parameters — the correct `RailShellProps` /
 * `RailSectionProps` typedefs exist but are not re-exported from the index.
 */
export const RailShell = FtRailShell as ComponentType<{
  toolbar?: ReactNode;
  children: ReactNode;
  rail: ReactNode;
  railSide?: "left" | "right";
  sheetTitle?: string;
  sheetMeta?: ReactNode;
  className?: string;
}>;

export const RailSection = FtRailSection as ComponentType<{
  title?: ReactNode;
  icon?: ComponentType<{ className?: string; size?: number }>;
  meta?: ReactNode;
  children: ReactNode;
  collapsible?: boolean;
  defaultOpen?: boolean;
  className?: string;
}>;

export { SplitRail } from "@peasant-labs/fairtrade/ui";

/**
 * FacetRail — order / provider / topic filter rail for the Explore view.
 * The `.d.ts` already declares `...rest` as `[x: string]: any`; no widening needed.
 */
export { FacetRail } from "@peasant-labs/fairtrade/ui";

// ── KPI / governance tiles ────────────────────────────────────────────────────

/**
 * StatTile   — single KPI tile: mono eyebrow label + large tabular display
 *   number + optional sub line + optional lucide icon.
 * StatGrid   — responsive grid of StatTiles (1–4 columns via container query so
 *   tile widths stay equal wherever the grid is dropped).
 * GovTile    — governance fact: mono eyebrow label + optional icon + value that
 *   may carry one earth-tone accent. Tones: 'amber' | 'teal' | 'olive' | 'clay'
 *   | 'mauve'.
 * ProviderBars — horizontal share distribution (monochrome bars + tabular %).
 *   Bars survive greyscale and AT — length + label + written % encode the data.
 */
export { StatTile, StatGrid, GovTile, ProviderBars } from "@peasant-labs/fairtrade/ui";

// ── Step wizard ───────────────────────────────────────────────────────────────

/**
 * StepWizard    — uncontrolled numbered wizard: progress rail + per-step body
 *   slot + sticky footer (continue / back / submit on the last step). Step bodies
 *   via `children` array (index-aligned to `steps`) or a `renderStep` render-prop
 *   receiving { step, index, isLast, setValid }.
 * StepIndicator — the pure controlled rail alone: numbered square markers joined
 *   by connector lines. current=amber; completed=olive+check (clickable back);
 *   future/unreachable=hairline.
 */
export { StepWizard, StepIndicator } from "@peasant-labs/fairtrade/ui";

// ── Consent / governance dialogs ──────────────────────────────────────────────

/**
 * ConsentDialog  — scrim + bordered modal for governance decisions. Gates the
 *   primary action behind an "i understand and consent" checkbox when
 *   `requireConsent` (default true). Tone: 'primary' | 'danger'. Esc / scrim
 *   click / close all cancel; focus is trapped while open.
 * ConsentSummary — reusable axes grid (icon chip + mono key + value + optional
 *   scope note). Each row carries a tone: 'reveal' (amber) | 'open' (teal) |
 *   'restricted' (clay).
 */
export { ConsentDialog, ConsentSummary } from "@peasant-labs/fairtrade/ui";

// ── Moderation ────────────────────────────────────────────────────────────────

/**
 * ModerationQueue — panel listing pending member-request or share items. Acting
 *   on a row resolves it optimistically in place (buttons swap for an
 *   approved/rejected pill; row struck + dimmed, never removed) so the reviewer
 *   keeps an audit trail.
 * ApprovalBar     — sticky top bar for reviewing a single pending item. Collapses
 *   to a one-line resolved acknowledgement (icon + word) after action rather than
 *   disappearing.
 */
export { ModerationQueue, ApprovalBar } from "@peasant-labs/fairtrade/ui";

// ── Commit graph ──────────────────────────────────────────────────────────────

/**
 * CommitGraph — lane-gutter + selectable row list for commit history (newest
 *   first). Lane 0 = main line; higher lanes = branches. Session commits carry a
 *   sparkle glyph; merge commits get a chip; branch tips get a small tip
 *   affordance. `selectedId` receives the scarce amber treatment.
 */
export { CommitGraph } from "@peasant-labs/fairtrade/ui";

// ── Connection / data state ───────────────────────────────────────────────────

/**
 * DataState          — discriminates between the states a data view can be in so
 *   a dropped connection never reads as "empty". Precedence: loading → skeleton;
 *   disconnected|error → lost-connection panel + retry; empty → `emptyState`
 *   slot; else → children (the real content).
 * ConnectionPill     — small glanceable connection indicator (live / connecting /
 *   disconnected). State encoded in icon + word, never color alone.
 * TeachingEmptyState — empty state that teaches the mechanism: icon + title +
 *   guidance prose + copyable `$ command` chip (with copy button) + privacy line.
 */
/**
 * fairtrade EmptyState — the plain zero-state block (ringed icon + title +
 * message + optional action). Use it where the empty answer is ORDINARY and
 * needs no teaching: TeachingEmptyState explains a mechanism, which is the
 * wrong voice for a list that is simply empty for this viewer.
 */
export { DataState, ConnectionPill, EmptyState } from "@peasant-labs/fairtrade/ui";

/**
 * fairtrade TeachingEmptyState — widened to accept `style` so callers can embed
 * it inside a bordered container and clear its own border/background.
 */
export const TeachingEmptyState = FtTeachingEmptyState as ComponentType<
  ComponentProps<typeof FtTeachingEmptyState> & { style?: CSSProperties }
>;

// ── Sign-in / handle onboarding ───────────────────────────────────────────────

/**
 * SignInProviders — multi-provider OAuth split button. providers[0] is the
 *   primary action ("continue with <label>"); the rest live behind a chevron that
 *   opens a keyboard-operable menu. Fires onSignIn(providerId).
 * HandleClaim    — post-OAuth handle-claim card: @-prefixed input with live
 *   validation states (idle / checking / available / taken / invalid), suggestion
 *   chips derived from suggestedFrom or explicit suggestions[], and a "claim
 *   handle" button disabled until the handle validates as available.
 * OnboardingCard — SignInProviders + HandleClaim composed as one front-door
 *   specimen.
 */
export { SignInProviders, HandleClaim, OnboardingCard } from "@peasant-labs/fairtrade/ui";

// ── Menus ─────────────────────────────────────────────────────────────────────

/**
 * Menu — a dropdown menu owned by one trigger button (`.menu-trigger`), with a
 *   role="menu" popout of role="menuitem" rows (icon, label, optional kbd hint,
 *   danger and separator rows). Keyboard behaviour is the design system's: arrow
 *   keys move, Home/End jump, Esc/Tab/outside-click close, Esc returns focus to
 *   the trigger. Rows fire `onSelect`; they are not links.
 */
export { Menu } from "@peasant-labs/fairtrade/ui";

// ── CLI onboarding ────────────────────────────────────────────────────────────

/**
 * CliSteps       — numbered step list: square amber-tinted number marker + title
 *   + optional body prose + optional CommandBlock, with connector lines between
 *   markers.
 * CommandBlock   — `$ command` mono block with a copy button that flips to an
 *   olive check + the word "copied" for ~1.5 s. Only the command itself (not the
 *   `$`) is copied.
 * GettingStarted — dismissible card wrapping CliSteps: header (title + close
 *   button) over the step list. Dismissed state optionally persists to localStorage
 *   via `storageKey`.
 */
export { CliSteps, CommandBlock, GettingStarted } from "@peasant-labs/fairtrade/ui";

// ── Form controls (checkbox / radio) ─────────────────────────────────────────

/**
 * Checkbox — `<label class="check">` wrapping a styled `<input type="checkbox"
 *   class="check-box">`. Supports controlled (`checked` + `onChange(checked,
 *   event)`) and uncontrolled (`defaultChecked`) use. `children` become the
 *   label text (rendered as-is, never lowercased).
 * Radio    — `<label class="is-radio">` wrapping `<input type="radio"
 *   class="is-radio-dot">`. Always render in groups of ≥2 sharing `name` so a
 *   selection can be changed; a lone radio cannot be deselected (a11y
 *   anti-pattern). For a single binary choice use Checkbox or Switch.
 * RadioGroup — `<div role="radiogroup">` of Radio rows. Handles controlled
 *   (`value` + `onChange(value, event)`) and uncontrolled (`defaultValue`) use.
 *   `ariaLabel` is required for an accessible group name.
 *
 * Note: these are widened because the published `.d.ts` uses `& any` in the
 * function parameter intersection, which collapses all prop types to `any` and
 * prevents TypeScript from inferring callback parameter types at call sites.
 */
export const Checkbox = FtCheckbox as ComponentType<{
  checked?: boolean;
  defaultChecked?: boolean;
  onChange?: (checked: boolean, event: ChangeEvent<HTMLInputElement>) => void;
  disabled?: boolean;
  children?: ReactNode;
}>;

export const Radio = FtRadio as ComponentType<{
  name: string;
  value?: string;
  checked?: boolean;
  defaultChecked?: boolean;
  onChange?: (event: ChangeEvent<HTMLInputElement>) => void;
  disabled?: boolean;
  children?: ReactNode;
}>;

export const RadioGroup = FtRadioGroup as ComponentType<{
  name: string;
  value?: string;
  defaultValue?: string;
  onChange?: (value: string, event: ChangeEvent<HTMLInputElement>) => void;
  options: Array<{ value: string; label: ReactNode; disabled?: boolean }>;
  ariaLabel: string;
}>;

/**
 * fairtrade Switch — a real accessible toggle (`role="switch"`), for a single on/off setting.
 * Prefer this over Checkbox for a setting that takes effect immediately (no form submit), per
 * the fairtrade convention documented on Checkbox above. Its published type is already precise
 * (no `& any` widening needed) — re-exported as shipped.
 */
export const Switch = FtSwitch;

/**
 * fairtrade PromptDigest — the prompts behind a pull request, rendered read-only
 * from the schema type. The design system owns this rendering (labels, clamping,
 * counts, the chain's own structure) and the consuming page supplies only the
 * link for each item, so a page cannot fork the way a digest reads.
 */
export const PromptDigest = FtPromptDigest;

// ── Role roster + inline danger ───────────────────────────────────────────────

/**
 * RoleRoster   — member role roster: avatar/handle + name + org chip + role
 *   select, one row per member. Owner rows are locked (disabled select + lock
 *   glyph, no remove). `onRole(member, role)` fires on role change;
 *   `onRemove(member)` fires when an inline remove confirm is accepted.
 * ConfirmInline — inline destructive-confirm: a trigger button that swaps in
 *   place to "{label}? [yes] [cancel]" — never a modal. `onConfirm` can return
 *   a Promise; `busy` disables yes + shows "{verb}…" while pending.
 * DangerZone   — clay-bordered section wrapping destructive actions. Fronted by
 *   a warning glyph + the literal word "WARNING" so danger is never color-only.
 */
export { RoleRoster, ConfirmInline, DangerZone } from "@peasant-labs/fairtrade/ui";

// ── Navigation / identity ─────────────────────────────────────────────────────

/**
 * GraphSectionNav — route-agnostic subnav renderer (the primitive behind the
 *   fairtrade demo's `.iu-subnav`, already reused by peasant's own TopNavbar and
 *   reused here too). Pass real sections + a `hrefFor`/`LinkComponent` pair to get
 *   real next/link navigation instead of the demo's internal view-switcher.
 * Avatar / AvatarGroup — identity tile: photo with a styled initials fallback
 *   (never a bare bg-mark/text-mark-fg box). AvatarGroup stacks several with
 *   overlap + an optional "+N" overflow tile.
 */
export { GraphSectionNav, Avatar, AvatarGroup } from "@peasant-labs/fairtrade/ui";

// ── Summary lines, short lists and per-field settings ────────────────────────

/**
 * StatsStrip   — one quiet line of value/label pairs above a list ("38
 *   transcripts  9 pull requests"). The host formats every value; a bare number
 *   is grouped. No boxes and no big numerals, unlike StatTile.
 * OverflowList — a short inline list that shows its first items and folds the
 *   rest behind a `+N` button that reveals them in place ("#42, #45 +2").
 *   Nothing is fetched: it can only reveal the items it was given. Widened
 *   because the published type omits the `data-*` attributes it forwards.
 */
export { StatsStrip } from "@peasant-labs/fairtrade/ui";

export const OverflowList = FtOverflowList as ComponentType<
  ComponentProps<typeof FtOverflowList> & { "data-testid"?: string }
>;

/**
 * SettingRow   — one setting that saves on its own: a switch applies the
 *   moment it changes; a text value stays read-only until `edit`, then saves on
 *   `save` or Enter. The host passes `onCommit(next)`, the one write; a rejected
 *   promise restores the previous value and shows the error's message beside
 *   the control. Widened because the published type omits the `data-*` and
 *   `id` attributes it forwards onto its root.
 * SettingGroup — a native <details> of setting rows whose summary names the
 *   group and counts its rows (`count={null}` for a group of actions). Widened
 *   the same way.
 */
export const SettingRow = FtSettingRow as ComponentType<
  ComponentProps<typeof FtSettingRow> & { id?: string; "data-testid"?: string }
>;

export const SettingGroup = FtSettingGroup as ComponentType<
  ComponentProps<typeof FtSettingGroup> & { id?: string; "data-testid"?: string }
>;
// ── Transcript page: link, access, dialog ────────────────────────────────────

/**
 * CopyIconButton — an icon-only copy control for the link beside it. Its name
 *   says what it copies ("copy link"); after a copy the icon becomes a check and
 *   a polite live region says "copied". It renders nothing without a clipboard
 *   (an insecure context), so the link beside it stays the way to copy by hand.
 * AccessList — who can read a transcript: one row per collective with a named
 *   remove button. A row can be marked pending ("adding, waits for approval").
 * CollectivePicker — search plus suggestions for adding a collective. The host
 *   searches and passes the results; the picker reports the query and the choice.
 */
export { CopyIconButton, AccessList, CollectivePicker } from "@peasant-labs/fairtrade/ui";

/**
 * RepoPicker: the dialog an owner links a collective's repositories in:
 *   repositories grouped by owner, a search, select all / clear, and one save
 *   that reports what to link and unlink as `{ add, remove }`. Re-exported as
 *   shipped (its published type is precise).
 */
export { BrandMark, RepoPicker } from "@peasant-labs/fairtrade/ui";

/**
 * fairtrade's number formatters: the one rule every count in the app reads by.
 * `formatCount` shortens for a glance ("1.2k", "66.7B"), `formatInteger`
 * groups exactly ("272,000"), and a missing or unreadable value reads "—".
 */
export { formatCount, formatInteger } from "@peasant-labs/fairtrade/ui";

/** The name a harness goes by ("Claude Code"), for chrome that draws its own mark. */
export { providerDisplayName } from "@peasant-labs/fairtrade/ui";

/** One button for how a list is shown; its parts are native radios or checkboxes. */
export { ViewMenu, ViewMenuMany, ViewMenuOne } from "@peasant-labs/fairtrade/ui";

/** A row's title behind its harness's mark. */
export { TranscriptRowTitle } from "@peasant-labs/fairtrade/ui";

/**
 * The shared transcript library table and the two host contracts that come with
 * it. The table is controlled: it renders the rows, page, and saved view the
 * host gives it and reports changes back, so a host owns the URL and storage.
 * `groupKeysFor` unions a page's bare group keys; `ColumnAlign` is the closed
 * alignment set a host column declares.
 */
export { ColumnAlign, TranscriptLibraryTable, groupKeysFor } from "@peasant-labs/fairtrade/ui";
export type {
  SavedView,
  TranscriptLibraryColumn,
  TranscriptLibraryPage,
} from "@peasant-labs/fairtrade/ui";

/**
 * fairtrade Dialog — a real modal: role=dialog, focus trapped, Escape and the
 * scrim close it, focus returns to the opener. Widened because the published
 * `.d.ts` types every prop as a required `any`, although `footer`,
 * `returnFocusRef`, `size` and `dismissible` are optional at runtime.
 */
export const Dialog = FtDialog as ComponentType<{
  open: boolean;
  onClose: () => void;
  title: ReactNode;
  labelId?: string;
  children: ReactNode;
  footer?: ReactNode;
  returnFocusRef?: RefObject<HTMLElement | null>;
  size?: "default" | "wide";
  className?: string;
  dismissible?: boolean;
}>;
