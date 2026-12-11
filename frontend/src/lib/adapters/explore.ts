/**
 * Adapter signature for the Explore lifted surface.
 *
 * Combines three TanStack Query hook results into the single cooked
 * ExplorePayload that the lifted <Explore> component accepts as props.
 * The pattern mirrors SessionDetailV2: fetch → reshape → mount via props.
 *
 * Hooks consumed (all CONFIRMED IMPLEMENTED):
 *   • useTranscripts(params)      → TranscriptListResponse
 *   • useSearchCollectives(query) → CollectiveSearchResponse
 *   • usePopularTags(limit)       → TagWithCount[]
 *     (frontend/src/lib/queries/tags.ts — exists, do not add a new hook)
 *
 * TRANSFORM (small): all snake_case wire fields are renamed to camelCase;
 * fields not displayed by the Explore surface are omitted.
 *
 * Wire types sourced from: frontend/src/lib/types.ts
 * Payload type sourced from: @peasant-labs/fairtrade/commons.
 */

import type {
  TranscriptListResponse,
  CollectiveSearchResponse,
  TagWithCount,
} from '@/lib/types';
import type { ExploreHarnessFacetPayload, ExploreOwnerPayload, ExplorePayload } from '@peasant-labs/fairtrade/commons';
import { isHarness, type Harness } from '@peasant-labs/schema';
import { resolveAttribution, transcriptTokenTotal } from '@/lib/format';
import type { PublicOwner } from '@/lib/publicOwner';

/**
 * The owner payloads this adapter made for an anonymous owner. The Explore
 * surface's owner payload has no anonymous form, so an anonymous owner is
 * drawn as "anon" and remembered here, which is how a profile exit knows it
 * has no profile to open. The surface hands back the payload object it was
 * given, so membership is by identity.
 */
const anonymousOwners = new WeakSet<ExploreOwnerPayload>();

function exploreOwner(owner: PublicOwner): ExploreOwnerPayload {
  const { label, profile } = resolveAttribution(owner);
  if (profile) {
    return { githubUsername: profile.username, displayName: profile.display_name, avatarUrl: profile.avatar_url };
  }
  const payload: ExploreOwnerPayload = { githubUsername: label, displayName: null, avatarUrl: null };
  anonymousOwners.add(payload);
  return payload;
}

/**
 * The label an anonymous owner is drawn with. No account may hold this handle
 * (Village reserves it, case-insensitively), so a payload carrying it is
 * never a profile, even if the surface hands back a copy of the payload
 * rather than the object this adapter made.
 */
const ANONYMOUS_LABEL = "anon";

/** The profile path an Explore owner opens, or `null` for an anonymous owner. */
export function exploreProfilePath(owner: ExploreOwnerPayload): string | null {
  if (anonymousOwners.has(owner)) return null;
  if (owner.githubUsername.trim().toLowerCase() === ANONYMOUS_LABEL) return null;
  return `/users/${encodeURIComponent(owner.githubUsername)}`;
}

function requireHarness(value: string, transcriptID: string): Harness {
  if (isHarness(value)) return value;
  throw new Error(
    `Explore transcript ${transcriptID} has unsupported harness ${JSON.stringify(value)}. ` +
    'The Village API returned a model_provider outside the published Schema harness menu; refresh after correcting the stored transcript contract value.',
  );
}

// ── Adapter signature ─────────────────────────────────────────────────────────

/**
 * Combine the three Explore hook results into the cooked ExplorePayload.
 * TRANSFORM (small): snake_case → camelCase; display-irrelevant fields omitted.
 *
 * The caller (the Explore page/shell) runs all three hooks and passes their
 * `.data` here. The adapter is called every time any of the three results
 * changes (query key changes, refetch, etc.).
 *
 * @param transcripts  useTranscripts(params).data — paginated transcript list
 * @param collectives  useSearchCollectives(query).data — collective search results
 * @param popularTags  usePopularTags(limit).data — popular tags for the facet rail
 * @returns Cooked prop payload for the lifted <Explore> surface
 */
export function adaptExplore(
  transcripts: TranscriptListResponse,
  collectives: CollectiveSearchResponse,
  popularTags: TagWithCount[],
  harnessFacets?: ExploreHarnessFacetPayload[],
): ExplorePayload {
  return {
    // Present only when the corpus counts were read: fairtrade treats the
    // field's presence, even an empty list, as authoritative over the rows on
    // screen, so an absent read must leave the field out entirely.
    ...(harnessFacets === undefined ? {} : { harnessFacets }),
    transcripts: {
      transcripts: transcripts?.transcripts?.map((item) => ({
        id: item.transcript.id,
        title: item.transcript.title,
        visibility: item.transcript.visibility,
        modelProvider: requireHarness(item.transcript.model_provider, item.transcript.id),
        modelName: item.transcript.model_name,
        harnessVersion: item.transcript.harness_version,
        sessionStart: item.transcript.session_start,
        sessionEnd: item.transcript.session_end,
        turnCount: item.transcript.displayed_turn_count,
        // The total the tokens sort orders by: a publish stores the in/out
        // split and leaves token_count null.
        tokenCount: transcriptTokenTotal(item.transcript),
        toolCallCount: item.transcript.tool_call_count,
        durationMs: item.transcript.duration_ms,
        gitBranch: item.transcript.git_branch,
        // The one server-resolved project name (`project_display_name`),
        // fed through the ONLY project field the fairtrade explore card's
        // ExploreTranscriptPayload carries. This is also what makes
        // fairtrade's own internal card grouping (which buckets by this
        // same `projectName` string) collapse a mixed-name, same-hash pair
        // into ONE group without any change to the fairtrade package — the
        // explore-card surface is satisfied through the adapter rather
        // than a fairtrade fork.
        projectName: item.transcript.project_display_name,
        tags: (item.tags ?? []).map((tag) => ({ id: tag.id, name: tag.name })),
        owner: exploreOwner(item.owner),
      })) ?? [],
      total: transcripts?.total ?? 0,
      page: transcripts?.page ?? 0,
      // The fairtrade Explore payload names its page size `limit`; the Village
      // wire calls it `per_page`. The adapter is the only place the two names
      // meet, so no consumer reads a wire field.
      limit: transcripts?.per_page ?? 0,
    },
    collectives: collectives?.collectives?.map((collective) => ({
      id: collective.id,
      name: collective.name,
      description: collective.description,
      linkedGithubOrg: collective.linked_github_org,
      memberCount: collective.member_count,
      transcriptCount: collective.transcript_count,
    })) ?? [],
    popularTags: (popularTags ?? []).map((tag) => ({
      id: tag.id,
      name: tag.name,
      usageCount: tag.usage_count,
    })),
  };
}
