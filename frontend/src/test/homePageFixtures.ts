import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { parse } from "yaml";
import { assertExactKeys, assertNamesMatch } from "@/test/fixtureAssertions";
import { providerDisplayName } from "@/lib/ft-ui";
import { isHarness } from "@/lib/harness";
import { ALL_VILLAGE_COLUMNS } from "@/lib/homeView";

/**
 * Loader for `src/testdata/home-page.yaml` — the case corpus behind
 * `src/homePage.test.tsx`.
 *
 * Deletion protection is a required-NAME manifest per group. A deleted case
 * fails the loader because its name goes missing from the declared set, not
 * because a tally shrinks: a count guard churns on every legitimate addition
 * and conflicts whenever two changes append at once.
 *
 * Every consistency rule below is derived from the FIXTURE's own data, never
 * from the page's constants. A rule that read a production constant would
 * move with the code it is supposed to hold still.
 */

export type HomeRouteSurface = "home" | "marketing" | "explore";

export type HomeRouteCase = {
  name: string;
  path: string;
  viewerUsername: string | null;
  expectSurface: HomeRouteSurface;
};

/** One pull request reference as a fixture writes it: `owner/name` and a number. */
export type HomePullRequestRefCase = {
  repo: string;
  number: number;
};

export type HomePullRequestsCase = {
  count: number;
  recent: HomePullRequestRefCase[];
};

export type HomeTranscriptCase = {
  id: string;
  title: string;
  projectHash: string;
  projectDisplayName: string;
  publishedAt: string;
  /** The session id the recording harness used. Defaults to the row's own id.
   *  Only a case about started sessions has to say it. */
  localID?: string;
  /** The harness id of the session that started this one, or null when nothing
   *  did. Absent in `home-page.yaml`, whose cases are not about parentage; the
   *  started-session corpus supplies it. */
  parentSessionID?: string | null;
  /** The row's pull request summary. Absent means none. */
  pullRequests?: HomePullRequestsCase;
  /** The collectives that approved the row. Absent means none. */
  sharedWith?: string[];
  /** The row's own visibility. Absent means private. */
  visibility?: "private" | "shared" | "public";
  modelProvider?: string;
  /** The row's three turn counts as the server serves them. Absent means the
   *  shared fixture row's own. Not a `home-page.yaml` field: only the corpus
   *  about which count a row prints supplies it. */
  turnCounts?: { stored: number | null; conversation: number | null; displayed: number | null };
};

/** How the owner-scoped list request behaves for a case. */
export type HomeRequestFailure = "never" | "always" | "after-first-answer";

/**
 * The answers the home page can land on. A closed set, so a case cannot name a
 * seventh surface and quietly assert nothing.
 */
export type HomeSurface =
  | "rows"
  | "empty"
  | "failure"
  | "stale"
  | "skeleton"
  | "no-handle";

export type HomeStatsCase = {
  transcripts: number;
  turns: number;
  durationMs: number;
  tokens: number;
  pullRequests: number;
};

export type HomeCollectiveCase = {
  id: string;
  name: string;
  role: "owner" | "member" | "contributor";
  members: number;
};

export type HomeContributionCase = {
  id: string;
  name: string;
  pending: number;
};

/** What the pull requests column does past the numbers it shows. */
export type HomePullRequestMore = "none" | "reveal" | "link";

export type HomePullRequestCellCase = {
  title: string;
  /** The numbers shown before any `+N`, as they read (`#42`). */
  shown: string[];
  more: HomePullRequestMore;
};

/** One numbered page the case presses through: the page, its closed size, and
 *  the rows it lists. */
export type HomePageCase = {
  page: number;
  perPage: number;
  expectRowTitles: string[];
  /** A column to toggle after this page settles, before moving to the next. */
  toggleColumn?: string;
  /** Whether this page renders a compact continuation row once settled. */
  expectContinuationRows?: boolean;
};

export type HomeCase = {
  name: string;
  viewerUsername: string;
  transcripts: HomeTranscriptCase[];
  /** Whether the account claims a chosen handle. */
  usernameChosen: boolean;
  requestFailure: HomeRequestFailure;
  expectHomeSurface: HomeSurface;
  /** What the table lists once settled: the first page, or the clamp target. */
  expectRowTitles: string[];
  expectProjectLinks: { title: string; href: string | null }[];
  stats?: HomeStatsCase;
  expectStats?: string[];
  collectives?: HomeCollectiveCase[];
  contributions?: HomeContributionCase[];
  expectWaiting?: string[];
  search?: { query: string; expectRowTitles: string[] };
  /** The numbered pages the case presses through, in order. */
  pages?: HomePageCase[];
  /** A cold URL page past the last page: the client asks for it, reads the
   *  echoed total, then asks for the last page in a second request. */
  clampFrom?: number;
  /** A page the case returns to with the pager after pressing forward. */
  returnToPage?: number;
  /** Whether the settled page renders a compact continuation row for a group
   *  that began on the page immediately before it. */
  expectContinuationRows?: boolean;
  /** The URL grouping the case mounts with; defaults to the flat list. */
  groupBy?: "project" | "collective" | "agent" | "none";
  /** Page-size changes made from the settled page, in order: the table resets
   *  to page one at each new size. */
  pageSizeChanges?: { to: number; expectRowTitles: string[] }[];
  /** The page the URL carries when the page mounts. Defaults to 1. */
  startPage?: number;
  /** Every page the test expects to see requested, in order. */
  expectRequestedPages?: number[];
  expectPullRequestCells?: HomePullRequestCellCase[];
  expectSharedWithCells?: { title: string; text: string[] }[];
  /** The agent cell: the brand mark drawn (or none) and the agent name beside it. */
  expectProviderMarks?: { title: string; brand: string | null; name: string }[];
};

/**
 * A case as tests consume it: the fixture's own fields plus what the loader
 * derives from them.
 *
 * `malformedCount` is DERIVED, never written in the fixture — a hand-written
 * integer beside the rows that already state the fact is a tally to keep in
 * sync on every edit. It is a separate type rather than an optional field on
 * {@link HomeCase} so the YAML shape stays honest: `HomeCase` describes what
 * the file may contain, and the strict-key check is written against exactly
 * that.
 */
