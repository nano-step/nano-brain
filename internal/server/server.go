// Package server handles HTTP API serving.
package server

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/labstack/echo/v4"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nano-brain/nano-brain/internal/config"
	"github.com/nano-brain/nano-brain/internal/embed"
	"github.com/nano-brain/nano-brain/internal/eventbus"
	"github.com/nano-brain/nano-brain/internal/graph"
	"github.com/nano-brain/nano-brain/internal/links"
	internalmcp "github.com/nano-brain/nano-brain/internal/mcp"
	"github.com/nano-brain/nano-brain/internal/search"
	"github.com/nano-brain/nano-brain/internal/search/hyde"
	"github.com/nano-brain/nano-brain/internal/search/preprocess"
	"github.com/nano-brain/nano-brain/internal/search/reranking"
	"github.com/nano-brain/nano-brain/internal/server/handlers"
	"github.com/nano-brain/nano-brain/internal/storage"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/telemetry"
	"github.com/nano-brain/nano-brain/internal/watcher"
	"github.com/rs/zerolog"
)

// PoolChecker is the consumer-side interface for database health checks.
type PoolChecker interface {
	Ping(ctx context.Context) error
}

const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 120 * time.Second
)

type Server struct {
	echo           *echo.Echo
	pool           PoolChecker
	db             *sql.DB
	queries        *sqlc.Queries
	watcher        *watcher.Watcher
	embedQueue     *embed.Queue
	embedder       embed.Embedder
	searchService  *search.SearchService
	mcpServer      *mcpsdk.Server
	recorder       *telemetry.Recorder
	cleanupCancel  context.CancelFunc
	harvestMu         sync.RWMutex
	harvestRunner     handlers.HarvestRunner
	summarizeMu       sync.RWMutex
	summarizer        handlers.SummarizeSummarizer
	codeSummarizeMu   sync.RWMutex
	codeSummarizer    handlers.CodeSummarizer
	flowMaterializeMu sync.RWMutex
	flowMaterializer  handlers.FlowMaterializer
	configMu          sync.RWMutex
	fullCfg        *config.Config
	// startupCfg is an immutable snapshot of the file-backed config the
	// process started with, captured once in New and never written again.
	// Restart-required reload diffs run against it instead of fullCfg:
	// applyReloadedConfig replaces fullCfg wholesale, so without a pinned
	// baseline a mixed reload (reloadable + restart-required in one edit)
	// would make subsequent reloads diff against the already-absorbed file
	// state and launder the still-pending restart warning away (#760).
	startupCfg     *config.Config
	configPath     string
	logger         zerolog.Logger
	cfg            config.ServerConfig
	embedCfg       config.EmbeddingConfig
	searchCfg      config.SearchConfig
	harvesterCfg   config.HarvesterConfig
	telemetryCfg   config.TelemetryConfig
	intervalsCfg   config.IntervalsConfig
	version          string
	startTime        time.Time
	migrationVersion int64
	harvestStatus  handlers.HarvestStatusSnapshot
	healthHandler  *handlers.Health
	statsHandler   *handlers.StatsHandler
	linkResolver       handlers.LinkResolver
	linkExtractor      handlers.LinkExtractor
	concreteLinkRes    *links.Resolver
	concreteLinkExt    *links.Extractor
	eventBus           *eventbus.Bus
	graphRegistry      *graph.Registry
}

