/**
 * The one place a public transcript's wire fields become a row of fairtrade's
 * `DiscoverList`: snake_case in, the few facts a row shows out.
 */

import type { DiscoverTranscript } from "@peasant-labs/fairtrade/commons";
import { isHarness, type Harness } from "@peasant-labs/schema";
import { resolveAttribution } from "@/lib/format";
import type { TranscriptListItem } from "@/lib/types";

/** A row, and the publisher's profile, or `null` for one who chose not to be named. */
export interface DiscoverRow extends DiscoverTranscript {
  profileHref: string | null;
}

function requireHarness(value: string, transcriptID: string): Harness {
  if (isHarness(value)) return value;
  throw new Error(
    `Explore transcript ${transcriptID} has unsupported harness ${JSON.stringify(value)}. ` +
    'The Village API returned a model_provider outside the published Schema harness menu; refresh after correcting the stored transcript contract value.',
  );
}

export function discoverRow({ transcript, owner }: TranscriptListItem): DiscoverRow {
  const { label, profile } = resolveAttribution(owner);
  return {
    id: transcript.id,
    title: transcript.title,
    harness: requireHarness(transcript.model_provider, transcript.id),
    publisher: label,
    profileHref: profile ? `/users/${encodeURIComponent(profile.username)}` : null,
    project: transcript.project_display_name,
    // The server's "recent" order is by this date, so the row shows it.
    publishedAt: transcript.published_at,
  };
}
