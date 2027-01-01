import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import TranscriptEditDialog from "./TranscriptEditDialog";
import { EditTranscriptLabel } from "./editTranscriptLabel";
import closingFixtures from "./testdata/edit-closings.json";
import fixtures from "./testdata/edit-errors.json";
import saveFixtures from "./testdata/edit-saves.json";

type EditErrorFixture = {
  name: string;
  title: string;
  status: number;
  responseError: string;
  expected: string;
};

type EditSaveFixture = {
  name: string;
  typedTitle: string | null;
  pickedVisibility: string | null;
  movedTitle: string | null;
  sent: { title?: string; visibility: string };
};

type EditClosingFixture = { name: string; key: string | null; button: string | null; outside: boolean };

const REQUIRED_CLOSINGS = ["escape", "cancel", "close_button", "click_outside", "save"];

const REQUIRED_SAVES = [
  "changed_title_is_sent",
  "emptied_title_is_sent",
  "visibility_alone_leaves_the_title_out",
  "title_that_moved_while_the_dialog_was_open_is_left_out",
];

function MountedTranscriptEditAction({ title = "safe title" }: { title?: string }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button onClick={() => setOpen(true)}>edit transcript</button>
      <TranscriptEditDialog
        open={open}
        onClose={() => setOpen(false)}
        transcriptId="30000000-0000-0000-0000-000000000003"
        initialTitle={title}
        initialVisibility="private"
      />
    </>
  );
}

type TestUser = ReturnType<typeof userEvent.setup>;

/** Opens the dialog and returns its title field. */
async function openDialog(user: TestUser): Promise<HTMLElement> {
  await user.click(screen.getByRole("button", { name: "edit transcript" }));
  return screen.findByPlaceholderText("untitled");
}

async function save(user: TestUser): Promise<void> {
  await user.click(screen.getByRole("button", { name: "save" }));
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("mounted transcript edit errors", () => {
  const editErrorFixtures = fixtures as EditErrorFixture[];
  const fixtureKeys = ["expected", "name", "responseError", "status", "title"];
  if (editErrorFixtures.length !== 2 || new Set(editErrorFixtures.map(({ name }) => name)).size !== editErrorFixtures.length) {
    throw new Error("edit error fixtures must contain exactly two uniquely named behavior arms");
  }
  for (const fixture of editErrorFixtures) {
    if (JSON.stringify(Object.keys(fixture).sort()) !== JSON.stringify(fixtureKeys)) {
      throw new Error(`edit error fixture ${fixture.name} has unknown or missing fields`);
    }
    it(fixture.name, async () => {
      const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(
        new Response(JSON.stringify(fixture.responseError ? { error: fixture.responseError } : {}), {
          status: fixture.status,
          headers: { "Content-Type": "application/json" },
        }),
      );
      const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
      const user = userEvent.setup();
      render(
        <QueryClientProvider client={client}>
          <MountedTranscriptEditAction />
        </QueryClientProvider>,
      );

      const title = await openDialog(user);
      fireEvent.change(title, { target: { value: fixture.title } });
      await save(user);

      expect(await screen.findByRole("alert")).toHaveTextContent(fixture.expected);
      expect(fetchMock).toHaveBeenCalledOnce();
      expect(fetchMock.mock.calls[0]?.[1]).toMatchObject({ method: "PATCH" });
      expect(fetchMock.mock.calls[0]?.[1]?.body).toBe(
        JSON.stringify({ title: fixture.title, visibility: "private" }),
      );
    });
  }
});

describe("what a save sends", () => {
  const saves = saveFixtures as EditSaveFixture[];

  it("keeps every required case", () => {
    expect(saves.map(({ name }) => name).sort()).toEqual([...REQUIRED_SAVES].sort());
  });

  for (const fixture of saves) {
    it(fixture.name, async () => {
      const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(
        new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } }),
      );
      const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
      const user = userEvent.setup();
      const mounted = (title?: string) => (
        <QueryClientProvider client={client}>
          <MountedTranscriptEditAction title={title} />
        </QueryClientProvider>
      );
      const { rerender } = render(mounted());

      const title = await openDialog(user);
      if (fixture.movedTitle !== null) rerender(mounted(fixture.movedTitle));
      if (fixture.typedTitle !== null) fireEvent.change(title, { target: { value: fixture.typedTitle } });
      if (fixture.pickedVisibility !== null) {
        await user.click(screen.getByRole("button", { name: new RegExp(`^${fixture.pickedVisibility}`) }));
      }
      await save(user);

      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
      expect(fetchMock).toHaveBeenCalledOnce();
      expect(JSON.parse(String(fetchMock.mock.calls[0]?.[1]?.body))).toEqual(fixture.sent);
    });
  }
});

describe("the keyboard focus", () => {
  const closings = closingFixtures as EditClosingFixture[];

  function mount() {
    vi.spyOn(globalThis, "fetch").mockImplementation(async () =>
      new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } }));
    render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { mutations: { retry: false } } })}>
        <MountedTranscriptEditAction />
      </QueryClientProvider>,
    );
    return { user: userEvent.setup(), opener: screen.getByRole("button", { name: EditTranscriptLabel.Dialog.wire }) };
  }

  it("starts in the title, with its text selected", async () => {
    const { user } = mount();
    await openDialog(user);
    const field = await screen.findByRole<HTMLInputElement>("textbox", { name: EditTranscriptLabel.Title.wire });
    await waitFor(() => expect(field).toHaveFocus());
    expect(field.value.slice(field.selectionStart!, field.selectionEnd!)).toBe("safe title");
  });

  it("keeps every required way to close it", () => {
    expect(closings.map(({ name }) => name)).toEqual(REQUIRED_CLOSINGS);
  });

  it.each(closings.map((c) => [c.name, c] as const))("goes back to the button that opened it: %s", async (_name, c) => {
    const { user, opener } = mount();
    await openDialog(user);
    const dialog = screen.getByRole("dialog", { name: EditTranscriptLabel.Dialog.wire });
    await waitFor(() => expect(dialog.contains(document.activeElement)).toBe(true));
    if (c.key) await user.keyboard(c.key);
    if (c.button) await user.click(within(dialog).getByRole("button", { name: c.button }));
    if (c.outside) await user.click(dialog.parentElement!.querySelector(".scrim")!);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(opener).toHaveFocus());
  });
});