func New(fullCfg *config.Config, configPath string, pool PoolChecker, db *sql.DB, queries *sqlc.Queries, fw *watcher.Watcher, eq *embed.Queue, embedder embed.Embedder, bus *eventbus.Bus, logger zerolog.Logger, version string, migrationVersion int64, graphReg *graph.Registry) *Server {
	e := echo.New()
	e.HideBanner = true
	e.HidePort = true
	// No ReadTimeout/WriteTimeout: /sse, /api/v1/events and long MCP calls
	// stream for longer than any fixed deadline.
	e.Server.ReadHeaderTimeout = readHeaderTimeout
	e.Server.IdleTimeout = idleTimeout

	var ss *search.SearchService
	if queries != nil {
		ss = search.NewSearchService(storage.SearchQueries{Queries: queries}, embedder, fullCfg.Search, logger)
		ss.SetPageRankLoader(search.NewSQLPageRankLoader(queries))
		ss.SetEntityQuerier(queries)
		// Create and inject preprocessor if enabled
		if fullCfg.Search.QueryPreprocessing.Enabled && queries != nil {
			preprocessor := preprocess.NewPreprocessor(fullCfg.Search.QueryPreprocessing, logger)
			ss.SetPreprocessor(preprocessor)
		}
		// Create and inject HyDE generator if enabled
		if fullCfg.Search.HyDE.Enabled {
			hg := hyde.NewGenerator(fullCfg.Search.HyDE, logger)
			hg.SetContextHints(fullCfg.Search.HyDE.ContextHints)
			ss.SetHydeGenerator(hg)
		}
		// Create and inject reranker if enabled
		if fullCfg.Search.Reranking.Enabled {
			rr := reranking.NewReranker(fullCfg.Search.Reranking, logger)
			ss.SetReranker(rr)
		}
	}

	mcpServer := internalmcp.NewMCPServer(version)

	var eqInfo internalmcp.EmbedQueueInfo
	if eq != nil {
		eqInfo = eq
	}
	mcpAdapter := internalmcp.NewAdapter(queries, db, embedder, ss, eqInfo, fullCfg.Embedding, fullCfg.Search, fullCfg.Flow, pool, logger)
	internalmcp.RegisterTools(mcpServer, mcpAdapter)

	var rec *telemetry.Recorder
	if queries != nil {
		rec = telemetry.NewRecorder(queries, logger)
	}

	var linkRes handlers.LinkResolver
	var linkExt handlers.LinkExtractor
	var concRes *links.Resolver
	var concExt *links.Extractor
	if queries != nil {
		adapter := &sqlcLinksAdapter{q: queries}
		concRes = links.NewResolver(adapter)
		concExt = links.NewExtractor(adapter, concRes, nil)
		linkRes = concRes
		linkExt = concExt
	}

	// The startup snapshot must not alias the caller's struct: the copy
	// keeps the startup scalar values even if the caller later mutates the
	// original, and the two slice fields the restart diff reads are cloned
	// so an in-place slice edit cannot rewrite history either. Everything
	// else in Config is treated as immutable after Load across the
	// codebase, so the remaining shared references are safe by convention.
	startup := *fullCfg
	startup.Server.AllowedHosts = slices.Clone(startup.Server.AllowedHosts)
	startup.Harvester.ClaudeCode.SessionDirs = slices.Clone(startup.Harvester.ClaudeCode.SessionDirs)

	s := &Server{
		echo:           e,
		pool:           pool,
		db:             db,
		queries:        queries,
		watcher:        fw,
		embedQueue:     eq,
		embedder:       embedder,
		searchService:  ss,
		mcpServer:      mcpServer,
		recorder:       rec,
		fullCfg:        fullCfg,
		startupCfg:     &startup,
		configPath:     configPath,
		logger:         logger,
		cfg:            fullCfg.Server,
		embedCfg:       fullCfg.Embedding,
		searchCfg:      fullCfg.Search,
		harvesterCfg:   fullCfg.Harvester,
		telemetryCfg:   fullCfg.Telemetry,
		intervalsCfg:   fullCfg.Intervals,
		version:          version,
		startTime:        time.Now(),
		migrationVersion: migrationVersion,
		linkResolver:       linkRes,
		linkExtractor:      linkExt,
		concreteLinkRes:    concRes,
		concreteLinkExt:    concExt,
		eventBus:           bus,
		graphRegistry:      graphReg,
	}

	registerMiddleware(s)
	registerRoutes(s)

	if queries != nil {
		cleanupCtx, cancel := context.WithCancel(context.Background())
		s.cleanupCancel = cancel
		go s.runTelemetryCleanup(cleanupCtx)
	}

	return s
}

// Start begins serving HTTP requests. Blocks until an error occurs.
func (s *Server) Start() error {
	addr := fmt.Sprintf("%s:%d", s.cfg.Host, s.cfg.Port)
	s.logger.Info().Str("addr", addr).Msg("HTTP server listening")
	return s.echo.Start(addr)
}

// Shutdown gracefully shuts down the HTTP server.
func (s *Server) Shutdown(ctx context.Context) error {
	if s.cleanupCancel != nil {
		s.cleanupCancel()
	}
	return s.echo.Shutdown(ctx)
}

// ServeHTTP implements http.Handler for testing.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.echo.ServeHTTP(w, r)
}

// Echo returns the underlying Echo instance (for test route injection).
func (s *Server) Echo() *echo.Echo {
	return s.echo
}

// SetAgentNotice adds a message to the MCP instructions of every client that
// connects from now on.
func (s *Server) SetAgentNotice(notice func() string) {
	internalmcp.AddNotice(s.mcpServer, notice)
}

func (s *Server) SetHarvestRunner(r handlers.HarvestRunner) {
	s.harvestMu.Lock()
	s.harvestRunner = r
	s.harvestMu.Unlock()
}

