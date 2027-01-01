import { readFileSync } from "node:fs";
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { parse } from "yaml";
import { VillageCollectiveDataAccess, VillageContributableView } from "@peasant-labs/schema";
import type { Group } from "@/lib/types";
import { AuthProvider } from "@/providers/AuthProvider";
import { makeUser } from "@/test/mountedGroupRoute";
import GroupContributePage from "@/app/collectives/[id]/contribute/page";
import { profileOwner } from "@/test/publicOwnerFixture";
import { GROUP_ID, projectHashOf, transcriptIdOf, transcriptOf } from "@/lib/contribute/testTokens";
import { PrivateApproval } from "@/lib/contribute/chunkedSubmit";
import { ContributePageTestId, ContributionReceiptTestId, ContributeRowTestId } from "@/components/contribute/contributeTestId";
import { ContributeLabel, contributeLabel, deselectUnlistedLabel } from "@/components/contribute/contributeLabel";
import { ConfirmContributeLabel, confirmLabel, consentLabel } from "@/components/transcript/confirmContributeLabel";
import { PublicReadNotice } from "@/components/collective/publicReadNotice";
import { ConfirmContributeTestId } from "@/components/transcript/confirmContributeTestId";
import { ChildSessionDisclosureTestId } from "@/components/transcript/childSessionDisclosureTestId";
import { testdataPath } from "@/test/testdataPath";
import { RequestFailureLabel } from "@/components/requestFailureLabel";

interface SessionToken {
  id: string;
  project: string;
  branch?: string;
  visibility?: string;
  title?: string | null;
  already_shared?: boolean;
  /** The stored row is outside the contract: its project hash is too short. */
  malformed?: boolean;
}

/** A project hash no contract row can carry: the contract wants 64 hex characters. */
const MALFORMED_HASH = "abc";

interface FamilyToken {
  root: SessionToken;
  helpers?: SessionToken[];
}

interface ProjectToken {
  project: string;
  matching: number;
  selectable: number;
  /** The project summary is outside the contract: its hash is too short. */
  malformed?: boolean;
}

type SnapshotToken = string[] | { status: number; code: string };

/** The fixture's word for a selection write that never answers until the run is stopped. */
const SUBMIT_HOLD = "hold";

type SubmitAnswer =
  | typeof SUBMIT_HOLD
  | { shared: Record<string, string>; already?: string[] }
  | { status: number; code?: string; details?: { code: string; id?: string }[] };

interface PageCase {
  name: string;
  /** The collective's read policy; members_only when absent. */
  data_access?: VillageCollectiveDataAccess;
  projects: ProjectToken[];
  searches?: Record<string, ProjectToken[]>;
  families?: Record<string, FamilyToken[]>;
  snapshot?: Record<string, SnapshotToken>;
  picker_failures?: number[];
  submit_answers?: SubmitAnswer[];
  expect: Record<string, unknown>;
}

const fixtures = parse(readFileSync(testdataPath("paged-contribute-page.yaml"), "utf8")) as {
  cases: PageCase[];
};

const REQUIRED_CASES = [
  "sections-state-their-counts-before-any-session-loads",
  "opening-a-section-reads-only-that-project",
  "a-submitted-private-session-says-so-and-links-to-it",
  "select-all-takes-the-snapshot-and-submits-it",
  "a-snapshot-over-the-size-limit-asks-to-narrow",
  "a-busy-snapshot-asks-to-retry",
  "a-private-selection-opens-the-consent-dialog",
  "a-mixed-selection-marks-what-is-private-now",
  "a-helper-in-another-project-is-submitted-under-its-own-project",
  "a-single-helper-can-be-contributed-alone",
  "a-selection-outside-the-search-stays-and-is-named",
  "a-search-without-matches-says-so",
  "the-project-list-failing-offers-a-retry",
  "nothing-to-contribute-says-so",
  "the-receipt-counts-every-bucket-and-a-retry-sends-the-failures",
  "stopping-a-run-leaves-the-rest-unattempted",
  "a-session-that-turned-private-is-asked-about-again",
  "rows-outside-the-contract-are-left-out-and-named",
  "a-public-collective-says-anyone-can-read-before-a-submission",
];

{
  const names = fixtures.cases.map((c) => c.name);
  const missing = REQUIRED_CASES.filter((name) => !names.includes(name));
  if (missing.length > 0) throw new Error(`paged-contribute-page fixture is missing case(s): ${missing.join(", ")}`);
  const unexpected = names.filter((name) => !REQUIRED_CASES.includes(name));
  if (unexpected.length > 0) throw new Error(`paged-contribute-page fixture has case(s) no test reads: ${unexpected.join(", ")}`);
}

