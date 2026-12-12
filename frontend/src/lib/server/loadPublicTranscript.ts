import "server-only";

import { parseTranscriptResponseText } from "@/lib/queries/transcriptContent";
import type { Transcript, TranscriptDetailResponse } from "@/lib/types";

import { shareCardEnv } from "./shareCardEnv";

export interface LoadDeps {
  fetch?: typeof fetch;
  /** Aborts the reads when the caller's overall deadline passes. */
  signal?: AbortSignal;
}

function anonymousInit(signal?: AbortSignal): RequestInit {
  return {
    cache: "no-store",
    credentials: "omit",
    headers: { Accept: "application/json" },
    signal,
  };
}

/**
 * Read a transcript's metadata as an anonymous visitor. Returns the transcript
 * whenever the API serves it to nobody in particular: a public transcript, or a
 * shared one approved into a collective that anyone can read. Returns `null`
 * for anything else: refused, missing, an API failure or an abort all look the
 * same, so the result never reveals whether an id exists. Never cached, so a
 * transcript the API stops serving stops resolving on the next call. No request
 * carries credentials: who may read is decided by the API answering an
 * anonymous read, and this function does not decide it again. A caller that
 * needs a public transcript specifically (the link preview) checks
 * `visibility` itself.
 */
export async function readAnonymousTranscript(id: string, deps: LoadDeps = {}): Promise<Transcript | null> {
  // URL resolution reads "." and ".." as path steps even when encoded, so the
  // read would reach another API route. No transcript has such an id.
  if (id === "." || id === "..") return null;
  const env = shareCardEnv();
  if (!env) return null;
  const doFetch = deps.fetch ?? fetch;
  try {
    const res = await doFetch(`${env.apiBase}/transcripts/${encodeURIComponent(id)}`, anonymousInit(deps.signal));
    if (!res.ok) return null;
    const detail = (await res.json()) as Partial<TranscriptDetailResponse>;
    const transcript = detail.transcript;
    if (!transcript) return null;
    return transcript;
  } catch {
    return null;
  }
}

/**
 * Read and parse a public transcript's content anonymously. Throws on any
 * failure, so a caller that caches the result never stores a failed read.
 */
export async function readPublicContent(id: string, deps: LoadDeps = {}): Promise<unknown> {
  const env = shareCardEnv();
  if (!env) throw new Error("preview environment is not configured");
  const doFetch = deps.fetch ?? fetch;
  const res = await doFetch(`${env.apiBase}/transcripts/${encodeURIComponent(id)}/content`, anonymousInit(deps.signal));
  if (!res.ok) throw new Error(`content read failed: ${res.status}`);
  return parseTranscriptResponseText(await res.text());
}
