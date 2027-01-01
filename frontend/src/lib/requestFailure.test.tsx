import { readFileSync } from "node:fs";
import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { parse } from "yaml";
import RequestFailureState from "@/components/RequestFailureState";
import { ApiError } from "@/lib/api";
import { joinFailures, joinReads, nameList, requestAdvice, useRequestFailure } from "@/lib/requestFailure";
import { testdataPath } from "@/test/testdataPath";
import { RequestFailureLabel } from "@/components/requestFailureLabel";

interface Thrown { status?: number; network?: string; message?: string }
interface Fixtures {
  advice: { name: string; error: Thrown; expect: string }[];
  outages: { name: string; reads: Record<string, boolean>; notice: boolean; asked: string[] }[];
  names: { name: string; given: string[]; expect: string }[];
}
const fixtures = parse(readFileSync(testdataPath("request-failure.yaml"), "utf8")) as Fixtures;

const REQUIRED: Record<keyof Fixtures, string[]> = {
  advice: [
    "too-many-requests-says-to-wait",
    "no-connection-says-to-check-it",
    "the-servers-own-reason-is-left-out",
    "a-reason-naming-an-api-path-is-left-out",
    "a-thrown-non-error-still-has-advice",
  ],
  outages: ["nothing-failed-shows-nothing", "one-failed-read-is-asked-again-alone", "one-retry-asks-for-everything-that-failed"],
  names: ["one", "two", "three"],
};

function thrown(error: Thrown): unknown {
  if (error.status !== undefined) return new ApiError(error.status, error.message ?? "");
  if (error.network !== undefined) return new TypeError(error.network);
  if (error.message !== undefined) return new Error(error.message);
  return "not an error";
}

afterEach(cleanup);

describe("a load that failed", () => {
  it("covers every named case", () => {
    for (const section of Object.keys(REQUIRED) as (keyof Fixtures)[]) {
      expect(fixtures[section].map((c) => c.name).sort()).toEqual([...REQUIRED[section]].sort());
    }
  });

  for (const c of fixtures.advice) it(`advice: ${c.name}`, () => expect(requestAdvice(thrown(c.error))).toBe(c.expect));
  for (const c of fixtures.names) it(`names: ${c.name}`, () => expect(nameList(c.given)).toBe(c.expect));

  // A page that knows its reads joins their failures; one whose list of reads
  // changes length joins the reads. A person sees the same either way.
  for (const [how, c] of fixtures.outages.flatMap((c) => [["failures", c], ["reads", c]] as const)) {
    it(`outage, joined ${how}: ${c.name}`, async () => {
      const failing = new Map(Object.entries(c.reads).map(([name, answers]) => [name, !answers]));
      const asked: string[] = [];
      let release = () => {};
      let held: Promise<void> | null = null;
      const useRead = (name: string) =>
        useQuery({
          queryKey: [name],
          retry: false,
          queryFn: async () => {
            asked.push(name);
            await held;
            if (failing.get(name)) throw new Error("down");
            return name;
          },
        });
      const names = Object.keys(c.reads);
      function Page() {
        // The same reads on every render, in the fixture's order.
        /* eslint-disable react-hooks/rules-of-hooks */
        const reads = names.map((name) => useRead(name));
        const failure = how === "failures"
          ? joinFailures(...reads.map((read) => useRequestFailure(read)))
          : useRequestFailure(joinReads(reads));
        /* eslint-enable react-hooks/rules-of-hooks */
        return failure ? <RequestFailureState title="this could not be loaded" failure={failure} /> : <p role="status">loaded</p>;
      }
      render(
        <QueryClientProvider client={new QueryClient()}>
          <Page />
        </QueryClientProvider>,
      );
      await waitFor(() => expect(asked).toHaveLength(names.length));
      if (!c.notice) {
        expect(await screen.findByRole("status")).toBeInTheDocument();
        expect(screen.queryByRole("alert")).toBeNull();
        return;
      }
      const retry = await screen.findByRole("button", { name: RequestFailureLabel.Retry.wire });
      expect(retry).toHaveAccessibleDescription("this could not be loaded");
      // The first answers have all landed before anything is asked again.
      await act(async () => {});
      asked.length = 0;
      held = new Promise((done) => (release = done));
      failing.clear();
      retry.focus();
      fireEvent.click(retry);

      // With no data to fall back on a refetch goes back to pending. The
      // notice and the focus stay, and a second press asks nothing.
      await waitFor(() => expect(retry).toHaveTextContent("retrying"));
      expect(retry).toHaveAttribute("aria-disabled", "true");
      expect(retry).toHaveFocus();
      expect(screen.getByRole("alert")).toHaveTextContent("this could not be loaded");
      fireEvent.click(retry);
      expect([...asked].sort()).toEqual([...c.asked].sort());

      await act(async () => release());
      await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
    });
  }
});
