package handlers

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/nano-brain/nano-brain/internal/config"
	"github.com/rs/zerolog"
)

type PoolChecker interface {
	Ping(ctx context.Context) error
}

type EmbedQueueInfo interface {
	Depth() int
	Capacity() int
	Status() string
	PendingCount() int64
}

type WorkspaceCounter interface {
	CountWorkspaces(ctx context.Context) (int64, error)
}

// HarvestStatusSnapshot is captured at startup and injected via SetHarvestStatus.
type HarvestStatusSnapshot struct {
	Mode       string
	DBRoot     string
	DBPath     string
	SessionDir string
	DBCount    int
}

// deriveOpenCodeMode infers the active harvest mode from config alone — used
// as a fallback when SetHarvestStatus has not been called (e.g. unit tests
// that construct Health directly without going through main.go).
func deriveOpenCodeMode(c config.OpenCodeHarvesterConfig) string {
	if c.DBRoot != "" {
		return "db_root"
	}
	if c.DBPath != "" {
		return "db_path"
	}
	if c.SessionDir != "" {
		return "session_dir"
	}
	return "disabled"
}

type Health struct {
	pool             PoolChecker
	queue            EmbedQueueInfo
	logger           zerolog.Logger
	version          string
	startTime        time.Time
	getCfg           func() (config.HarvesterConfig, config.IntervalsConfig)
	counter          WorkspaceCounter
	embedCfg         config.EmbeddingConfig
	migrationVersion int64
	harvestStatus    HarvestStatusSnapshot
	exportCleanupDB  *sql.DB
	executable       string
}

func (h *Health) SetExportCleanupDB(db *sql.DB) { h.exportCleanupDB = db }

func NewHealth(pool PoolChecker, logger zerolog.Logger, version string, startTime time.Time, queue EmbedQueueInfo, getCfg func() (config.HarvesterConfig, config.IntervalsConfig), counter WorkspaceCounter, embedCfg config.EmbeddingConfig, migrationVersion int64) *Health {
	return &Health{pool: pool, queue: queue, logger: logger, version: version, startTime: startTime, getCfg: getCfg, counter: counter, embedCfg: embedCfg, migrationVersion: migrationVersion, executable: executablePath()}
}

func (h *Health) SetHarvestStatus(s HarvestStatusSnapshot) {
	h.harvestStatus = s
}

func (h *Health) workspaceCount(ctx context.Context) int {
	if h.counter == nil {
		return 0
	}
	n, err := h.counter.CountWorkspaces(ctx)
	if err != nil {
		h.logger.Warn().Err(err).Msg("failed to count workspaces; reporting 0")
		return 0
	}
	return int(n)
}

