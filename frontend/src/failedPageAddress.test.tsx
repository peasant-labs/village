import { readFileSync } from "node:fs";
import { Suspense, type ReactElement } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { parse } from "yaml";
import TranscriptDetailPage from "@/app/transcripts/[id]/TranscriptDetailPage";
import UserProfilePage from "@/app/users/[username]/page";
import UserProjectPage from "@/app/users/[username]/projects/[projectHash]/page";
import { AuthProvider } from "@/providers/AuthProvider";
import { assertNamesMatch } from "@/test/fixtureAssertions";
import { testdataPath } from "@/test/testdataPath";

// A failed page belongs to its address: when the address changes, the page
// waits for the new answer instead of showing the last one's failure.
type Address = Record<string, string>;
interface PageCase { name: string; page: keyof typeof PAGES; from: Address; to: Address; says: string }

const PAGES = {
  profile: (at: Address): ReactElement => <UserProfilePage params={Promise.resolve({ username: at.username })} />,
  project: (at: Address): ReactElement => (
    <UserProjectPage params={Promise.resolve({ username: at.username, projectHash: at.projectHash })} />
  ),
  transcript: (at: Address): ReactElement => <TranscriptDetailPage params={Promise.resolve({ id: at.id })} />,
};

const { pages } = parse(readFileSync(testdataPath("request-failure.yaml"), "utf8")) as { pages: PageCase[] };
assertNamesMatch(pages.map((c) => c.name), [
  "another-profile",
  "another-project-of-the-same-person",
  "the-same-project-of-another-person",
  "another-transcript",
], "request-failure.yaml pages");

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("a failed page and another address", () => {
  it.each(pages.map((c) => [c.name, c] as const))("%s", async (_name, c) => {
    let down = true;
    let waiting = 0;
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      if (String(input).endsWith("/auth/me")) return new Response("{}", { status: 401 });
      if (down) return new Response("{}", { status: 503 });
      waiting += 1;
      return new Promise<Response>(() => {});
    }));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const at = (address: Address) => (
      <QueryClientProvider client={client}>
        <AuthProvider>
          <Suspense fallback={null}>{PAGES[c.page](address)}</Suspense>
        </AuthProvider>
      </QueryClientProvider>
    );
    let view!: ReturnType<typeof render>;
    await act(async () => { view = render(at(c.from)); });
    expect(await screen.findByRole("heading", { level: 1, name: c.says })).toBeInTheDocument();

    down = false;
    await act(async () => view.rerender(at(c.to)));
    // The page has asked for the new address, so it is mounted and waiting.
    await waitFor(() => expect(waiting).toBeGreaterThan(0));
    expect(screen.queryByRole("alert")).toBeNull();
  });
});