function caseNamed(name: string): PageCase {
  return fixtures.cases.find((c) => c.name === name)!;
}

function sessionOf(token: SessionToken): Record<string, unknown> {
  return {
    ...transcriptOf({
      id: token.id,
      project: token.project,
      visibility: token.visibility ?? "public",
      already_shared: token.already_shared,
      title: token.title,
    }),
    git_branch: token.branch ?? "main",
    ...(token.malformed ? { project_hash: MALFORMED_HASH } : {}),
  };
}

function summaryOf(token: ProjectToken) {
  return {
    project_hash: token.malformed ? MALFORMED_HASH : projectHashOf(token.project),
    project_display_name: `project ${token.project.replace(/^p/, "").toLowerCase()}`,
    project_name_source: "remote",
    matching_count: token.matching,
    selectable_count: token.selectable,
  };
}

function makeGroup(id: string, dataAccess: VillageCollectiveDataAccess = VillageCollectiveDataAccess.MembersOnly): Group {
  return {
    id,
    name: "paged collective",
    description: null,
    linked_github_org: null,
    display_members: true,
    transcript_deletion_policy: "user_choice",
    creator: profileOwner({ id: "someone-else", github_username: "collective-owner" }),
    created_at: "2026-01-01T00:00:00Z",
    updated_at: "2026-01-01T00:00:00Z",
    acceptance_mode: "open",
    data_access: dataAccess,
    role: "member",
    member_since: "2026-01-01T00:00:00Z",
  };
}

interface RecordedRequest {
  method: string;
  path: string;
  params: URLSearchParams;
  body: unknown;
}

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });

/**
 * Stubs `fetch` for the real mounted route with the library the case
 * describes: the project list (by search text), each project's paged read,
 * each project's snapshot, and the selection write. Every request is
 * recorded, so a test asserts what was asked for, not only how often.
 */
function installLibrary(testCase: PageCase): RecordedRequest[] {
  const requests: RecordedRequest[] = [];
  const sessions = new Map<string, SessionToken>();
  for (const families of Object.values(testCase.families ?? {})) {
    for (const family of families) for (const session of [family.root, ...(family.helpers ?? [])]) sessions.set(session.id, session);
  }
  const pickerFailures = [...(testCase.picker_failures ?? [])];
  const submitAnswers = [...(testCase.submit_answers ?? [])];
  const base = `/collectives/${GROUP_ID}`;

  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), "http://village.test");
      const method = (init?.method ?? "GET").toUpperCase();
      const body = typeof init?.body === "string" ? JSON.parse(init.body) : null;
      const path = url.pathname;
      const params = url.searchParams;
      requests.push({ method, path, params, body });

      if (path.endsWith("/auth/me")) return json(makeUser("viewer"));
      if (path.endsWith(`${base}/contributable/projects`)) {
        const failed = pickerFailures.shift();
        if (failed) return json({ error: "the project list could not be read" }, failed);
        const q = params.get("q");
        const projects = q ? (testCase.searches?.[q] ?? []) : testCase.projects;
        const matching = projects.reduce((sum, p) => sum + p.matching, 0);
        return json({
          has_more: false,
          matching_total: matching,
          selectable_total: projects.reduce((sum, p) => sum + p.selectable, 0),
          providers: matching > 0 ? [{ provider: "anthropic", count: matching }] : [],
          projects: projects.map(summaryOf),
        });
      }
      if (path.endsWith(`${base}/contributable`) && params.get("view") === VillageContributableView.Paged) {
        const token = Object.keys(testCase.families ?? {}).find((p) => projectHashOf(p) === params.get("project_hash"));
        const families = token ? testCase.families![token] : [];
        return json({
          group_id: GROUP_ID,
          has_more: false,
          items: families.map((family) => ({
            root: { transcript: sessionOf(family.root) },
            helpers: (family.helpers ?? []).map((helper) => ({ transcript: sessionOf(helper), matched: true })),
          })),
        });
      }
      if (path.endsWith(`${base}/contributable`) && params.get("view") === VillageContributableView.Snapshot) {
        const projectHash = params.get("project_hash")!;
        const token = Object.keys(testCase.snapshot ?? {}).find((p) => projectHashOf(p) === projectHash);
        const snapshot = token ? testCase.snapshot![token] : [];
        if (!Array.isArray(snapshot)) return json({ error: "refused", code: snapshot.code }, snapshot.status);
        const records = snapshot.map((id) => {
          const session = sessions.get(id)!;
          return {
            id: transcriptIdOf(id),
            title: session.title === undefined ? `session ${id.slice(1)}` : session.title,
            project_hash: session.malformed ? MALFORMED_HASH : projectHashOf(session.project),
            visibility: session.visibility ?? "public",
          };
        });
        return json({ group_id: GROUP_ID, project_hash: projectHash, count: records.length, records });
      }
      if (path.endsWith(base)) {
        return json({
          group: makeGroup(GROUP_ID, testCase.data_access),
          members: [{ user_id: "someone-else", role: "owner" }],
          transcripts: [],
          stats: {},
          models: [],
          contributors: [],
          can_read: true,
          your_role: "member",
        });
      }
      if (path.endsWith(`${base}/shares/selection`) && method === "POST") {
        const answer = submitAnswers.shift();
        if (answer === SUBMIT_HOLD) {
          return new Promise<Response>((_, reject) => {
            init?.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
          });
        }
        if (answer && "status" in answer) {
          return json(
            {
              error: "the selection was refused",
              ...(answer.code ? { code: answer.code } : {}),
              ...(answer.details
                ? { details: answer.details.map((d) => ({ code: d.code, ...(d.id ? { transcript_id: transcriptIdOf(d.id) } : {}) })) }
                : {}),
            },
            answer.status,
          );
        }
        const shared = answer
          ? Object.entries(answer.shared).map(([id, status]) => ({ transcript_id: transcriptIdOf(id), status }))
          : (body.transcript_ids as string[]).map((id) => ({ transcript_id: id, status: "approved" }));
        return json({
          project_hash: body.project_hash,
          shared,
          already_shared: (answer?.already ?? []).map(transcriptIdOf),
        });
      }
      throw new Error(`paged contribute fixture received an unexpected ${method} request to ${url.toString()}`);
    }),
  );
  return requests;
}

