package watcher

import (
	"context"
	"encoding/json"
	"time"

	"github.com/nano-brain/nano-brain/internal/graph"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
)

const insertDerivedEdgeSQL = `INSERT INTO graph_edges (workspace_id, source_node_id, target_node_id, edge_type, source_file_id, metadata)
VALUES (
    ensure_workspace_short_id($1::text),
    intern_graph_node($2::text),
    intern_graph_node($3::text),
    $4,
    intern_graph_node($5::text),
    $6
)
ON CONFLICT (workspace_id, source_node_id, target_node_id, edge_type) DO NOTHING`

// expressExtractionVersion is bumped whenever the Express extractor starts
// emitting data an older index lacks. A workspace whose recorded version is
// behind gets one full re-extraction, since unchanged files skip extraction
// and mount-only files leave no legacy edge to detect them by.
const (
	expressExtractionVersion = 1
	expressVersionFile       = "<express-extraction-version>"
	expressVersionKind       = "express_extraction_version"
)

// A failed upgrade is retried with exponential backoff: base, 2*base, 4*base
// ... capped at expressBackfillMax. Variables so tests can shorten them.
var (
	expressBackfillRetry = time.Minute
	expressBackfillMax   = time.Hour
)

// expressBackfillDelay is how long to wait before the next attempt after the
// given number of consecutive failed attempts.
func expressBackfillDelay(failures int) time.Duration {
	d := expressBackfillRetry
	for i := 1; i < failures && d < expressBackfillMax; i++ {
		d *= 2
	}
	if d > expressBackfillMax {
		d = expressBackfillMax
	}
	return d
}

// maxReextractFailureSample caps how many failed paths a full re-extraction
// keeps and logs; the total is counted separately.
const maxReextractFailureSample = 20

type expressBackfillState struct {
	last     time.Time
	failures int
	running  bool
	canceled bool
	cancel   context.CancelFunc
	done     chan struct{}
}

const recordExpressVersionSQL = `INSERT INTO graph_edges (workspace_id, source_node_id, target_node_id, edge_type, source_file_id, metadata)
VALUES (
    ensure_workspace_short_id($1::text),
    intern_graph_node($2::text),
    intern_graph_node($3::text),
    'contains',
    intern_graph_node($2::text),
    $4
)
ON CONFLICT (workspace_id, source_node_id, target_node_id, edge_type) DO UPDATE
    SET metadata = EXCLUDED.metadata`

// expressVersionCurrent reports whether the workspace was fully extracted at
// the current Express extraction version. A lookup error counts as current so
// a database hiccup never triggers a full re-extraction.
func (w *Watcher) expressVersionCurrent(ctx context.Context, workspaceHash string) bool {
	var n int
	err := w.db.QueryRowContext(ctx,
		`SELECT count(*) FROM graph_edge_views
		 WHERE workspace_hash = $1 AND edge_type = 'contains' AND source_file = $2
		   AND (metadata->>'version')::int >= $3`,
		workspaceHash, expressVersionFile, expressExtractionVersion).Scan(&n)
	return err != nil || n > 0
}

const clearExpressVersionSQL = `DELETE FROM graph_edges ge USING graph_nodes sf
WHERE ge.workspace_id = resolve_workspace_short_id($1)
  AND ge.source_file_id = sf.id
  AND sf.node_key = $2`

// expressDrainTimeout bounds how long a reset waits for a cancelled backfill
// to exit. A run only holds the reset up while it is inside its short marker
// write (an extractor stuck without honoring ctx cannot reach that write once
// ctx is cancelled), so the bound is a safety net. Variable so tests can
// shorten it.
var expressDrainTimeout = 30 * time.Second

// expressWriteTimeout bounds the marker INSERT and DELETE. They ignore the
// cancellation of the run (a reset must not abort a started INSERT) but must
// not hang the watcher or shutdown on an unavailable database.
var expressWriteTimeout = 10 * time.Second

// beforeExpressVersionWrite is a test seam called between the cancellation
// check and the marker write of a full re-extraction.
var beforeExpressVersionWrite func()

// recordExpressExtraction stores the current version after a complete
// re-extraction of an Express workspace. The write ignores cancellation of
// ctx: it is one short statement, so it either did not start or finished
// before a reset that cancelled the run has drained it, and the reset then
// removes the marker (clearExpressExtraction).
func (w *Watcher) recordExpressExtraction(ctx context.Context, workspaceHash string) {
	if w.db == nil || !w.workspaceHasExpress(workspaceHash) {
		return
	}
	meta, _ := json.Marshal(map[string]any{"kind": expressVersionKind, "version": expressExtractionVersion})
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), expressWriteTimeout)
	defer cancel()
	if _, err := w.db.ExecContext(wctx, recordExpressVersionSQL,
		workspaceHash, expressVersionFile, expressVersionFile+"::express", meta); err != nil {
		w.logger.Warn().Err(err).Str("workspace", workspaceHash).Msg("express mounts: record extraction version failed")
	}
}

