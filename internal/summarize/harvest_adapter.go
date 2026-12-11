package summarize

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/nano-brain/nano-brain/internal/harvest"
	"github.com/nano-brain/nano-brain/internal/links"
	"github.com/rs/zerolog"
)

// HarvestSummarizer adapts Pipeline + Persister to the harvest.SessionSummarizer interface.
type HarvestSummarizer struct {
	pipeline  *Pipeline
	persister *Persister
	logger    zerolog.Logger
}

func NewHarvestSummarizer(pipeline *Pipeline, persister *Persister, logger zerolog.Logger) *HarvestSummarizer {
	return &HarvestSummarizer{pipeline: pipeline, persister: persister, logger: logger}
}

// SetLinkExtractor forwards link dependencies to the underlying Persister.
func (s *HarvestSummarizer) SetLinkExtractor(resolver *links.Resolver, extractor *links.Extractor) {
	s.persister.SetLinkExtractor(resolver, extractor)
}

// EnsureSummaryOnDisk writes an already-stored summary markdown to disk if the
// file is absent. It maps harvest.SummaryMeta → summarize.SessionMetadata using
// the same mapping as SummarizeAndPersist, then delegates to the Persister.
// This is called on the harvester content-unchanged skip path to backfill
// summaries created before write_to_disk was enabled.
func (s *HarvestSummarizer) EnsureSummaryOnDisk(ctx context.Context, summaryMarkdown string, meta harvest.SummaryMeta) {
	// Reached via a structural type assertion in the harvesters, which bypasses
	// the interface-nil safety the rest of the call path relies on. A typed-nil
	// *HarvestSummarizer would satisfy that assertion (ok=true) and panic here,
	// so guard the nil receiver / nil persister explicitly.
	if s == nil || s.persister == nil {
		return
	}
	sessionMeta := SessionMetadata{
		Source:        Source(meta.Source),
		SessionID:     meta.SessionID,
		Title:         meta.Title,
		Agent:         meta.Agent,
		ProjectPath:   meta.ProjectPath,
		CreatedAt:     meta.CreatedAt,
		Duration:      meta.Duration,
		ParentID:      meta.ParentID,
		Branch:        meta.Branch,
		Cwd:           meta.Cwd,
		Tags:          meta.Tags,
		WorkspaceHash: meta.WorkspaceHash,
	}
	s.persister.EnsureSummaryOnDisk(ctx, summaryMarkdown, sessionMeta)
}

// RemoveSummaryFromDisk deletes the exported copies of a stored document the
// harvester has replaced or removed. Best effort: failures are logged with the
// leftover path. Reached through a structural type assertion, hence the same
// nil guard as EnsureSummaryOnDisk.
func (s *HarvestSummarizer) RemoveSummaryFromDisk(ctx context.Context, summaryMarkdown string, meta harvest.SummaryMeta) {
	if s == nil || s.persister == nil {
		return
	}
	s.persister.RemoveSummaryFromDisk(ctx, summaryMarkdown, s.sessionMeta(meta))
}

func (s *HarvestSummarizer) sessionMeta(meta harvest.SummaryMeta) SessionMetadata {
	return SessionMetadata{
		Source:        Source(meta.Source),
		SessionID:     meta.SessionID,
		Title:         meta.Title,
		Agent:         meta.Agent,
		ProjectPath:   meta.ProjectPath,
		CreatedAt:     meta.CreatedAt,
		Duration:      meta.Duration,
		ParentID:      meta.ParentID,
		Branch:        meta.Branch,
		Cwd:           meta.Cwd,
		Tags:          meta.Tags,
		WorkspaceHash: meta.WorkspaceHash,
	}
}

// PrepareSummary runs the summarization pipeline without touching the store,
// so a caller can produce every summary of a reconciliation first and commit
// them together.
func (s *HarvestSummarizer) PrepareSummary(ctx context.Context, content string, meta harvest.SummaryMeta) (string, error) {
	s.logger.Info().
		Str("session_id", meta.SessionID).
		Str("source", meta.Source).
		Str("title", meta.Title).
		Int("content_len", len(content)).
		Msg("summarize: starting summarization")
	summary, err := s.pipeline.Summarize(ctx, content, s.sessionMeta(meta))
	if err != nil {
		s.logger.Error().Err(err).Str("session_id", meta.SessionID).Msg("summarize: pipeline failed")
		return "", fmt.Errorf("summarize: %w", err)
	}
	s.logger.Info().Str("session_id", meta.SessionID).Int("summary_len", len(summary)).Msg("summarize: pipeline done")
	return summary, nil
}

// PersistPreparedInTx stores a summary produced by PrepareSummary inside tx
// and returns the side effects to run after the caller's commit.
func (s *HarvestSummarizer) PersistPreparedInTx(ctx context.Context, tx *sql.Tx, summary string, meta harvest.SummaryMeta) (func(), error) {
	return s.persister.SaveInTx(ctx, tx, summary, s.sessionMeta(meta))
}

func (s *HarvestSummarizer) SummarizeAndPersist(ctx context.Context, content string, meta harvest.SummaryMeta) error {
	summary, err := s.PrepareSummary(ctx, content, meta)
	if err != nil {
		return err
	}
	return s.persister.Save(ctx, summary, s.sessionMeta(meta))
}