export type LoadedHomeCase = HomeCase & {
  /** How many supplied rows carry no project identity, and so are reported as
   *  an anomaly and listed without a project link. */
  malformedCount: number;
};

export type HomeViewerChangeCase = {
  name: string;
  firstViewer: string;
  secondViewer: string;
};

export type HomeSortRow = {
  id: string;
  publishedAt: string;
};

export type HomeSortCase = {
  name: string;
  given: HomeSortRow[];
  expectOrder: string[];
};

export type HomeNavCase = {
  name: string;
  isLoggedIn: boolean;
  pathname: string;
  expectNav: "sections" | "public" | "none";
  expectLabels: string[];
  expectActiveLabel: string | null;
  expectBackHref: string | null;
};

/** What choosing an account-menu item must do. A closed set. */
export type AccountMenuEffect = "navigate" | "sign-out";

export type AccountMenuCase = {
  name: string;
  item: string;
  effect: AccountMenuEffect;
  /** The route `navigate` pushes; null for any other effect. */
  target: string | null;
};

/** The parsed file, before the loader derives anything. */
type ParsedHomePageFixtures = {
  routeCases: HomeRouteCase[];
  navCases: HomeNavCase[];
  accountMenuCases: AccountMenuCase[];
  homeCases: HomeCase[];
  sortCases: HomeSortCase[];
  viewerChangeCases: HomeViewerChangeCase[];
};

export type HomePageFixtures = {
  routeCases: HomeRouteCase[];
  navCases: HomeNavCase[];
  accountMenuCases: AccountMenuCase[];
  homeCases: LoadedHomeCase[];
  sortCases: HomeSortCase[];
  viewerChangeCases: HomeViewerChangeCase[];
};

const requiredRouteCaseNames = [
  "signed-out-visitor-at-the-root-leaves-for-the-marketing-site",
  "signed-out-visitor-at-login-leaves-for-the-marketing-site",
  "signed-in-visitor-at-the-root-gets-their-own-home",
  "signed-in-visitor-at-explore-gets-explore",
  "signed-out-visitor-at-explore-leaves-for-the-marketing-site",
] as const;

const requiredNavCaseNames = [
  "signed-in-visitor-at-the-root-highlights-home",
  "signed-in-visitor-at-their-collective-highlights-it",
  "signed-in-visitor-at-another-collective-highlights-collectives",
  "a-transcript-page-highlights-home",
  "a-transcript-opened-from-their-collective-highlights-it",
  "a-transcript-opened-from-another-collective-highlights-collectives",
  "a-transcript-opened-from-a-pull-request-highlights-pull-requests",
  "a-transcript-opened-from-home-highlights-home",
  "a-pull-request-page-highlights-pull-requests",
  "discover-highlights-discover",
  "signed-in-visitor-at-explore-highlights-discover",
  "signed-in-visitor-at-publish-highlights-nothing",
  "a-collectives-settings-page-keeps-the-sections",
  "signed-out-visitor-at-the-root-is-offered-no-entries",
  "signed-out-visitor-at-explore-is-offered-no-entries",
  "a-signed-out-transcript-reader-gets-no-sidebar",
  "a-signed-out-privacy-reader-gets-the-public-bar",
] as const;

const navCaseKeys = [
  "name",
  "isLoggedIn",
  "pathname",
  "expectNav",
  "expectLabels",
  "expectActiveLabel",
  "expectBackHref",
];

const requiredAccountMenuCaseNames = [
  "profile-opens-the-signed-in-persons-profile",
  "settings-opens-the-signed-in-persons-settings",
  "sign-out-ends-the-session",
] as const;

const accountMenuCaseKeys = ["name", "item", "effect", "target"];
const accountMenuEffects: readonly AccountMenuEffect[] = ["navigate", "sign-out"];

const requiredHomeCaseNames = [
  "canonical-provider-marks-use-received-harness-without-provider-facts",
  "a-short-library-shows-real-page-numbers",
  "an-out-of-range-page-clamps-to-the-last-page",
  "a-search-resets-to-page-one",
  "a-continuing-group-opens-with-a-compact-continuation-row",
  "returning-to-page-one-restores-full-group-labels",
  "changing-the-page-size-resets-to-the-first-page",
  "recent-sessions-lead-and-projects-follow",
  "public-access-is-named-alongside-approved-collectives",
  "pending-private-submission-does-not-claim-author-only-access",
  "private-visibility-does-not-claim-retained-approved-members-can-read",
  "a-long-library-pages-without-dropping-transcripts",
  "a-person-with-nothing-published-gets-the-teaching-empty-state",
  "a-username-needing-escaping-still-links-to-its-project",
  "a-row-arriving-without-a-project-identity-is-reported-not-dropped",
  "a-failed-request-is-not-an-empty-library",
  "a-failed-refresh-keeps-the-rows-it-already-had",
  "a-handle-still-being-chosen-asks-for-nothing",
  "a-chosen-handle-that-is-blank-says-so",
  "the-stats-line-states-the-personal-totals",
  "a-search-lists-only-the-matching-transcripts",
  "a-search-that-matches-nothing-says-so",
  "the-pull-request-column-with-none-one-and-several",
  "transcripts-waiting-for-approval-are-listed-by-collective",
  "nothing-waiting-draws-no-waiting-section",
] as const;

const routeCaseKeys = ["name", "path", "viewerUsername", "expectSurface"];
const transcriptKeys = ["id", "title", "projectHash", "projectDisplayName", "publishedAt"];
const optionalTranscriptKeys = ["pullRequests", "sharedWith", "visibility", "modelProvider"];
const homeCaseKeys = [
  "name",
  "viewerUsername",
  "transcripts",
  "usernameChosen",
  "requestFailure",
  "expectHomeSurface",
  "expectRowTitles",
  "expectProjectLinks",
];
const optionalHomeCaseKeys = [
  "stats",
  "expectStats",
  "collectives",
  "contributions",
  "expectWaiting",
  "search",
  "pages",
  "clampFrom",
  "returnToPage",
  "expectContinuationRows",
  "groupBy",
  "pageSizeChanges",
  "startPage",
  "expectRequestedPages",
  "expectPullRequestCells",
  "expectSharedWithCells",
  "expectProviderMarks",
];