// clearExpressExtraction removes the recorded extraction version, so the next
// pass re-extracts the workspace.
func (w *Watcher) clearExpressExtraction(ctx context.Context, workspaceHash string) {
	if w.db == nil {
		return
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), expressWriteTimeout)
	defer cancel()
	if _, err := w.db.ExecContext(wctx, clearExpressVersionSQL, workspaceHash, expressVersionFile); err != nil {
		w.logger.Warn().Err(err).Str("workspace", workspaceHash).Msg("express mounts: clear extraction version failed")
	}
}

// beginExpressBackfill claims the upgrade for a workspace. It reports false
// when another run is in flight or the backoff of the last failure has not
// elapsed, so callers skip instead of overlapping a second full re-extraction.
func (w *Watcher) beginExpressBackfill(workspaceHash string) (*expressBackfillState, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.expressBackfill == nil {
		w.expressBackfill = make(map[string]*expressBackfillState)
	}
	st := w.expressBackfill[workspaceHash]
	if st == nil {
		st = &expressBackfillState{}
		w.expressBackfill[workspaceHash] = st
	}
	if st.running || (st.failures > 0 && time.Since(st.last) < expressBackfillDelay(st.failures)) {
		return nil, false
	}
	st.running = true
	st.canceled = false
	st.cancel = nil
	st.done = make(chan struct{})
	return st, true
}

// attachExpressBackfillCancel hands the claimed run its cancel function. A
// reset that arrived before this call has already marked the run canceled.
func (w *Watcher) attachExpressBackfillCancel(st *expressBackfillState, cancel context.CancelFunc) {
	w.mu.Lock()
	defer w.mu.Unlock()
	st.cancel = cancel
	if st.canceled {
		cancel()
	}
}

// cancelExpressBackfillLocked cancels the workspace's in-flight run, if any,
// and returns a channel closed when that run has finished. Caller holds w.mu.
func (w *Watcher) cancelExpressBackfillLocked(workspaceHash string) <-chan struct{} {
	st := w.expressBackfill[workspaceHash]
	if st == nil || !st.running {
		return nil
	}
	st.canceled = true
	if st.cancel != nil {
		st.cancel()
	}
	return st.done
}

// dropExpressBackfillLocked forgets a workspace that was removed: its run is
// cancelled and its entry deleted, so the run's completion changes nothing.
// Caller holds w.mu.
func (w *Watcher) dropExpressBackfillLocked(workspaceHash string) {
	w.cancelExpressBackfillLocked(workspaceHash)
	delete(w.expressBackfill, workspaceHash)
}

// finishExpressBackfill records the outcome of the run that claimed st and
// returns the delay before the next attempt (0 when complete). A workspace
// unwatched mid-run no longer maps to st, so that stale completion changes no
// backoff state.
func (w *Watcher) finishExpressBackfill(workspaceHash string, st *expressBackfillState, complete bool) time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	st.running = false
	st.cancel = nil
	if st.done != nil {
		close(st.done)
		st.done = nil
	}
	if w.expressBackfill[workspaceHash] != st {
		return 0
	}
	if complete {
		delete(w.expressBackfill, workspaceHash)
		return 0
	}
	st.failures++
	st.last = time.Now()
	return expressBackfillDelay(st.failures)
}

