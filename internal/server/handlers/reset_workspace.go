package handlers

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/watcher"
	"github.com/rs/zerolog"
)

type ResetWorkspaceQuerier interface {
	CountDocumentsByWorkspace(ctx context.Context, workspaceHash string) (int64, error)
	DeleteDocumentsByWorkspace(ctx context.Context, workspaceHash string) error
	DeleteGraphEdgesByWorkspace(ctx context.Context, workspaceHash string) error
	DeleteAllFunctionFlowcharts(ctx context.Context, workspaceHash string) error
	DeleteCodeSummarizationUsageByWorkspace(ctx context.Context, workspaceHash string) error
	DeleteCodeSummarizationFailuresByWorkspace(ctx context.Context, workspaceHash string) error
}

type resetWorkspaceTxBeginner interface {
	BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error)
}

// WorkspaceResetter runs a workspace wipe while none of its own writers for
// that workspace runs, then forgets the workspace's in-memory state so the
// next scan re-indexes it (#782). *watcher.Watcher satisfies it, a nil one
// included (serve-only mode).
type WorkspaceResetter interface {
	ResetWorkspace(ctx context.Context, workspaceHash string, wipe func(context.Context) error) error
}

type resetWorkspaceRequest struct {
	Workspace string `json:"workspace"`
}

type resetWorkspaceResponse struct {
	DeletedDocuments int64  `json:"deleted_documents"`
	Workspace        string `json:"workspace"`
}

// ResetWorkspace godoc
// @Summary      Delete all documents in a workspace
// @Description  Deletes all documents, graph edges, flowcharts and code-summarization data for a workspace without removing the workspace registration itself
// @Tags         workspaces
// @Accept       json
// @Produce      json
// @Param        request body resetWorkspaceRequest true "Workspace to reset"
// @Success      200 {object} resetWorkspaceResponse
// @Failure      400 {object} map[string]string
// @Failure      500 {object} map[string]string
// @Router       /api/v1/reset-workspace [post]
func ResetWorkspace(q ResetWorkspaceQuerier, db resetWorkspaceTxBeginner, fw WorkspaceResetter, logger zerolog.Logger) echo.HandlerFunc {
	return func(c echo.Context) error {
		var req resetWorkspaceRequest
		if err := c.Bind(&req); err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "invalid request body")
		}
		if req.Workspace == "" {
			return echo.NewHTTPError(http.StatusBadRequest, "workspace is required")
		}

		var count int64
		wipe := func(ctx context.Context) error {
			n, err := q.CountDocumentsByWorkspace(ctx, req.Workspace)
			if err != nil {
				logger.Error().Err(err).Str("workspace", req.Workspace).Msg("count documents failed")
				return echo.NewHTTPError(http.StatusInternalServerError, "failed to count documents")
			}
			count = n
			if db == nil {
				return wipeWorkspace(ctx, q, req.Workspace, logger)
			}
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				logger.Error().Err(err).Str("workspace", req.Workspace).Msg("begin transaction failed")
				return echo.NewHTTPError(http.StatusInternalServerError, "failed to begin transaction")
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM pending_export_removals WHERE workspace_hash = $1`, req.Workspace); err != nil {
				_ = tx.Rollback()
				logger.Error().Err(err).Str("workspace", req.Workspace).Msg("delete pending export removals failed")
				return echo.NewHTTPError(http.StatusInternalServerError, "failed to clear pending export removals")
			}
			// Inside a tx a failed statement aborts it, so every failure rolls
			// back and surfaces the real error (issue #714).
			if err := wipeWorkspace(ctx, sqlc.New(tx), req.Workspace, logger); err != nil {
				_ = tx.Rollback()
				return err
			}
			if err := tx.Commit(); err != nil {
				logger.Error().Err(err).Str("workspace", req.Workspace).Msg("commit transaction failed")
				return echo.NewHTTPError(http.StatusInternalServerError, "failed to commit transaction")
			}
			return nil
		}

		ctx := c.Request().Context()
		var err error
		if fw != nil {
			err = fw.ResetWorkspace(ctx, req.Workspace, wipe)
		} else {
			err = wipe(ctx)
		}
		if err != nil {
			if errors.Is(err, watcher.ErrResetBusy) {
				return echo.NewHTTPError(http.StatusServiceUnavailable, "workspace reset is busy; retry")
			}
			return err
		}

		reqLog := LoggerFromCtx(c, logger)
		reqLog.Info().
			Str("workspace", req.Workspace).
			Int64("deleted_documents", count).
			Bool("transactional", db != nil).
			Msg("workspace reset")

		return c.JSON(http.StatusOK, resetWorkspaceResponse{
			DeletedDocuments: count,
			Workspace:        req.Workspace,
		})
	}
}

// wipeWorkspace deletes a workspace's documents (chunks cascade), graph edges
// and flowcharts (no FK to documents, #535) and code-summarization data.
func wipeWorkspace(ctx context.Context, q ResetWorkspaceQuerier, workspaceHash string, logger zerolog.Logger) error {
	steps := []struct {
		run func(context.Context, string) error
		msg string
	}{
		{q.DeleteDocumentsByWorkspace, "delete documents"},
		{q.DeleteGraphEdgesByWorkspace, "delete graph edges"},
		{q.DeleteAllFunctionFlowcharts, "delete flowcharts"},
		{q.DeleteCodeSummarizationUsageByWorkspace, "cleanup code summarization usage"},
		{q.DeleteCodeSummarizationFailuresByWorkspace, "cleanup code summarization failures"},
	}
	for _, s := range steps {
		if err := s.run(ctx, workspaceHash); err != nil {
			logger.Error().Err(err).Str("workspace", workspaceHash).Msg(s.msg + " failed")
			return echo.NewHTTPError(http.StatusInternalServerError, "failed to "+s.msg)
		}
	}
	return nil
}

var _ ResetWorkspaceQuerier = (*sqlc.Queries)(nil)
