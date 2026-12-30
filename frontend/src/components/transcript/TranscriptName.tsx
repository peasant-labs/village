import { listedTranscriptTitle, untitledShortID } from "@/lib/untitledTranscript";

/**
 * A transcript's name in a list: its title, or "untitled transcript" with the
 * start of its id in quiet text, so two of them can be told apart. The text
 * reads the same as `distinctTranscriptTitle`.
 */
export default function TranscriptName({ title, id }: { title: string | null; id: string }) {
  const shortID = untitledShortID(title, id);
  return (
    <>
      {listedTranscriptTitle(title)}
      {shortID !== null && <> <span className="font-mono text-[length:var(--fs-label)] text-ink-3">{shortID}</span></>}
    </>
  );
}