type healthResponse struct {
	Status         string `json:"status"`
	Ready          bool   `json:"ready"`
	Version        string `json:"version,omitempty"`
	UptimeS        int64  `json:"uptime_s,omitempty"`
	WorkspaceCount int    `json:"workspace_count,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

type harvesterStatusResponse struct {
	PollIntervalSeconds int `json:"poll_interval_seconds"`
	OpenCode            struct {
		Enabled    bool   `json:"enabled"`
		Mode       string `json:"mode"`
		DBRoot     string `json:"db_root,omitempty"`
		DBPath     string `json:"db_path,omitempty"`
		SessionDir string `json:"session_dir,omitempty"`
		DBCount    int    `json:"db_count,omitempty"`
	} `json:"opencode"`
	ClaudeCode struct {
		Enabled     bool     `json:"enabled"`
		SessionDir  string   `json:"session_dir"`
		SessionDirs []string `json:"session_dirs,omitempty"`
	} `json:"claude_code"`
}

type statusResponse struct {
	ExportCleanupPending *int64                  `json:"export_cleanup_pending,omitempty"`
	ExportCleanupStuck   *int64                  `json:"export_cleanup_stuck,omitempty"`
	PGStatus             string                  `json:"pg_status"`
	MigrationVersion     int                     `json:"migration_version"`
	EmbeddingQueueDepth  int                     `json:"embedding_queue_depth"`
	ActiveProvider       string                  `json:"active_provider"`
	WorkspaceCount       int                     `json:"workspace_count"`
	QueueDepth           int                     `json:"queue_depth"`
	QueueCapacity        int                     `json:"queue_capacity"`
	QueueStatus          string                  `json:"queue_status"`
	QueuePending         int64                   `json:"queue_pending"`
	HarvesterStatus      harvesterStatusResponse `json:"harvester_status"`
	Version              string                  `json:"version,omitempty"`
	LaunchdService       string                  `json:"launchd_service,omitempty"`
	PID                  int                     `json:"pid"`
	Executable           string                  `json:"executable"`
}

// Health godoc
// @Summary      Liveness/readiness probe
// @Description  Reports DB connectivity, uptime, and workspace count. Always returns 200 (degraded state is reflected in the body, not the status code).
// @Tags         meta
// @Produce      json
// @Success      200 {object} healthResponse
// @Router       /health [get]
func (h *Health) Health(c echo.Context) error {
	if err := h.pool.Ping(c.Request().Context()); err != nil {
		return c.JSON(http.StatusOK, healthResponse{
			Status: "degraded",
			Ready:  false,
			Reason: "database unreachable",
		})
	}

	return c.JSON(http.StatusOK, healthResponse{
		Status:         "ok",
		Ready:          true,
		Version:        h.version,
		UptimeS:        int64(time.Since(h.startTime).Seconds()),
		WorkspaceCount: h.workspaceCount(c.Request().Context()),
	})
}

// executablePath is read when the server starts: an update replaces the file.
func executablePath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved
	}
	return exe
}

// launchdService returns the name of the launchd job this process was started
// from, which `nano-brain update` needs to restart it. launchd sets "0" or
// "application.<bundle>" for processes started from a terminal or an app.
func launchdService() string {
	name := os.Getenv("XPC_SERVICE_NAME")
	if name == "0" || strings.HasPrefix(name, "application.") {
		return ""
	}
	return name
}

// Status godoc
// @Summary      Detailed server status
// @Description  Reports DB status, migration version, embedding queue depth, and harvester status
// @Tags         meta
// @Produce      json
// @Success      200 {object} statusResponse
// @Router       /api/status [get]
func (h *Health) Status(c echo.Context) error {
	pgStatus := "healthy"
	if err := h.pool.Ping(c.Request().Context()); err != nil {
		pgStatus = "unreachable"
	}

	harvesterCfg, intervalsCfg := h.getCfg()

	harvestStatus := harvesterStatusResponse{
		PollIntervalSeconds: intervalsCfg.SessionPoll,
	}
	mode := h.harvestStatus.Mode
	if mode == "" {
		mode = deriveOpenCodeMode(harvesterCfg.OpenCode)
	}
	harvestStatus.OpenCode.Mode = mode
	harvestStatus.OpenCode.Enabled = mode != "disabled"
	harvestStatus.OpenCode.DBRoot = h.harvestStatus.DBRoot
	if harvestStatus.OpenCode.DBRoot == "" {
		harvestStatus.OpenCode.DBRoot = harvesterCfg.OpenCode.DBRoot
	}
	harvestStatus.OpenCode.DBPath = h.harvestStatus.DBPath
	if harvestStatus.OpenCode.DBPath == "" {
		harvestStatus.OpenCode.DBPath = harvesterCfg.OpenCode.DBPath
	}
	harvestStatus.OpenCode.SessionDir = h.harvestStatus.SessionDir
	if harvestStatus.OpenCode.SessionDir == "" {
		harvestStatus.OpenCode.SessionDir = harvesterCfg.OpenCode.SessionDir
	}
	harvestStatus.OpenCode.DBCount = h.harvestStatus.DBCount
	harvestStatus.ClaudeCode.Enabled = harvesterCfg.ClaudeCode.Enabled
	harvestStatus.ClaudeCode.SessionDir = harvesterCfg.ClaudeCode.SessionDir
	harvestStatus.ClaudeCode.SessionDirs = harvesterCfg.ClaudeCode.SessionDirsResolved()

	resp := statusResponse{
		PGStatus:            pgStatus,
		MigrationVersion:    int(h.migrationVersion),
		EmbeddingQueueDepth: 0,
		ActiveProvider:      h.embedCfg.Provider,
		WorkspaceCount:      h.workspaceCount(c.Request().Context()),
		HarvesterStatus:     harvestStatus,
		Version:             h.version,
		LaunchdService:      launchdService(),
		PID:                 os.Getpid(),
		Executable:          h.executable,
	}

	if h.queue != nil {
		resp.QueueDepth = h.queue.Depth()
		resp.QueueCapacity = h.queue.Capacity()
		resp.QueueStatus = h.queue.Status()
		resp.QueuePending = h.queue.PendingCount()
		resp.EmbeddingQueueDepth = h.queue.Depth()
	}
	if h.exportCleanupDB != nil {
		var pending, stuck int64
		err := h.exportCleanupDB.QueryRowContext(c.Request().Context(), `SELECT count(*) FILTER (WHERE NOT stuck), count(*) FILTER (WHERE stuck) FROM pending_export_removals`).Scan(&pending, &stuck)
		if err != nil {
			h.logger.Warn().Err(err).Msg("failed to count pending export removals")
		} else {
			resp.ExportCleanupPending = &pending
			resp.ExportCleanupStuck = &stuck
		}
	}

	return c.JSON(http.StatusOK, resp)
}

type versionResponse struct {
	Version          string `json:"version"`
	MigrationVersion int    `json:"migration_version"`
	APIMin           int    `json:"api_min"`
	APIMax           int    `json:"api_max"`
}

// Version godoc
// @Summary      Server and migration version
// @Description  Reports the running server version, migration version, and supported API range
// @Tags         meta
// @Produce      json
// @Success      200 {object} versionResponse
// @Router       /api/version [get]
func (h *Health) Version(c echo.Context) error {
	return c.JSON(http.StatusOK, versionResponse{
		Version:          h.version,
		MigrationVersion: int(h.migrationVersion),
		APIMin:           1,
		APIMax:           1,
	})
}
