import type { NextConfig } from "next";
import { HTML_LIMITED_BOT_UA_RE } from "next/dist/shared/lib/router/utils/is-bot";
import path from "path";

// @peasant-labs/fairtrade (including its graph and analytics entries) is
// pre-built bundled ESM published to npm. It must NOT be in
// transpilePackages: Next would run RSC transforms on its hook-using code
// without 'use client' guards → useState treated as null at prerender.
//
// A manual resolve.alias for react/react-dom is also harmful: it overrides
// Next's 'react-server' export-condition resolution → useState null in the
// server bundle as well. The locked dependency graph resolves one React 19 when all packages
// align on the same peer range — no manual dedup needed.
//
// The frontend is the single member of the repository-local pnpm workspace.
// Dependencies, including Fairtrade, resolve from the registry into the root
// pnpm store, so both compilation and standalone tracing need only this repo.
const repositoryRoot = path.resolve(__dirname, "..");

const shareCardFontFiles = [
  "./node_modules/@peasant-labs/fairtrade/package.json",
  "./node_modules/@peasant-labs/fairtrade/dist/lib/share-fonts/*",
];

// Link-preview crawlers read only the HTML they are first sent, so Next must
// render page metadata into it rather than stream it in later. Next's own list
// is kept whole; these add Telegram, Mastodon and Bluesky's card fetcher.
const htmlLimitedBots = new RegExp(`${HTML_LIMITED_BOT_UA_RE.source}|TelegramBot|Mastodon|cardyb`, "i");

const nextConfig: NextConfig = {
  output: "standalone",
  htmlLimitedBots,
  outputFileTracingRoot: repositoryRoot,
  // The share-card image routes read fairtrade's card fonts from disk by a
  // name computed at run time, which tracing cannot see, so they are listed,
  // with the package manifest whose exports map resolves them. The keys are
  // globs, so the brackets of the dynamic segment are escaped.
  outputFileTracingIncludes: {
    "/transcripts/\\[id\\]/opengraph-image": shareCardFontFiles,
    "/transcripts/\\[id\\]/twitter-image": shareCardFontFiles,
  },
  experimental: {
    externalDir: true,
  },
  turbopack: {
    root: repositoryRoot,
  },
  // A transcript page's address names the transcript, and a deep link names
  // a turn or a carried entry. No request the page makes, and no link a
  // reader follows from it, sends that address on as a referrer. The
  // collective's contribute and review pages render transcript content in
  // their preview column, so a link followed from that content does not send
  // their address (which names the collective) either.
  async headers() {
    const noReferrer = [{ key: "Referrer-Policy", value: "no-referrer" }];
    return [
      { source: "/transcripts/:path*", headers: noReferrer },
      { source: "/collectives/:id/contribute", headers: noReferrer },
      { source: "/collectives/:id/review", headers: noReferrer },
    ];
  },
  // Discover's transcripts are the one place to browse transcripts. A link to
  // the address they used to have still opens them, with its query kept.
  async redirects() {
    return [{ source: "/explore", destination: "/discover?view=transcripts", permanent: false }];
  },
  images: {
    // The optimizer is allowed to fetch GitHub avatars, but every avatar in the
    // app renders through next/image with `unoptimized`, and that is deliberate.
    // `users.avatar_url` is whichever URL the sign-in provider supplied, and
    // village supports several: GitHub (avatars.githubusercontent.com), GitLab
    // (its uploads or gravatar), HuggingFace (its CDN) and Codeberg (SourceHut
    // supplies none at all). The optimizer refuses any host not listed here and
    // answers 400, so an incomplete allowlist would break those members' avatars
    // outright — a worse outcome than an unoptimized 16-64px avatar. Pages that
    // change this should re-check every provider's avatar host, not just GitHub's.
    remotePatterns: [
      {
        protocol: "https",
        hostname: "avatars.githubusercontent.com",
      },
    ],
  },
};

export default nextConfig;
