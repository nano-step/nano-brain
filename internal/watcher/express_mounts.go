package watcher

import (
	"context"
	"path/filepath"

	"github.com/nano-brain/nano-brain/internal/graph"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
)

func isScriptFile(path string) bool {
	switch filepath.Ext(path) {
	case ".js", ".jsx", ".ts", ".tsx":
		return true
	}
	return false
}

// markExpressBackfill reports true the first time it is called for a
// workspace in this process.
func (w *Watcher) markExpressBackfill(workspaceHash string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.expressBackfilled[workspaceHash] {
		return false
	}
	if w.expressBackfilled == nil {
		w.expressBackfilled = make(map[string]bool)
	}
	w.expressBackfilled[workspaceHash] = true
	return true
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
	hasRegistrations, hasScriptRoutes := false, false
	for rows.Next() {
		var ge sqlc.GraphEdgeView
		if err := rows.Scan(&ge.SourceNode, &ge.TargetNode, &ge.EdgeType, &ge.SourceFile, &ge.Metadata); err != nil {
			rows.Close()
			log.Warn().Err(err).Msg("express mounts: scan edge failed")
			return
		}
		e := sqlcGraphEdgeToGraphEdge(ge)
		edges = append(edges, e)
		switch e.Kind {
		case graph.EdgeContains:
			hasRegistrations = true
		case graph.EdgeHTTP:
			hasScriptRoutes = hasScriptRoutes || isScriptFile(e.SourceFile)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		log.Warn().Err(err).Msg("express mounts: read edges failed")
		return
	}
	rows.Close()

	// Workspaces indexed before registrations existed skip unchanged files, so
	// they have routes but no aggregates. Re-extract once per process.
	if !hasRegistrations && hasScriptRoutes && w.markExpressBackfill(workspaceHash) {
		log.Info().Msg("express mounts: re-extracting graph edges for pre-existing routes")
		w.ReextractEdgesForWorkspace(ctx, workspaceHash)
		return
	}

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
	for _, group := range [][]graph.Edge{res.MountUpdates, res.Routes, res.Joins, res.FileLinks} {
		for _, e := range group {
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