/** Like {@link assertExactKeys}, for a row whose optional fields may be absent:
 *  every required key present, and nothing outside required ∪ optional. */
function assertKeysWithin(
  value: object,
  required: string[],
  optional: string[],
  location: string,
): void {
  const keys = Object.keys(value);
  const missing = required.filter((k) => !keys.includes(k));
  const unknown = keys.filter((k) => !required.includes(k) && !optional.includes(k));
  if (missing.length > 0 || unknown.length > 0) {
    throw new Error(
      `${location} has unknown or missing fields: missing ${missing.join(", ") || "none"}; ` +
        `unknown ${unknown.join(", ") || "none"}`,
    );
  }
}

/** Optional fields that only mean something as a pair: a served input and
 *  what the page must show for it. One without the other is a dead field. */
const pairedFields: ReadonlyArray<readonly [keyof HomeCase, keyof HomeCase]> = [
  ["stats", "expectStats"],
  ["contributions", "expectWaiting"],
];

const requestFailures: readonly HomeRequestFailure[] = [
  "never",
  "always",
  "after-first-answer",
];

const homeSurfaces: readonly HomeSurface[] = [
  "rows",
  "empty",
  "failure",
  "stale",
  "skeleton",
  "no-handle",
];

const pullRequestMores: readonly HomePullRequestMore[] = ["none", "reveal", "link"];

/**
 * The surface a case's OWN inputs entail. Derived here, so a case cannot claim
 * an expectation its inputs do not support, and so each rule is stated once.
 *
 * The order below mirrors the early returns in `HomePage`, and deliberately:
 * it is a second copy of that precedence, kept so a case that contradicts
 * itself fails loudly at load. If the page ever reorders its branches — a
 * failure taking the page ahead of the no-handle answer, say — this function
 * moves with it, and the mounted assertions are what catch the mismatch.
 */
function surfaceFor(c: HomeCase): HomeSurface {
  if (c.viewerUsername === "") return c.usernameChosen ? "no-handle" : "skeleton";
  if (c.requestFailure === "always") return "failure";
  if (c.requestFailure === "after-first-answer") return "stale";
  return c.transcripts.length === 0 ? "empty" : "rows";
}

/** A case's rows, most recently published first — the order the table lists
 *  them in. Derived from the fixture, never from the page's sort. */
function newestFirstTitles(rows: HomeTranscriptCase[]): string[] {
  return [...rows]
    .sort((a, b) => Date.parse(b.publishedAt) - Date.parse(a.publishedAt))
    .map((t) => t.title);
}

const surfaces: readonly HomeRouteSurface[] = ["home", "marketing", "explore"];

const requiredSortCaseNames = [
  "newest-first-among-parseable-timestamps",
  "an-unparseable-timestamp-sorts-last-instead-of-throwing",
  "two-unparseable-timestamps-keep-the-order-they-arrived-in",
] as const;

const sortCaseKeys = ["name", "given", "expectOrder"];

const requiredViewerChangeCaseNames = [
  "a-new-handle-does-not-inherit-the-previous-handle-failure",
] as const;

const viewerChangeCaseKeys = ["name", "firstViewer", "secondViewer"];
const sortRowKeys = ["id", "publishedAt"];

