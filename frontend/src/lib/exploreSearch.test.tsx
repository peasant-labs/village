import { useRef, useState } from "react";
import { act, cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { searchAllTranscripts, useSearchRequest } from "@/lib/exploreSearch";

// The palette's "search all transcripts" hands its words to Discover's own
// search box, which types them in as a person would.

function Explore({ hidden = false, drawn = true, enabled = true }: { hidden?: boolean; drawn?: boolean; enabled?: boolean }) {
  const root = useRef<HTMLDivElement>(null);
  const [text, setText] = useState("");
  useSearchRequest(root, enabled);
  return (
    <div ref={root} hidden={hidden}>
      {drawn && <input type="text" aria-label="search transcripts" value={text} onChange={(event) => setText(event.target.value)} />}
      <output>{text}</output>
    </div>
  );
}

afterEach(() => {
  vi.useRealTimers();
  cleanup();
});

describe("a transcript search handed to discover", () => {
  it("opens discover's transcripts and searches there on arrival", () => {
    const push = vi.fn();
    searchAllTranscripts(push, "ingest");
    expect(push).toHaveBeenCalledWith("/discover?view=transcripts");
    const { getByRole } = render(<Explore />);
    expect(getByRole("textbox")).toHaveFocus();
    expect(getByRole("status")).toHaveTextContent("ingest");
  });

  it("searches at once when discover is already open", () => {
    const { getByRole } = render(<Explore />);
    act(() => searchAllTranscripts(vi.fn(), "ingest"));
    expect(getByRole("status")).toHaveTextContent("ingest");
  });

  it("waits while the transcripts tab is not the one showing", () => {
    const { getByRole, rerender } = render(<Explore hidden />);
    act(() => searchAllTranscripts(vi.fn(), "ingest"));
    expect(getByRole("status", { hidden: true })).toHaveTextContent("");
    rerender(<Explore />);
    expect(getByRole("status")).toHaveTextContent("ingest");
  });

  it("answers a request once, and leaves what is typed after it", () => {
    searchAllTranscripts(vi.fn(), "ingest");
    const { getByRole, rerender } = render(<Explore />);
    act(() => {
      const box = getByRole("textbox") as HTMLInputElement;
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(box, "");
      box.dispatchEvent(new Event("input", { bubbles: true }));
    });
    rerender(<Explore />);
    expect(getByRole("status")).toHaveTextContent("");
  });

  it("passes by the same surface at its other address, and is answered on discover", () => {
    const leaving = render(<Explore enabled={false} />);
    act(() => searchAllTranscripts(vi.fn(), "ingest"));
    expect(leaving.getByRole("status")).toHaveTextContent("");
    leaving.unmount();
    expect(render(<Explore />).getByRole("status")).toHaveTextContent("ingest");
  });

  it("waits for a slow first list once discover is open", () => {
    searchAllTranscripts(vi.fn(), "ingest");
    const { getByRole, rerender } = render(<Explore drawn={false} />);
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.now() + 60_000);
    rerender(<Explore />);
    expect(getByRole("status")).toHaveTextContent("ingest");
  });

  it("asks nothing once the request is stale", () => {
    searchAllTranscripts(vi.fn(), "ingest");
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.now() + 60_000);
    const { getByRole } = render(<Explore />);
    expect(getByRole("textbox")).not.toHaveFocus();
    expect(getByRole("status")).toHaveTextContent("");
  });
});