func (s *Server) getHarvestRunner() handlers.HarvestRunner {
	s.harvestMu.RLock()
	defer s.harvestMu.RUnlock()
	return s.harvestRunner
}

func (s *Server) SetHarvestStatus(mode, dbRoot, dbPath, sessionDir string, dbCount int) {
	s.harvestStatus = handlers.HarvestStatusSnapshot{
		Mode:       mode,
		DBRoot:     dbRoot,
		DBPath:     dbPath,
		SessionDir: sessionDir,
		DBCount:    dbCount,
	}
	if s.healthHandler != nil {
		s.healthHandler.SetHarvestStatus(s.harvestStatus)
	}
	if s.statsHandler != nil {
		s.statsHandler.SetHarvestStatus(s.harvestStatus)
	}
}

func (s *Server) SetSummarizer(sum handlers.SummarizeSummarizer) {
	s.summarizeMu.Lock()
	defer s.summarizeMu.Unlock()
	s.summarizer = sum
}

func (s *Server) getSummarizer() handlers.SummarizeSummarizer {
	s.summarizeMu.RLock()
	defer s.summarizeMu.RUnlock()
	return s.summarizer
}

func (s *Server) SetCodeSummarizer(cs handlers.CodeSummarizer) {
	s.codeSummarizeMu.Lock()
	defer s.codeSummarizeMu.Unlock()
	s.codeSummarizer = cs
}

func (s *Server) getCodeSummarizer() handlers.CodeSummarizer {
	s.codeSummarizeMu.RLock()
	defer s.codeSummarizeMu.RUnlock()
	return s.codeSummarizer
}

func (s *Server) SetFlowMaterializer(fm handlers.FlowMaterializer) {
	s.flowMaterializeMu.Lock()
	defer s.flowMaterializeMu.Unlock()
	s.flowMaterializer = fm
}

func (s *Server) getFlowMaterializer() handlers.FlowMaterializer {
	s.flowMaterializeMu.RLock()
	defer s.flowMaterializeMu.RUnlock()
	return s.flowMaterializer
}

// EventBus returns the server's event bus for producer wiring. May be nil.
func (s *Server) EventBus() *eventbus.Bus {
	return s.eventBus
}

// LinkDeps returns the concrete link resolver and extractor for wiring into
// external components (e.g. summarize.Persister). Both may be nil.
func (s *Server) LinkDeps() (*links.Resolver, *links.Extractor) {
	return s.concreteLinkRes, s.concreteLinkExt
}

// SetHarvesterConfig records the effective startup harvester configuration.
// It is separate from the file-backed full config so runtime auto-detection
// does not make an unchanged YAML reload look like a restart-required edit.
func (s *Server) SetHarvesterConfig(cfg config.HarvesterConfig) {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	s.harvesterCfg = cfg
}

func (s *Server) getHealthCfg() (config.HarvesterConfig, config.IntervalsConfig) {
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	return s.harvesterCfg, s.intervalsCfg
}

func (s *Server) currentConfig() *config.Config {
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	cp := *s.fullCfg
	return &cp
}

func (s *Server) runTelemetryCleanup(ctx context.Context) {
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.configMu.RLock()
			days := s.telemetryCfg.RetentionDays
			s.configMu.RUnlock()

			result, err := s.queries.CleanupTelemetryLogs(ctx, int32(days))
			if err != nil {
				s.logger.Warn().Err(err).Msg("telemetry cleanup failed")
				continue
			}
			if n, _ := result.RowsAffected(); n > 0 {
				s.logger.Info().Int64("deleted", n).Int("retention_days", days).Msg("telemetry logs cleaned up")
			}
		}
	}
}

func (s *Server) applyReloadedConfig(newCfg *config.Config, _ *config.ReloadResult) {
	s.configMu.Lock()
	defer s.configMu.Unlock()

	s.fullCfg = newCfg
	s.searchCfg = newCfg.Search

	if s.searchService != nil {
		s.searchService.UpdateConfig(newCfg.Search)
		rr := reranking.NewReranker(newCfg.Search.Reranking, s.logger)
		s.searchService.SetReranker(rr)
		if newCfg.Search.HyDE.Enabled {
			hg := hyde.NewGenerator(newCfg.Search.HyDE, s.logger)
			hg.SetContextHints(newCfg.Search.HyDE.ContextHints)
			s.searchService.SetHydeGenerator(hg)
		}
	}

	level, err := zerolog.ParseLevel(newCfg.Logging.Level)
	if err == nil {
		zerolog.SetGlobalLevel(level)
	}
}
