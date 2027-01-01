# Named mutants for root-session paging

Run each by hand when the paging query, its stats, or the collective table
changes. Make the edit, regenerate (`sqlc generate` in `backend/` for a SQL
edit), run the named test, confirm it fails, then restore the file
(`git checkout -- <file>` and regenerate). Nothing here runs in CI.

Backend: `go test -tags=integration -count=1 -run 'TestCollectiveRootPaging' ./internal/handler/`
with `TEST_DATABASE_URL` set to a disposable PostgreSQL.

| Mutant | Edit | Expected failure |
|---|---|---|
| UNION ALL | `family`: `UNION` to `UNION ALL` (both statements in `queries/shares.sql`) | none: the walk from a seed cannot reach a cycle, so this is a spare guard |
| keep root in family | `members`: drop `AND f.id <> pr.id` | a row is served on two pages |
| offset over rows | move `LIMIT $2 OFFSET $3` from `page_roots` to the final `ORDER BY` | `page-size-counts-roots-not-children` and the other family cases |
| no public grant | `listed` in `ListGroupTranscripts`: drop the read row and the arm of the viewer's own rows (the clause that `only_through_collective_is_public` stands for in the aggregates) | `unreadable-child-is-hidden-public-grant-only` (public viewer) |
| stats count rows | `GetGroupTranscriptStats`: `COUNT(*) FROM roots` to `FROM listed` | every case with a child (stats mismatch) |
| wrong parent | `handler/groups.go`: serve each row's own id as `parent_transcript_id` | the HTTP parent check (`names parent_transcript_id`) |

Frontend: `NODE_OPTIONS=--no-experimental-webstorage pnpm exec vitest run src/mountedCollectiveTableFamilies.test.tsx src/mountedChildSessionGroupingCollective.test.tsx src/collectivePage.test.tsx`

| Mutant | Edit | Expected failure |
|---|---|---|
| pager on all rows | `app/collectives/[id]/page.tsx`: page count and `rootCount` from `total_transcripts` | `two-pages-count-root-sessions`, the pager range cases |
| contributor never blank | `childStatesContributor` returns `true` | `same-owner-child-contributor-is-blank` |
| anonymous blanked | `childStatesContributor` drops the `null` check | `anonymous-child-contributor-is-shown` |
| child count | `rootChildCounts` children = `total_transcripts` | `tab-and-caption-state-roots-and-children` |