export function loadHomePageFixtures(): HomePageFixtures {
  const fixturePath = resolve(process.cwd(), "src/testdata/home-page.yaml");
  const parsed: unknown = parse(readFileSync(fixturePath, "utf8"), { strict: true });
  if (parsed == null || typeof parsed !== "object" || Array.isArray(parsed)) {
    throw new Error("home-page fixture root must be an object");
  }
  assertExactKeys(
    parsed,
    ["routeCases", "navCases", "accountMenuCases", "homeCases", "sortCases", "viewerChangeCases"],
    "fixture root",
  );
  const fixtures = parsed as ParsedHomePageFixtures;

  assertNamesMatch(
    fixtures.routeCases.map((c) => c.name),
    requiredRouteCaseNames,
    "home-page routeCases",
  );
  for (const c of fixtures.routeCases) {
    assertExactKeys(c, routeCaseKeys, `route case ${c.name}`);
    if (!surfaces.includes(c.expectSurface)) {
      throw new Error(
        `route case ${c.name}: ${c.expectSurface} is not a surface. The closed set is ` +
          `${surfaces.join(", ")}.`,
      );
    }
    // The rule the routes exist to express: none of these routes has a
    // signed-out view (a public transcript is the app's one). Each sends a
    // visitor without a session to the marketing site's log-in popup, `/login`
    // included; a signed-in visitor gets the page itself.
    // A case claiming otherwise would invert the boundary rather than test it.
    const want: HomeRouteSurface =
      c.viewerUsername === null ? "marketing" : c.path === "/" ? "home" : "explore";
    if (c.expectSurface !== want) {
      throw new Error(
        `route case ${c.name}: expectSurface is ${c.expectSurface} for path ${c.path} viewed by ` +
          `${c.viewerUsername ?? "an anonymous visitor"}. Each of these pages sends an anonymous visitor to ` +
          `the marketing site; "/" is home to a signed-in visitor and "/discover" is discovery; ` +
          `fix the expectation rather than the rule.`,
      );
    }
  }
  // Both answers at `/` must be present, or the corpus proves only one branch
  // and a page that ignored the session entirely would still pass. `/discover`
  // must be visited both ways too: a page other than the root must send an
  // anonymous visitor away just the same.
  for (const path of ["/", "/discover?view=transcripts"]) {
    const atPath = fixtures.routeCases.filter((c) => c.path === path);
    if (!atPath.some((c) => c.viewerUsername === null) || !atPath.some((c) => c.viewerUsername !== null)) {
      throw new Error(
        `home-page routeCases: "${path}" must be exercised BOTH signed in and signed out. A ` +
          `corpus that visits it one way cannot tell a session-aware route from one that always ` +
          `renders the same surface.`,
      );
    }
  }

  assertNamesMatch(
    fixtures.navCases.map((c) => c.name),
    requiredNavCaseNames,
    "home-page navCases",
  );
  for (const c of fixtures.navCases) {
    assertExactKeys(c, navCaseKeys, `nav case ${c.name}`);
    if (c.expectActiveLabel !== null && !c.expectLabels.includes(c.expectActiveLabel)) {
      throw new Error(
        `nav case ${c.name}: the active entry ${c.expectActiveLabel} is not among the entries the ` +
          `case expects (${c.expectLabels.join(", ")})`,
      );
    }
    // The sidebar belongs to somebody who is signed in. A signed-out visitor
    // gets the public bar on the privacy notice, the one page served to them,
    // and no chrome anywhere else. A signed-out case listing an entry would
    // assert the opposite of the rule the sidebar exists to express.
    if (!["sections", "public", "none"].includes(c.expectNav)) {
      throw new Error(`nav case ${c.name}: ${c.expectNav} is not a navigation the chrome draws`);
    }
    if ((c.expectNav === "sections") !== c.isLoggedIn) {
      throw new Error(`nav case ${c.name}: the sidebar is drawn exactly for somebody signed in`);
    }
    if ((c.expectNav === "public") !== (!c.isLoggedIn && c.pathname === "/privacy")) {
      throw new Error(`nav case ${c.name}: the public bar is drawn only on the privacy notice, signed out`);
    }
    // The sidebar is the same on every page, a settings page included: it has
    // no way back of its own.
    if (c.expectBackHref !== null) {
      throw new Error(`nav case ${c.name}: the sidebar has no way back; a settings page keeps its own`);
    }
    if (!c.isLoggedIn && c.expectLabels.length > 0) {
      throw new Error(
        `nav case ${c.name}: a signed-out visitor is offered no nav entries, got ` +
          `${c.expectLabels.join(", ")}`,
      );
    }
    // Hidden surfaces stay hidden: they keep their routes, never an entry.
    for (const hidden of ["explore", "publish", "profile"]) {
      if (c.expectLabels.includes(hidden)) {
        throw new Error(
          `nav case ${c.name}: ${hidden} is not a nav entry; it is reached by its address ` +
            `(or, for profile, from the account menu)`,
        );
      }
    }
  }
  // Both answers at "/" must be present, or the corpus could not tell a
  // session-aware nav from a fixed one.
  const rootNavCases = fixtures.navCases.filter((c) => c.pathname === "/");
  if (!rootNavCases.some((c) => c.isLoggedIn) || !rootNavCases.some((c) => !c.isLoggedIn)) {
    throw new Error(
      `home-page navCases: "/" must be exercised BOTH signed in and signed out`,
    );
  }
  // A settings page must be exercised, or a sidebar that went back to taking
  // over a settings page would pass; and every chrome answer must appear.
  if (!fixtures.navCases.some((c) => /\/settings(\?|$)/.test(c.pathname) && c.expectNav === "sections")) {
    throw new Error("home-page navCases must hold a collective settings page drawn with the sections");
  }
  for (const nav of ["sections", "public", "none"] as const) {
    if (!fixtures.navCases.some((c) => c.expectNav === nav)) {
      throw new Error(`home-page navCases must hold a case where the chrome draws ${nav}`);
    }
  }

  assertNamesMatch(
    fixtures.accountMenuCases.map((c) => c.name),
    requiredAccountMenuCaseNames,
    "home-page accountMenuCases",
  );
  for (const c of fixtures.accountMenuCases) {
    assertExactKeys(c, accountMenuCaseKeys, `account menu case ${c.name}`);
    if (!accountMenuEffects.includes(c.effect)) {
      throw new Error(
        `account menu case ${c.name}: ${c.effect} is not an effect (${accountMenuEffects.join(", ")})`,
      );
    }
    if ((c.effect === "navigate") !== (c.target !== null)) {
      throw new Error(`account menu case ${c.name}: a target belongs to a navigate effect only`);
    }
  }
  if (new Set(fixtures.accountMenuCases.map((c) => c.item)).size !== fixtures.accountMenuCases.length) {
    throw new Error("home-page accountMenuCases name each menu item once");
  }

  assertNamesMatch(
    fixtures.homeCases.map((c) => c.name),
    requiredHomeCaseNames,
    "home-page homeCases",
  );
  const loadedHomeCases: LoadedHomeCase[] = [];
  let sawPagedCase = false;
  let sawUnsortedInput = false;
  for (const c of fixtures.homeCases) {
    assertKeysWithin(c, homeCaseKeys, optionalHomeCaseKeys, `home case ${c.name}`);
    if (c.name === "canonical-provider-marks-use-received-harness-without-provider-facts" && c.expectProviderMarks === undefined) {
      throw new Error(`home case ${c.name}: the provider identity expectations are required`);
    }
    for (const t of c.transcripts) {
      assertKeysWithin(t, transcriptKeys, optionalTranscriptKeys, `home case ${c.name} transcript ${t.id}`);
      if (t.modelProvider !== undefined && (typeof t.modelProvider !== "string" || t.modelProvider.trim() === "")) {
        throw new Error(`home case ${c.name}: modelProvider must be a nonempty received value`);
      }
      // An EMPTY hash is the malformed row this corpus deliberately models: the
      // wire contract guarantees the column, so a row without it is a server
      // contract violation the page must report rather than drop. Any other
      // shape is a typo in the fixture.
      if (t.projectHash !== "" && !/^[0-9a-f]{64}$/.test(t.projectHash)) {
        throw new Error(
          `home case ${c.name}: projectHash must be 64 lowercase hex chars, or empty to model a ` +
            `row that arrived without a project identity; got ${t.projectHash}`,
        );
      }
      if (Number.isNaN(Date.parse(t.publishedAt))) {
        throw new Error(
          `home case ${c.name}: transcript ${t.id} has an unparseable publishedAt ` +
            `${t.publishedAt}; the recent-first order is meaningless without a real timestamp`,
        );
      }
      if (t.pullRequests !== undefined) {
        assertExactKeys(t.pullRequests, ["count", "recent"], `home case ${c.name} ${t.id} pullRequests`);
        // The contract carries at most three references, and never more than
        // it counts.
        if (t.pullRequests.recent.length > 3 || t.pullRequests.recent.length > t.pullRequests.count) {
          throw new Error(
            `home case ${c.name}: ${t.id} carries ${t.pullRequests.recent.length} pull request ` +
              `references for a count of ${t.pullRequests.count}; a row carries at most three, and ` +
              `never more than it counts`,
          );
        }
        for (const ref of t.pullRequests.recent) {
          assertExactKeys(ref, ["repo", "number"], `home case ${c.name} ${t.id} pull request`);
          if (!/^[^/\s]+\/[^/\s]+$/.test(ref.repo)) {
            throw new Error(`home case ${c.name}: pull request repo ${ref.repo} must read owner/name`);
          }
        }
      }
    }

    const ids = c.transcripts.map((t) => t.id);
    if (new Set(ids).size !== ids.length) {
      throw new Error(`home case ${c.name}: transcript ids must be unique`);
    }
    const titles = c.transcripts.map((t) => t.title);
    if (c.expectProviderMarks !== undefined) {
      assertNamesMatch(c.expectProviderMarks.map((m) => m.title), titles, `home case ${c.name} provider marks`);
      for (const mark of c.expectProviderMarks) {
        assertExactKeys(mark, ["title", "brand", "name"], `home case ${c.name} provider mark`);
        const received = c.transcripts.find((t) => t.title === mark.title)?.modelProvider;
        if (!received || typeof mark.name !== "string" || !mark.name ||
            (mark.brand !== null && (typeof mark.brand !== "string" || !mark.brand))) {
          throw new Error(`home case ${c.name}: each provider mark must state a received input and complete expected identity`);
        }
        // The name beside the mark is the one the design system gives the harness
        // the row arrived with; a value outside the contract keeps its own words.
        const named = isHarness(received) ? providerDisplayName(received) : received;
        if (mark.name !== named) {
          throw new Error(`home case ${c.name}: ${mark.title} arrived as ${received}, so its agent cell names ${named}; got ${mark.name}`);
        }
      }
    }
    if (new Set(titles).size !== titles.length) {
      throw new Error(
        `home case ${c.name}: transcript titles must be unique, or an assertion on the rendered ` +
          `titles cannot tell one row from another`,
      );
    }

    if (!requestFailures.includes(c.requestFailure)) {
      throw new Error(
        `home case ${c.name}: ${c.requestFailure} is not a request behaviour. The closed set is ` +
          `${requestFailures.join(", ")}.`,
      );
    }
    if (!homeSurfaces.includes(c.expectHomeSurface)) {
      throw new Error(
        `home case ${c.name}: ${c.expectHomeSurface} is not a home surface. The closed set is ` +
          `${homeSurfaces.join(", ")}.`,
      );
    }
    // The distinction this corpus exists to hold: an answered request with no
    // rows is the empty library; a request that FAILED is not, and a page that
    // conflated them would tell somebody with a full shelf that it is bare.
    // A refresh that fails after rows arrived is a third answer again: the rows
    // stay, and only a notice above them changes.
    const entailed = surfaceFor(c);
    if (c.expectHomeSurface !== entailed) {
      throw new Error(
        `home case ${c.name}: expectHomeSurface is ${c.expectHomeSurface}, but the case's own ` +
          `inputs entail ${entailed}. Fix the expectation rather than the rule.`,
      );
    }
    // A request that never answers cannot also deliver rows, and a refresh has
    // nothing to keep unless rows arrived first.
    if (c.requestFailure === "always" && c.transcripts.length > 0) {
      throw new Error(
        `home case ${c.name}: a request that always fails cannot also deliver rows`,
      );
    }
    if (c.requestFailure === "after-first-answer" && c.transcripts.length === 0) {
      throw new Error(
        `home case ${c.name}: a failed REFRESH is only distinguishable from a failed first ` +
          `request when rows arrived first; supply at least one transcript`,
      );
    }
    if (c.viewerUsername === "" && c.transcripts.length > 0) {
      throw new Error(
        `home case ${c.name}: no request is issued without a handle, so the case cannot supply ` +
          `rows for one`,
      );
    }
    // A surface that renders no list cannot be asserted against row
    // expectations, so carrying them would leave dead fields nothing checks.
    const listless = c.expectHomeSurface !== "rows" && c.expectHomeSurface !== "stale";
    const optionalPresent = optionalHomeCaseKeys.filter((k) => k in c);
    if (
      listless &&
      (c.expectRowTitles.length > 0 || c.expectProjectLinks.length > 0 || optionalPresent.length > 0)
    ) {
      throw new Error(
        `home case ${c.name}: the ${c.expectHomeSurface} surface renders no table, so its row and ` +
          `feature expectations would never be read; leave them empty or absent`,
      );
    }
    for (const [input, expectation] of pairedFields) {
      if ((input in c) !== (expectation in c)) {
        throw new Error(
          `home case ${c.name}: ${String(input)} and ${String(expectation)} come as a pair; one ` +
            `without the other is a served input nothing checks, or an expectation nothing serves`,
        );
      }
    }

    // The table lists the case's OWN rows newest first, truncated to the length
    // the case declares. Derived from the fixture, so it stays a statement about
    // the data rather than a copy of the page's sort.
    const newest = newestFirstTitles(c.transcripts);
    const wantFirst = newest.slice(0, c.expectRowTitles.length);
    if (c.pages === undefined && JSON.stringify(c.expectRowTitles) !== JSON.stringify(wantFirst)) {
      throw new Error(
        `home case ${c.name}: expectRowTitles is ${c.expectRowTitles.join(", ")} but the case's ` +
          `own rows, most recent first, are ${wantFirst.join(", ")}`,
      );
    }
    // Every declared page must list the rows the fixture's own order serves at
    // that page and size. The pages are the case's own data sliced the way the
    // server slices it, never a copy of the page's arithmetic.
    const pages = c.pages ?? [];
    if (pages.length > 0) {
      sawPagedCase = true;
      for (const declared of pages) {
        const pageKeys = Object.keys(declared);
        const allowedPageKeys = ["page", "perPage", "expectRowTitles", "toggleColumn", "expectContinuationRows"];
        if (
          ["page", "perPage", "expectRowTitles"].some((key) => !pageKeys.includes(key)) ||
          pageKeys.some((key) => !allowedPageKeys.includes(key))
        ) {
          throw new Error(`home case ${c.name} page has unknown or missing fields: ${pageKeys.join(", ")}`);
        }
        if (
          declared.toggleColumn !== undefined &&
          !ALL_VILLAGE_COLUMNS.some((column) => column.label === declared.toggleColumn)
        ) {
          throw new Error(`home case ${c.name}: no column named ${declared.toggleColumn}`);
        }
        if (
          declared.expectContinuationRows !== undefined &&
          typeof declared.expectContinuationRows !== "boolean"
        ) {
          throw new Error(`home case ${c.name}: a page's expectContinuationRows must be a boolean`);
        }
        if (declared.expectContinuationRows === true && (c.groupBy === undefined || c.groupBy === "none")) {
          throw new Error(`home case ${c.name}: a continuation row needs a grouping other than none`);
        }
        if (!Number.isSafeInteger(declared.page) || declared.page < 1) {
          throw new Error(`home case ${c.name}: a page must be one-based, got ${declared.page}`);
        }
        if (![25, 50, 100].includes(declared.perPage)) {
          throw new Error(
            `home case ${c.name}: perPage ${declared.perPage} is not a schema PageSize member`,
          );
        }
        const served = newest
          .slice((declared.page - 1) * declared.perPage, declared.page * declared.perPage);
        if (JSON.stringify(declared.expectRowTitles) !== JSON.stringify(served)) {
          throw new Error(
            `home case ${c.name}: page ${declared.page} at ${declared.perPage}/page lists ` +
              `${served.join(", ") || "nothing"}, not ${declared.expectRowTitles.join(", ") || "nothing"}`,
          );
        }
      }
      if (c.clampFrom === undefined) {
        const first = c.startPage ?? 1;
        const declaredPages = pages.map((p) => p.page);
        if (JSON.stringify(declaredPages) !== JSON.stringify(declaredPages.map((_, i) => i + first))) {
          throw new Error(
            `home case ${c.name}: pages must be pressed in order from page ${first}; got ` +
              `${declaredPages.join(", ")}`,
          );
        }
      } else {
        const perPage = pages[0].perPage;
        const last = Math.max(1, Math.ceil(c.transcripts.length / perPage));
        if (c.clampFrom <= last) {
          throw new Error(
            `home case ${c.name}: clampFrom ${c.clampFrom} is not past the last page ${last}, so the ` +
              `clamp could not happen`,
          );
        }
        if (pages.length !== 1 || pages[0].page !== last) {
          throw new Error(
            `home case ${c.name}: a clamping cold URL settles on the last page ${last} and no other; ` +
              `declare that one page`,
          );
        }
      }
      const settled =
        c.clampFrom !== undefined
          ? pages[pages.length - 1]
          : c.returnToPage !== undefined
            ? pages.find((entry) => entry.page === c.returnToPage)
            : pages[0];
      if (settled === undefined) {
        throw new Error(`home case ${c.name}: returnToPage ${c.returnToPage} is not a declared page`);
      }
      if (JSON.stringify(c.expectRowTitles) !== JSON.stringify(settled.expectRowTitles)) {
        throw new Error(
          `home case ${c.name}: expectRowTitles must name the rows the settled page lists ` +
            `(${settled.expectRowTitles.join(", ") || "nothing"})`,
        );
      }
      if (c.clampFrom === undefined && c.startPage !== undefined && c.startPage !== pages[0].page) {
        throw new Error(
          `home case ${c.name}: startPage ${c.startPage} is not the first declared page ${pages[0].page}`,
        );
      }
    } else if (c.expectHomeSurface === "rows" && c.expectRowTitles.length > 0) {
      // A single-page case must fit its shown rows on one default page.
      if (c.expectRowTitles.length > 25) {
        throw new Error(
          `home case ${c.name}: lists ${c.expectRowTitles.length} rows on one default page; declare ` +
            `pages so the numbered pager is exercised`,
        );
      }
    }
    if (c.clampFrom !== undefined && c.pages === undefined) {
      throw new Error(`home case ${c.name}: a clamping cold URL must declare the page it settles on`);
    }
    if (c.startPage !== undefined && (!Number.isSafeInteger(c.startPage) || c.startPage < 1)) {
      throw new Error(`home case ${c.name}: startPage must be one-based, got ${c.startPage}`);
    }
    if (c.returnToPage !== undefined) {
      if (c.pages === undefined || !c.pages.some((entry) => entry.page === c.returnToPage)) {
        throw new Error(`home case ${c.name}: returnToPage must name a declared page`);
      }
      if (c.returnToPage === c.pages[c.pages.length - 1].page) {
        throw new Error(`home case ${c.name}: returnToPage must be earlier than the page pressed to`);
      }
    }
    if (c.expectContinuationRows !== undefined && typeof c.expectContinuationRows !== "boolean") {
      throw new Error(`home case ${c.name}: expectContinuationRows must be a boolean`);
    }
    if (c.groupBy !== undefined && !["project", "collective", "agent", "none"].includes(c.groupBy)) {
      throw new Error(`home case ${c.name}: ${c.groupBy} is not a grouping`);
    }
    if (c.expectContinuationRows === true && (c.groupBy === undefined || c.groupBy === "none")) {
      throw new Error(`home case ${c.name}: a continuation row needs a grouping other than none`);
    }
    for (const change of c.pageSizeChanges ?? []) {
      assertExactKeys(change, ["to", "expectRowTitles"], `home case ${c.name} pageSizeChange`);
      if (![25, 50, 100].includes(change.to)) {
        throw new Error(`home case ${c.name}: a page-size change to ${change.to} is not a schema PageSize member`);
      }
      const served = newest.slice(0, change.to);
      if (JSON.stringify(change.expectRowTitles) !== JSON.stringify(served)) {
        throw new Error(
          `home case ${c.name}: the first page at ${change.to}/page lists ` +
            `${served.join(", ") || "nothing"}, not ${change.expectRowTitles.join(", ") || "nothing"}`,
        );
      }
    }
    const givenOrder = c.transcripts.map((t) => t.title);
    if (c.transcripts.length > 1 && JSON.stringify(givenOrder) !== JSON.stringify(newest)) {
      sawUnsortedInput = true;
    }

    // Where each named row's project links: under the viewer's own profile,
    // percent-encoded, keyed on the hash; or nowhere, for a row with no hash.
    for (const link of c.expectProjectLinks) {
      assertExactKeys(link, ["title", "href"], `home case ${c.name} project link`);
      const row = c.transcripts.find((t) => t.title === link.title);
      if (row === undefined) {
        throw new Error(`home case ${c.name}: project link names ${link.title}, which is not a row`);
      }
      const want =
        row.projectHash === ""
          ? null
          : `/users/${encodeURIComponent(c.viewerUsername)}/projects/${row.projectHash}`;
      if (link.href !== want) {
        throw new Error(
          `home case ${c.name}: ${link.title} must link its project to ${want ?? "nothing"}; got ` +
            `${link.href ?? "nothing"}`,
        );
      }
    }

    if (c.search !== undefined) {
      assertExactKeys(c.search, ["query", "expectRowTitles"], `home case ${c.name} search`);
      // What the mock server matches: the query anywhere in the title, ignoring
      // case, as the list handler's ILIKE does.
      const q = c.search.query.toLowerCase();
      const want = newestFirstTitles(c.transcripts.filter((t) => t.title.toLowerCase().includes(q)));
      if (JSON.stringify(c.search.expectRowTitles) !== JSON.stringify(want)) {
        throw new Error(
          `home case ${c.name}: searching "${c.search.query}" lists ${want.join(", ") || "nothing"}; ` +
            `got ${c.search.expectRowTitles.join(", ") || "nothing"}`,
        );
      }
    }

    for (const cell of c.expectPullRequestCells ?? []) {
      assertExactKeys(cell, ["title", "shown", "more"], `home case ${c.name} pull request cell`);
      const row = c.transcripts.find((t) => t.title === cell.title);
      if (row === undefined) {
        throw new Error(`home case ${c.name}: pull request cell names ${cell.title}, which is not a row`);
      }
      if (!pullRequestMores.includes(cell.more)) {
        throw new Error(`home case ${c.name}: ${cell.more} is not one of ${pullRequestMores.join(", ")}`);
      }
      const count = row.pullRequests?.count ?? 0;
      const carried = row.pullRequests?.recent ?? [];
      // Which `+N` a row's summary entails: none when everything it counts is
      // shown, an in-place reveal when it carries every reference, and a link
      // to the transcript page when it counts more than it carries.
      const shownCount = cell.shown.length;
      const entailedMore: HomePullRequestMore =
        count <= shownCount ? "none" : count <= carried.length ? "reveal" : "link";
      if (cell.more !== entailedMore) {
        throw new Error(
          `home case ${c.name}: ${cell.title} counts ${count} pull requests, carries ` +
            `${carried.length} and shows ${shownCount}, which entails ${entailedMore}; got ${cell.more}`,
        );
      }
      const wantShown = carried.slice(0, shownCount).map((ref) => `#${ref.number}`);
      if (JSON.stringify(cell.shown) !== JSON.stringify(wantShown)) {
        throw new Error(
          `home case ${c.name}: ${cell.title} shows its newest references first: ` +
            `${wantShown.join(", ")}; got ${cell.shown.join(", ")}`,
        );
      }
    }

    for (const cell of c.expectSharedWithCells ?? []) {
      assertExactKeys(cell, ["title", "text"], `home case ${c.name} shared with cell`);
      const row = c.transcripts.find((t) => t.title === cell.title);
      if (row === undefined) {
        throw new Error(`home case ${c.name}: shared with cell names ${cell.title}, which is not a row`);
      }
      if (cell.text.length === 0 || cell.text.some((label) => typeof label !== "string" || label === "")) {
        throw new Error(`home case ${c.name}: audience expectations must name the visible labels`);
      }
    }

    if (c.collectives !== undefined) {
      for (const collective of c.collectives) {
        assertExactKeys(collective, ["id", "name", "role", "members"], `home case ${c.name} collective`);
      }
    }
    if (c.contributions !== undefined) {
      for (const contribution of c.contributions) {
        assertExactKeys(contribution, ["id", "name", "pending"], `home case ${c.name} contribution`);
      }
      const waiting = c.contributions.filter((x) => x.pending > 0).map((x) => x.name);
      if (JSON.stringify(c.expectWaiting) !== JSON.stringify(waiting)) {
        throw new Error(
          `home case ${c.name}: the waiting section names the collectives holding something ` +
            `(${waiting.join(", ") || "none"}); got ${(c.expectWaiting ?? []).join(", ") || "none"}`,
        );
      }
    }
    if (c.stats !== undefined) {
      assertExactKeys(
        c.stats,
        ["transcripts", "turns", "durationMs", "tokens", "pullRequests"],
        `home case ${c.name} stats`,
      );
    }

    const malformedCount = c.transcripts.filter((t) => t.projectHash === "").length;
    loadedHomeCases.push({ ...c, malformedCount });
  }

  // A page that dropped the anomaly notice, or silently folded an identity-less
  // row into a synthetic project, would pass a corpus in which every row is
  // well formed.
  if (!loadedHomeCases.some((c) => c.malformedCount > 0)) {
    throw new Error(
      `home-page homeCases: at least one case must supply a row with NO project identity. Without ` +
        `one, a page that dropped the anomaly notice, or grouped the row under a made-up project, ` +
        `would still pass.`,
    );
  }
  if (!sawPagedCase) {
    throw new Error(
      `home-page homeCases: at least one case must press through MORE THAN ONE numbered page. ` +
        `Without one, a page that asked for everything at once, or never offered a pager, would ` +
        `still pass.`,
    );
  }
  if (!loadedHomeCases.some((c) => c.clampFrom !== undefined)) {
    throw new Error(
      `home-page homeCases: at least one case must open a cold URL past the last page, or a client ` +
        `that rendered the empty page instead of clamping would still pass.`,
    );
  }
  // Each answer the page can give needs at least one case, or a page that
  // collapsed two of them together would still pass. The reasons differ, so
  // they are named one at a time rather than counted.
  const requiredSurfaces: ReadonlyArray<readonly [HomeSurface, string]> = [
    [
      "failure",
      `a page that rendered a failed request as the teaching empty state would still pass, and ` +
        `would tell a person with a full library that it is empty`,
    ],
    [
      "stale",
      `a page that replaced the rows it already holds with an error panel, because a LATER ` +
        `request failed, would still pass`,
    ],
    [
      "skeleton",
      `a page that issued a blank owner filter while the handle is still being chosen would still ` +
        `pass, and the list handler drops that filter, so the whole commons would arrive under a ` +
        `heading that says "your"`,
    ],
    [
      "no-handle",
      `a page that shimmered forever for an account whose chosen handle is blank would still pass`,
    ],
  ];
  for (const [surface, why] of requiredSurfaces) {
    if (!loadedHomeCases.some((c) => c.expectHomeSurface === surface)) {
      throw new Error(
        `home-page homeCases: at least one case must land on the ${surface} surface. Without one, ` +
          `${why}.`,
      );
    }
  }
  if (!sawUnsortedInput) {
    throw new Error(
      `home-page homeCases: at least one case must supply its transcripts in an order that is ` +
        `NOT already most-recent-first. Without one, a page that never sorted would still pass.`,
    );
  }
  // Each answer the new parts of the page can give needs a case too.
  const cells = loadedHomeCases.flatMap((c) => c.expectPullRequestCells ?? []);
  for (const more of pullRequestMores) {
    if (!cells.some((cell) => cell.more === more)) {
      throw new Error(`home-page homeCases: no pull request cell ends in ${more}`);
    }
  }
  if (!cells.some((cell) => cell.shown.length === 0) || !cells.some((cell) => cell.shown.length === 1)) {
    throw new Error("home-page homeCases: the pull request column needs a row with none and a row with one");
  }
  const searches = loadedHomeCases.flatMap((c) => (c.search ? [c.search] : []));
  if (!searches.some((q) => q.expectRowTitles.length > 0) || !searches.some((q) => q.expectRowTitles.length === 0)) {
    throw new Error("home-page homeCases: search needs a case that matches rows and one that matches none");
  }
  const waitingCases = loadedHomeCases.filter((c) => c.expectWaiting !== undefined);
  if (
    !waitingCases.some((c) => c.expectWaiting!.length > 0) ||
    !waitingCases.some((c) => c.expectWaiting!.length === 0)
  ) {
    throw new Error("home-page homeCases: the waiting section needs a case with something waiting and one with nothing");
  }
  if (!loadedHomeCases.some((c) => c.expectStats !== undefined)) {
    throw new Error("home-page homeCases: no case states the stats line");
  }

  assertNamesMatch(
    fixtures.sortCases.map((c) => c.name),
    requiredSortCaseNames,
    "home-page sortCases",
  );
  let sawUnparseable = false;
  for (const c of fixtures.sortCases) {
    assertExactKeys(c, sortCaseKeys, `sort case ${c.name}`);
    for (const row of c.given) {
      assertExactKeys(row, sortRowKeys, `sort case ${c.name} row ${row.id}`);
      if (Number.isNaN(Date.parse(row.publishedAt))) sawUnparseable = true;
    }
    const ids = c.given.map((r) => r.id);
    if (new Set(ids).size !== ids.length) {
      throw new Error(`sort case ${c.name}: row ids must be unique`);
    }
    if (JSON.stringify([...ids].sort()) !== JSON.stringify([...c.expectOrder].sort())) {
      throw new Error(
        `sort case ${c.name}: expectOrder must be a permutation of the rows the case supplies; ` +
          `got ${c.expectOrder.join(", ")} for rows ${ids.join(", ")}`,
      );
    }
  }
  // The mounted corpus cannot carry a bad timestamp, so if this group loses its
  // unparseable rows the branch that keeps one from throwing goes uncovered and
  // nothing says so.
  if (!sawUnparseable) {
    throw new Error(
      `home-page sortCases: at least one case must supply a timestamp that does NOT parse. It is ` +
        `the only place the sort's bad-value handling can be reached.`,
    );
  }

  assertNamesMatch(
    fixtures.viewerChangeCases.map((c) => c.name),
    requiredViewerChangeCaseNames,
    "home-page viewerChangeCases",
  );
  for (const c of fixtures.viewerChangeCases) {
    assertExactKeys(c, viewerChangeCaseKeys, `viewer change case ${c.name}`);
    if (c.firstViewer === c.secondViewer) {
      throw new Error(
        `viewer change case ${c.name}: the two handles must differ, or the case cannot tell a ` +
          `memory keyed on its owner from one that is not`,
      );
    }
    if (c.firstViewer === "" || c.secondViewer === "") {
      throw new Error(
        `viewer change case ${c.name}: both handles must be real; a blank one is answered by the ` +
          `no-handle surface instead and never reaches the list request`,
      );
    }
  }

  return { ...fixtures, homeCases: loadedHomeCases };
}