async function renderRoute() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  await act(async () => {
    render(
      <QueryClientProvider client={client}>
        <AuthProvider>
          <GroupContributePage params={Promise.resolve({ id: GROUP_ID })} />
        </AuthProvider>
      </QueryClientProvider>,
    );
  });
}

/** The visible sentence of an element whose text React splits across nodes. */
const textOf = (element: HTMLElement) => element.textContent!.replace(/\s+/g, " ").trim();
const tallyText = () => textOf(screen.getByTestId(ContributePageTestId.SelectionTally.wire));
/** The live line that says how the last run ended: present and empty before one does. */
const runOutcome = () => {
  const outcome = screen.getByTestId(ContributePageTestId.RunOutcome.wire);
  expect(outcome).toHaveAttribute("role", "status");
  return outcome;
};
const section = (project: string) => screen.getByTestId(ContributeRowTestId.project(projectHashOf(project)));
const sessionRow = (id: string) => screen.getByTestId(ContributeRowTestId.session(transcriptIdOf(id)));
const checkboxOf = (row: HTMLElement) => row.querySelector<HTMLInputElement>('input[type="checkbox"]')!;
const pagedReads = (requests: RecordedRequest[]) => requests.filter((r) => r.params.get("view") === VillageContributableView.Paged);
const shareBodies = (requests: RecordedRequest[]) =>
  requests
    .filter((r) => r.path.endsWith("/shares/selection"))
    .map((r) => r.body as { project_hash: string; transcript_ids: string[]; private_approvals: string[] });
/** The receipt's count line, one bucket per item. */
const receiptText = () =>
  within(within(screen.getByTestId(ContributionReceiptTestId.Root.wire)).getByRole("list", { name: ContributeLabel.Receipt.wire }))
    .getAllByRole("button")
    .map(textOf)
    .join(", ");
async function openBucket(testId: string): Promise<HTMLElement> {
  const bucket = screen.getByTestId(testId);
  act(() => {
    fireEvent.click(within(bucket).getByRole("button"));
  });
  return within(bucket).getByRole("list");
}
function expectRequest(body: { project_hash: string; transcript_ids: string[]; private_approvals: string[] }, expected: { project: string; ids: string[]; private_approvals?: string[] }) {
  expect(body.project_hash).toBe(projectHashOf(expected.project));
  expect(body.transcript_ids).toEqual(expected.ids.map(transcriptIdOf).sort());
  expect(body.private_approvals).toEqual((expected.private_approvals ?? []).map(transcriptIdOf));
}

async function openSection(project: string) {
  await waitFor(() => expect(section(project)).toBeInTheDocument());
  const toggle = within(section(project)).getByRole("button", { name: `project ${project.slice(1).toLowerCase()}` });
  act(() => {
    fireEvent.click(toggle);
  });
}

async function selectAll(project: string) {
  await waitFor(() => expect(section(project)).toBeInTheDocument());
  await act(async () => {
    fireEvent.click(within(section(project)).getByRole("button", { name: /^select all \d+ selectable transcripts/ }));
  });
}

async function search(text: string) {
  act(() => {
    fireEvent.change(screen.getByRole("textbox", { name: ContributeLabel.Search.wire }), { target: { value: text } });
  });
  await waitFor(() => expect(screen.getByRole("textbox", { name: ContributeLabel.Search.wire })).toHaveValue(text));
}

