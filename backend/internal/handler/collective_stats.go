package handler

import (
	"time"

	"github.com/peasant-labs/schema"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

// collectiveTranscriptStats is the stats object both collective reads serve,
// from the one statement that counts it. The pull-request count has its own
// read, because it depends on the viewer.
func collectiveTranscriptStats(stats sqlc.GetGroupTranscriptStatsRow, pullRequestCount int32) schema.VillageCollectiveTranscriptStats {
	weeks := make([]schema.VillageCollectiveWeek, len(stats.WeekStarts))
	for i, start := range stats.WeekStarts {
		weeks[i] = schema.VillageCollectiveWeek{WeekStart: start.Time.Format(time.DateOnly), Transcripts: stats.WeekTranscripts[i]}
	}
	return schema.VillageCollectiveTranscriptStats{
		TotalTranscripts: stats.TotalTranscripts, TotalRootTranscripts: stats.TotalRootTranscripts, ContributorCount: stats.ContributorCount,
		TotalTurns: stats.TotalTurns, TotalDurationMs: stats.TotalDurationMs, TotalTokens: stats.TotalTokens,
		PullRequestCount: pullRequestCount, WeeklyTranscripts: weeks,
	}
}