// upgradeExpressExtraction runs the one-off full re-extraction for a workspace
// behind the current version. The version is recorded only by a complete run
// (see reextractEdges), so a failed or partial attempt is retried on a later
// pass, with exponential backoff between attempts (expressBackfillDelay). Only
// one run per workspace is in flight at a time.
func (w *Watcher) upgradeExpressExtraction(ctx context.Context, workspaceHash string) {
	if w.expressVersionCurrent(ctx, workspaceHash) {
		return
	}
	st, ok := w.beginExpressBackfill(workspaceHash)
	if !ok {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w.attachExpressBackfillCancel(st, cancel)

	w.logger.Info().Str("workspace", workspaceHash).Msg("express mounts: re-extracting graph edges for the Express extraction upgrade")
	finished := false
	defer func() {
		if !finished {
			w.finishExpressBackfill(workspaceHash, st, false)
		}
	}()
	res := w.reextractEdges(ctx, workspaceHash)
	finished = true
	next := w.finishExpressBackfill(workspaceHash, st, res.Complete)
	if res.Complete {
		return
	}
	w.logger.Warn().Str("workspace", workspaceHash).Int("failed_files", res.FailedCount).Dur("retry_in", next).
		Msg("express mounts: re-extraction incomplete, will retry")
}

func (w *Watcher) workspaceHasExpress(workspaceHash string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, col := range w.collections {
		if col.workspaceHash != workspaceHash {
			continue
		}
		for _, fw := range col.detectedFrameworks {
			if fw == "express" {
				return true
			}
		}
	}
	return false
}

// resolveExpressMounts composes Express mount prefixes across files and joins
// http_call edges to route keys (#769). It is a workspace-level pass: it
// deletes every edge it wrote earlier (tagged with graph.ExpressMountMarker)
// and rebuilds them in one transaction, so a changed prefix in the app file
// is picked up even though the route file was not re-extracted. It must run
// after resolveRubyCrossFileCalls, which deletes all reconcile edges.
func (w *Watcher) resolveExpressMounts(ctx context.Context, workspaceHash string) {
	if w.db == nil || !w.workspaceHasExpress(workspaceHash) {
		return
	}
	log := w.logger.With().Str("workspace", workspaceHash).Logger()

	w.upgradeExpressExtraction(ctx, workspaceHash)

	rows, err := w.db.QueryContext(ctx,
		`SELECT source_node, target_node, edge_type, source_file, metadata
		 FROM graph_edge_views
		 WHERE workspace_hash = $1 AND (
		       edge_type = 'http'
		    OR (edge_type = 'integration' AND metadata->>'kind' = 'http_call')
		    OR (edge_type = 'contains' AND metadata->>'kind' = $2))`, workspaceHash, graph.ExpressRegistrationsKind)
	if err != nil {
		log.Warn().Err(err).Msg("express mounts: list edges failed")
		return
	}
	var edges []graph.Edge
	for rows.Next() {
		var ge sqlc.GraphEdgeView
		if err := rows.Scan(&ge.SourceNode, &ge.TargetNode, &ge.EdgeType, &ge.SourceFile, &ge.Metadata); err != nil {
			rows.Close()
			log.Warn().Err(err).Msg("express mounts: scan edge failed")
			return
		}
		e := sqlcGraphEdgeToGraphEdge(ge)
		edges = append(edges, e)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		log.Warn().Err(err).Msg("express mounts: read edges failed")
		return
	}
	rows.Close()

	res := graph.ResolveExpressMounts(edges)

	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		log.Warn().Err(err).Msg("express mounts: tx begin failed")
		return
	}
	defer tx.Rollback() //nolint:errcheck

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM graph_edges WHERE workspace_id = resolve_workspace_short_id($1) AND metadata->>'derived' = $2`,
		workspaceHash, graph.ExpressMountMarker); err != nil {
		log.Warn().Err(err).Msg("express mounts: delete derived edges failed")
		return
	}

	tq := sqlc.New(tx)
	for _, e := range res.MountUpdates {
		meta, _ := buildEdgeMetadata(e)
		if err := tq.UpsertGraphEdge(ctx, sqlc.UpsertGraphEdgeParams{
			WorkspaceHash: workspaceHash,
			SourceNode:    e.SourceNode,
			TargetNode:    e.TargetNode,
			EdgeType:      string(e.Kind),
			SourceFile:    e.SourceFile,
			Metadata:      meta,
		}); err != nil {
			log.Warn().Err(err).Str("edge", e.SourceNode+"->"+e.TargetNode).Msg("express mounts: upsert failed")
			return
		}
	}
	// Derived rows never overwrite an edge another extractor owns: the identity
	// (workspace, source, target, type) ignores the source file, so on a clash
	// the real edge, its metadata and its owner file stay as they are.
	for _, group := range [][]graph.Edge{res.Routes, res.Joins, res.FileLinks} {
		for _, e := range group {
			meta, _ := buildEdgeMetadata(e)
			if _, err := tx.ExecContext(ctx, insertDerivedEdgeSQL,
				workspaceHash, e.SourceNode, e.TargetNode, string(e.Kind), e.SourceFile, meta); err != nil {
				log.Warn().Err(err).Str("edge", e.SourceNode+"->"+e.TargetNode).Msg("express mounts: insert failed")
				return
			}
		}
	}
	if err := tx.Commit(); err != nil {
		log.Warn().Err(err).Msg("express mounts: tx commit failed")
		return
	}
	log.Info().
		Int("routes", len(res.Routes)).
		Int("joins", len(res.Joins)).
		Int("file_links", len(res.FileLinks)).
		Int("mount_flags", len(res.MountUpdates)).
		Msg("express mount resolution complete")
}