function expectBatches(requests: RecordedRequest[], byProject: Record<string, string[]>) {
  const bodies = shareBodies(requests);
  expect(bodies).toHaveLength(Object.keys(byProject).length);
  for (const [project, ids] of Object.entries(byProject)) {
    const sent = bodies.find((b) => b.project_hash === projectHashOf(project));
    expect(sent, `no batch was sent for ${project}`).toBeDefined();
    expect([...sent!.transcript_ids].sort()).toEqual(ids.map(transcriptIdOf).sort());
  }
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("the paged contribute route", () => {
  it("sections-state-their-counts-before-any-session-loads", async () => {
    const c = caseNamed("sections-state-their-counts-before-any-session-loads");
    const requests = installLibrary(c);
    await renderRoute();

    await waitFor(() => expect(screen.getByTestId(ContributePageTestId.SelectionTally.wire)).toBeInTheDocument());
    await waitFor(() => expect(tallyText()).toBe(c.expect.tally));
    for (const [project, counts] of Object.entries(c.expect.counts as Record<string, string>)) {
      expect(textOf(screen.getByTestId(ContributeRowTestId.projectCounts(projectHashOf(project))))).toBe(counts);
    }
    for (const [project, label] of Object.entries(c.expect.select_all as Record<string, string>)) {
      expect(within(section(project)).getByRole("button", { name: /^select all/ })).toHaveTextContent(label);
    }
    // Every section starts closed, so no project's sessions are read yet.
    expect(pagedReads(requests)).toHaveLength(0);
  });

  it("opening-a-section-reads-only-that-project", async () => {
    const c = caseNamed("opening-a-section-reads-only-that-project");
    const requests = installLibrary(c);
    await renderRoute();
    const project = c.expect.open as string;
    const hash = projectHashOf(project);

    await openSection(project);
    await waitFor(() => expect(screen.getByTestId(ContributeRowTestId.projectLoaded(hash))).toBeInTheDocument());

    expect(pagedReads(requests).map((r) => r.params.get("project_hash"))).toEqual([hash]);
    expect(textOf(screen.getByTestId(ContributeRowTestId.projectLoaded(hash)))).toBe(c.expect.loaded);
    const branches = [...section(project).querySelectorAll<HTMLElement>(`[data-testid^="${ContributeRowTestId.branchPrefix(hash)}"]`)];
    expect(branches.map((row) => textOf(row))).toEqual((c.expect.branches as string[]).map((b) => `branch ${b}`));

    const locked = sessionRow(c.expect.locked as string);
    expect(within(locked).getByText(ContributeLabel.AlreadyContributed.wire)).toBeInTheDocument();
    // A contributed row is locked with a tick, but is not in the selection.
    expect(checkboxOf(locked)).toBeDisabled();
    expect(checkboxOf(locked)).not.toBeChecked();
    expect(checkboxOf(locked)).toHaveAttribute("data-contributed", "true");
    expect(locked.querySelector(".contribute-check__done")).not.toBeNull();
  });

  it("a-submitted-private-session-says-so-and-links-to-it", async () => {
    const c = caseNamed("a-submitted-private-session-says-so-and-links-to-it");
    installLibrary(c);
    await renderRoute();
    const project = c.expect.open as string;
    await openSection(project);
    const hash = projectHashOf(project);
    await waitFor(() => expect(screen.getByTestId(ContributeRowTestId.projectLoaded(hash))).toBeInTheDocument());
    act(() => {
      fireEvent.click(within(section(project)).getByTestId(ChildSessionDisclosureTestId.Toggle.wire));
    });

    const links = c.expect.private_links as Record<string, string>;
    const sessions = c.families!.pA.flatMap((family) => [family.root, ...(family.helpers ?? [])]);
    for (const { id } of sessions) {
      const row = sessionRow(id);
      const mark = within(row).queryByText(ContributeLabel.AlreadyContributed.wire);
      expect(mark !== null, `${id} says already here`).toBe((c.expect.already_here as string[]).includes(id));
      const link = within(row).queryByRole("link");
      expect(link?.textContent, `${id} says it is private`).toBe(links[id]);
      if (link) expect(link).toHaveAttribute("href", `/transcripts/${transcriptIdOf(id)}`);
    }
  });

  it("select-all-takes-the-snapshot-and-submits-it", async () => {
    const c = caseNamed("select-all-takes-the-snapshot-and-submits-it");
    const requests = installLibrary(c);
    await renderRoute();
    const hash = projectHashOf("pA");

    await selectAll("pA");
    await waitFor(() => expect(tallyText()).toBe(c.expect.tally_after_select_all));
    expect(requests.filter((r) => r.params.get("view") === VillageContributableView.Snapshot).map((r) => r.params.get("project_hash"))).toEqual([hash]);
    expect(textOf(screen.getByTestId(ContributeRowTestId.projectCounts(hash)))).toBe(c.expect.counts_after_select_all);
    // The snapshot alone made the selection: the section was never opened.
    expect(pagedReads(requests)).toHaveLength(0);

    act(() => {
      fireEvent.click(within(section("pA")).getByRole("button", { name: ContributeLabel.DeselectAll.wire }));
    });
    expect(tallyText()).toBe(c.expect.tally_after_deselect_all);

    await selectAll("pA");
    await waitFor(() => expect(screen.getByRole("button", { name: contributeLabel(2) })).toBeEnabled());
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: contributeLabel(2) }));
    });
    await waitFor(() => expect(shareBodies(requests)).toHaveLength(1));
    expectBatches(requests, c.expect.requests_by_project as Record<string, string[]>);
  });

  it.each(["a-snapshot-over-the-size-limit-asks-to-narrow", "a-busy-snapshot-asks-to-retry"])("%s", async (name) => {
    const c = caseNamed(name);
    installLibrary(c);
    await renderRoute();

    await selectAll("pA");
    const notice = await screen.findByTestId(ContributeRowTestId.projectNotice(projectHashOf("pA")));
    expect(textOf(notice)).toBe(c.expect.notice);
    expect(tallyText()).toBe(c.expect.tally);
  });

  it("rows-outside-the-contract-are-left-out-and-named", async () => {
    const c = caseNamed("rows-outside-the-contract-are-left-out-and-named");
    installLibrary(c);
    await renderRoute();
    const hash = projectHashOf("pA");

    // The picker keeps every project it can read and names the one it cannot.
    const picker = await screen.findByTestId(ContributePageTestId.UnreadableNotice.wire);
    expect(textOf(picker)).toBe(c.expect.picker_notice);
    expect(screen.getAllByRole("region").map((region) => region.getAttribute("aria-label"))).toEqual(
      c.expect.sections,
    );

    // One bad family does not hide its neighbours.
    await openSection("pA");
    const rows = await screen.findByTestId(ContributeRowTestId.projectUnreadable(hash));
    expect(textOf(rows)).toBe(c.expect.rows_notice);
    for (const id of c.expect.shown as string[]) expect(sessionRow(id)).toBeInTheDocument();
    for (const id of c.expect.hidden as string[]) {
      expect(screen.queryByTestId(ContributeRowTestId.session(transcriptIdOf(id)))).not.toBeInTheDocument();
    }

    // "select all" takes the readable records and says how many it could not.
    await selectAll("pA");
    await waitFor(() => expect(tallyText()).toBe(c.expect.tally_after_select_all));
    expect(textOf(screen.getByTestId(ContributeRowTestId.projectNotice(hash)))).toBe(c.expect.snapshot_notice);
  });

  it("a-private-selection-opens-the-consent-dialog", async () => {
    const c = caseNamed("a-private-selection-opens-the-consent-dialog");
    const requests = installLibrary(c);
    await renderRoute();
    const expected = c.expect.request as { project: string; ids: string[]; private_approvals: string[] };

    await openSection(expected.project);
    await waitFor(() => expect(sessionRow(c.expect.tick as string)).toBeInTheDocument());
    act(() => {
      fireEvent.click(checkboxOf(sessionRow(c.expect.tick as string)));
    });
    act(() => {
      fireEvent.click(screen.getByRole("button", { name: contributeLabel(1) }));
    });

    // The dialog opens BEFORE anything is sent.
    expect(await screen.findByText(new RegExp(c.expect.dialog as string))).toBeInTheDocument();
    expect(shareBodies(requests)).toHaveLength(0);

    act(() => {
      fireEvent.click(screen.getByRole("checkbox", { name: consentLabel(1) }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: confirmLabel(1) }));
    });
    await waitFor(() => expect(shareBodies(requests)).toHaveLength(1));
    expectRequest(shareBodies(requests)[0], expected);
  });

  it("a-public-collective-says-anyone-can-read-before-a-submission", async () => {
    const c = caseNamed("a-public-collective-says-anyone-can-read-before-a-submission");
    const requests = installLibrary(c);
    await renderRoute();

    // The page says it before anything is selected, and the confirmation says
    // it again before anything is sent: the submission is the consent.
    expect(textOf(await screen.findByTestId(ContributePageTestId.PublicRead.wire))).toBe(c.expect.notice);
    await openSection("pA");
    await waitFor(() => expect(sessionRow(c.expect.tick as string)).toBeInTheDocument());
    act(() => {
      fireEvent.click(checkboxOf(sessionRow(c.expect.tick as string)));
    });
    act(() => {
      fireEvent.click(screen.getByRole("button", { name: contributeLabel(1) }));
    });
    expect(textOf(await screen.findByTestId(ConfirmContributeTestId.Readers.wire))).toBe(c.expect.notice);
    expect(shareBodies(requests)).toHaveLength(0);
  });

  it("a-members-only-collective-says-nothing-about-public-reads", async () => {
    const c = caseNamed("a-private-selection-opens-the-consent-dialog");
    installLibrary(c);
    await renderRoute();
    await openSection("pA");
    await waitFor(() => expect(sessionRow(c.expect.tick as string)).toBeInTheDocument());
    expect(screen.queryByTestId(ContributePageTestId.PublicRead.wire)).toBeNull();
    act(() => {
      fireEvent.click(checkboxOf(sessionRow(c.expect.tick as string)));
    });
    act(() => {
      fireEvent.click(screen.getByRole("button", { name: contributeLabel(1) }));
    });
    expect(await screen.findByText(new RegExp(c.expect.dialog as string))).toBeInTheDocument();
    expect(textOf(screen.getByTestId(ConfirmContributeTestId.Readers.wire))).not.toBe(PublicReadNotice.Line.wire);
  });

  it("a-mixed-selection-marks-what-is-private-now", async () => {
    const c = caseNamed("a-mixed-selection-marks-what-is-private-now");
    const requests = installLibrary(c);
    await renderRoute();
    const ticks = c.expect.ticks as string[];

    await openSection("pA");
    await waitFor(() => expect(sessionRow(ticks[ticks.length - 1])).toBeInTheDocument());
    for (const tick of ticks) {
      act(() => {
        fireEvent.click(checkboxOf(sessionRow(tick)));
      });
    }
    act(() => {
      fireEvent.click(screen.getByRole("button", { name: contributeLabel(ticks.length) }));
    });

    expect(await screen.findByText(new RegExp(c.expect.dialog as string))).toBeInTheDocument();
    expect(textOf(screen.getByTestId(ConfirmContributeTestId.Readers.wire))).toBe(c.expect.readers);
    const listed = screen.getAllByTestId(ConfirmContributeTestId.Transcript.wire).map((row) =>
      [...row.children].map((part) => part.textContent?.trim()).join(", "),
    );
    expect(listed).toEqual(c.expect.listed);
    expect(shareBodies(requests)).toHaveLength(0);
  });

  it("a-helper-in-another-project-is-submitted-under-its-own-project", async () => {
    const c = caseNamed("a-helper-in-another-project-is-submitted-under-its-own-project");
    const requests = installLibrary(c);
    await renderRoute();
    const rootId = transcriptIdOf(c.expect.root as string);
    const helperId = c.expect.helper as string;

    await openSection("pA");
    await waitFor(() => expect(sessionRow(c.expect.root as string)).toBeInTheDocument());

    // The helper is folded behind the shared child-session control under its
    // root, not drawn as a second flat row.
    expect(screen.queryByTestId(ContributeRowTestId.session(transcriptIdOf(helperId)))).toBeNull();
    const chip = document.querySelector<HTMLElement>(`[data-parent-transcript-id="${rootId}"]`);
    expect(chip, "the helper sits behind the control under its root").not.toBeNull();
    expect(within(chip!).getByTestId(ChildSessionDisclosureTestId.Label.wire).textContent).toBe(c.expect.disclosure_label);

    act(() => {
      fireEvent.click(checkboxOf(sessionRow(c.expect.root as string)));
    });
    expect(tallyText()).toBe(c.expect.tally_after_tick);

    act(() => {
      fireEvent.click(within(chip!).getByTestId(ChildSessionDisclosureTestId.Toggle.wire));
    });
    const helperRow = within(within(chip!).getByTestId(ChildSessionDisclosureTestId.Rows.wire)).getByTestId(
      ContributeRowTestId.session(transcriptIdOf(helperId)),
    );
    expect(checkboxOf(helperRow).checked, "ticking the root takes its helper").toBe(true);
    expect(textOf(helperRow)).toContain("in project b");

    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: contributeLabel(2) }));
    });
    const byProject = c.expect.requests_by_project as Record<string, string[]>;
    await waitFor(() => expect(shareBodies(requests)).toHaveLength(Object.keys(byProject).length));
    expectBatches(requests, byProject);
  });

  it("a-single-helper-can-be-contributed-alone", async () => {
    const c = caseNamed("a-single-helper-can-be-contributed-alone");
    const requests = installLibrary(c);
    await renderRoute();
    const rootId = transcriptIdOf(c.expect.root as string);
    const helperId = transcriptIdOf(c.expect.helper as string);

    await openSection("pA");
    await waitFor(() => expect(sessionRow(c.expect.root as string)).toBeInTheDocument());
    const chip = document.querySelector<HTMLElement>(`[data-parent-transcript-id="${rootId}"]`);
    expect(chip, "the helpers sit behind the control under their root").not.toBeNull();
    act(() => {
      fireEvent.click(within(chip!).getByTestId(ChildSessionDisclosureTestId.Toggle.wire));
    });
    const helperRow = within(within(chip!).getByTestId(ChildSessionDisclosureTestId.Rows.wire)).getByTestId(
      ContributeRowTestId.session(helperId),
    );

    // Ticking one helper selects that helper and nothing else: not its root,
    // not its sibling.
    act(() => {
      fireEvent.click(checkboxOf(helperRow));
    });
    expect(tallyText()).toBe(c.expect.tally_after_tick);
    expect(checkboxOf(sessionRow(c.expect.root as string)).checked, "the root stays unticked").toBe(false);

    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: contributeLabel(1) }));
    });
    const byProject = c.expect.requests_by_project as Record<string, string[]>;
    await waitFor(() => expect(shareBodies(requests)).toHaveLength(Object.keys(byProject).length));
    expectBatches(requests, byProject);
  });

  it("a-selection-outside-the-search-stays-and-is-named", async () => {
    const c = caseNamed("a-selection-outside-the-search-stays-and-is-named");
    const requests = installLibrary(c);
    await renderRoute();

    await selectAll("pA");
    await waitFor(() => expect(tallyText()).toMatch(/^2 selected/));

    await search(c.expect.search as string);
    await waitFor(() => expect(requests.some((r) => r.params.get("q") === c.expect.search)).toBe(true), { timeout: 2000 });
    const notice = await screen.findByTestId(ContributePageTestId.UnlistedNotice.wire);
    expect(textOf(notice)).toContain(c.expect.notice as string);
    expect(tallyText()).toBe(c.expect.tally_while_searching);

    act(() => {
      fireEvent.click(within(notice).getByRole("button", { name: deselectUnlistedLabel(2) }));
    });
    expect(screen.queryByTestId(ContributePageTestId.UnlistedNotice.wire)).toBeNull();
    expect(tallyText()).toBe(c.expect.tally_after_deselect);
  });

  it("a-search-without-matches-says-so", async () => {
    const c = caseNamed("a-search-without-matches-says-so");
    installLibrary(c);
    await renderRoute();

    await waitFor(() => expect(section("pA")).toBeInTheDocument());
    await search(c.expect.search as string);
    expect(await screen.findByText(c.expect.empty as string, {}, { timeout: 2000 })).toBeInTheDocument();
    // A search that matches nothing still offers the search back, not the
    // empty-library state.
    expect(screen.getByRole("textbox", { name: ContributeLabel.Search.wire })).toBeInTheDocument();
  });

  it("the-project-list-failing-offers-a-retry", async () => {
    const c = caseNamed("the-project-list-failing-offers-a-retry");
    const requests = installLibrary(c);
    await renderRoute();
    const pickerReads = () => requests.filter((r) => r.path.endsWith("/contributable/projects"));

    const retry = await screen.findByRole("button", { name: RequestFailureLabel.Retry.wire });
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    for (let read = 1; read <= c.picker_failures!.length; read += 1) {
      expect(screen.getByRole("alert")).toHaveTextContent("your transcripts could not be loaded");
      expect(screen.queryByText(ContributeLabel.NothingToContribute.wire)).not.toBeInTheDocument();
      retry.focus();
      fireEvent.click(retry);
      await waitFor(() => expect(pickerReads()).toHaveLength(read + 1));
      if (read < c.picker_failures!.length) {
        await waitFor(() => expect(retry).not.toHaveAttribute("aria-disabled", "true"));
        expect(retry).toHaveFocus();
      }
    }
    for (const project of c.expect.projects as string[]) {
      expect(await screen.findByTestId(ContributeRowTestId.project(projectHashOf(project)))).toBeInTheDocument();
    }
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(requests.filter((r) => r.method === "POST")).toHaveLength(0);
  });

  it("nothing-to-contribute-says-so", async () => {
    const c = caseNamed("nothing-to-contribute-says-so");
    installLibrary(c);
    await renderRoute();

    expect(await screen.findByText(c.expect.title as string)).toBeInTheDocument();
    expect(screen.queryByTestId(ContributePageTestId.SelectionTally.wire)).toBeNull();
    expect(screen.getByRole("button", { name: contributeLabel(0) })).toBeDisabled();
  });

  it("the-receipt-counts-every-bucket-and-a-retry-sends-the-failures", async () => {
    const c = caseNamed("the-receipt-counts-every-bucket-and-a-retry-sends-the-failures");
    const requests = installLibrary(c);
    await renderRoute();

    await selectAll("pA");
    await waitFor(() => expect(screen.getByRole("button", { name: contributeLabel(3) })).toBeEnabled());
    // Mounted before the run, so its words are announced when they arrive.
    expect(runOutcome()).toBeEmptyDOMElement();
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: contributeLabel(3) }));
    });
    await waitFor(() => expect(screen.getByTestId(ContributionReceiptTestId.Root.wire)).toBeInTheDocument());
    expect(runOutcome()).toHaveTextContent(c.expect.outcome as string);
    expect(receiptText()).toBe(c.expect.receipt);
    expect(textOf(await openBucket(ContributionReceiptTestId.Contributed.wire))).toBe(c.expect.contributed_named);
    expect(textOf(await openBucket(ContributionReceiptTestId.Failed.wire))).toBe(c.expect.failed_named);
    // The retryable failure stays selected; what the run settled leaves.
    expect(tallyText()).toBe(c.expect.tally_after_run);

    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: c.expect.retry as string }));
    });
    await waitFor(() => expect(shareBodies(requests)).toHaveLength(2));
    expectRequest(shareBodies(requests)[1], c.expect.retry_request as { project: string; ids: string[] });
    await waitFor(() => expect(receiptText()).toBe(c.expect.receipt_after_retry));
  });

  it("stopping-a-run-leaves-the-rest-unattempted", async () => {
    const c = caseNamed("stopping-a-run-leaves-the-rest-unattempted");
    const requests = installLibrary(c);
    await renderRoute();

    await selectAll("pA");
    await selectAll("pB");
    await waitFor(() => expect(screen.getByRole("button", { name: contributeLabel(2) })).toBeEnabled());
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: contributeLabel(2) }));
    });
    expect(await screen.findByTestId(ContributePageTestId.RunProgress.wire)).toBeInTheDocument();
    await waitFor(() => expect(shareBodies(requests)).toHaveLength(1));
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: ContributeLabel.Stop.wire }));
    });
    await waitFor(() => expect(screen.getByTestId(ContributionReceiptTestId.Root.wire)).toBeInTheDocument());
    expect(runOutcome()).toHaveTextContent(c.expect.outcome as string);
    expect(receiptText()).toBe(c.expect.receipt);
    expect(textOf(screen.getByTestId(ContributionReceiptTestId.Stopped.wire))).toBe(c.expect.stopped);
    expect(tallyText()).toBe(c.expect.tally_after_stop);
    // Nothing is sent after the stop.
    expect(shareBodies(requests)).toHaveLength(1);
  });

  it.each([PrivateApproval.Approve.wire, PrivateApproval.Decline.wire])("a-session-that-turned-private-is-asked-about-again (%s)", async (answer) => {
    const c = caseNamed("a-session-that-turned-private-is-asked-about-again");
    const outcome = c.expect[answer] as {
      resent: { project: string; ids: string[]; private_approvals: string[] };
      receipt: string;
      failed_named?: string;
      tally_after_run?: string;
    };
    const requests = installLibrary(c);
    await renderRoute();

    await selectAll("pA");
    await waitFor(() => expect(screen.getByRole("button", { name: contributeLabel(2) })).toBeEnabled());
    // Every session was public when selected, so the run starts without asking.
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: contributeLabel(2) }));
    });
    expect(await screen.findByText(new RegExp(c.expect.dialog as string))).toBeInTheDocument();
    expect(shareBodies(requests)).toHaveLength(1);

    if (answer === PrivateApproval.Approve.wire) {
      act(() => {
        fireEvent.click(screen.getByRole("checkbox", { name: consentLabel(1) }));
      });
      await act(async () => {
        fireEvent.click(screen.getByRole("button", { name: confirmLabel(1) }));
      });
    } else {
      await act(async () => {
        fireEvent.click(screen.getByRole("button", { name: ConfirmContributeLabel.Cancel.wire }));
      });
    }
    await waitFor(() => expect(shareBodies(requests)).toHaveLength(2));
    expectRequest(shareBodies(requests)[1], outcome.resent);
    await waitFor(() => expect(screen.getByTestId(ContributionReceiptTestId.Root.wire)).toBeInTheDocument());
    expect(receiptText()).toBe(outcome.receipt);
    if (outcome.failed_named) expect(textOf(await openBucket(ContributionReceiptTestId.Failed.wire))).toBe(outcome.failed_named);
    if (outcome.tally_after_run) expect(tallyText()).toBe(outcome.tally_after_run);
    // A declined session is not a failure a retry can fix.
    expect(screen.queryByRole("button", { name: /^retry / })).toBeNull();
  });
});
