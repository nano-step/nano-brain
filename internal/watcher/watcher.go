package watcher

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"encoding/json"

	"github.com/fsnotify/fsnotify"
	"github.com/google/uuid"
	"github.com/nano-brain/nano-brain/internal/chunker"
	"github.com/nano-brain/nano-brain/internal/config"
	"github.com/nano-brain/nano-brain/internal/embed"
	"github.com/nano-brain/nano-brain/internal/eventbus"
	"github.com/nano-brain/nano-brain/internal/graph"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/symbol"
	"github.com/rs/zerolog"
	gitignore "github.com/sabhiram/go-gitignore"
	"github.com/sqlc-dev/pqtype"
	"golang.org/x/time/rate"
)

type GraphQuerier interface {
	UpsertGraphEdge(ctx context.Context, arg sqlc.UpsertGraphEdgeParams) error
	DeleteGraphEdgesByFile(ctx context.Context, arg sqlc.DeleteGraphEdgesByFileParams) error
}

type WatcherQuerier interface {
	UpsertDocumentBySourcePath(ctx context.Context, arg sqlc.UpsertDocumentBySourcePathParams) (sqlc.UpsertDocumentBySourcePathRow, error)
	DeleteChunksByDocumentID(ctx context.Context, arg sqlc.DeleteChunksByDocumentIDParams) error
	DeleteChunksByIDs(ctx context.Context, ids []uuid.UUID) error
	DeleteDocumentByIDAndWorkspace(ctx context.Context, arg sqlc.DeleteDocumentByIDAndWorkspaceParams) (int64, error)
	UpsertChunk(ctx context.Context, arg sqlc.UpsertChunkParams) (uuid.UUID, error)
	GetDocumentBySourcePath(ctx context.Context, arg sqlc.GetDocumentBySourcePathParams) (sqlc.DocumentView, error)
	InsertChunkEntity(ctx context.Context, arg sqlc.InsertChunkEntityParams) error
	ListChunksByDocumentID(ctx context.Context, arg sqlc.ListChunksByDocumentIDParams) ([]sqlc.ListChunksByDocumentIDRow, error)
	PreloadFileStateByWorkspace(ctx context.Context, arg sqlc.PreloadFileStateByWorkspaceParams) ([]sqlc.PreloadFileStateByWorkspaceRow, error)
	UpdateDocumentFileState(ctx context.Context, arg sqlc.UpdateDocumentFileStateParams) error
	ListFilesWithStaleSymbolSpans(ctx context.Context, arg sqlc.ListFilesWithStaleSymbolSpansParams) ([]sqlc.ListFilesWithStaleSymbolSpansRow, error)
	DeleteStaleSymbolSpanDocs(ctx context.Context, arg sqlc.DeleteStaleSymbolSpanDocsParams) (int64, error)
}

type watchedCollection struct {
	name               string
	dirPath            string
	workspaceHash      string
	globPattern        string
	excludePatterns    []string
	allowedExtensions  []string
	filter             *FileFilter
	detectedFrameworks []string
	// realRoot is dirPath with symlinks resolved. Set on the per-walk copy by
	// withRealRoot so containment checks resolve the root once per walk, not
	// once per file; empty means "resolve on demand".
	realRoot string
}

// withRealRoot returns col with realRoot resolved. On failure it is left empty
// and each containment check retries (and reports) the resolution itself.
func (col watchedCollection) withRealRoot() watchedCollection {
	if realRoot, err := filepath.EvalSymlinks(col.dirPath); err == nil {
		col.realRoot = realRoot
	}
	return col
}

type fileState struct {
	ModTime time.Time
	Size    int64
	Hash    string
}

// sameMtime compares two mtimes at microsecond precision. The persisted
// fingerprint (Postgres TIMESTAMPTZ) that warms the cache only has microsecond
// resolution, while os.Stat returns nanoseconds — a raw .Equal() would always
// miss after a DB warm and defeat the fast-path. Truncating both sides keeps the
// fast-path effective across restarts (999.1 Fix B).
func sameMtime(a, b time.Time) bool {
	return a.Truncate(time.Microsecond).Equal(b.Truncate(time.Microsecond))
}

type Watcher struct {
	db                *sql.DB
	queries           WatcherQuerier
	graphQuerier      GraphQuerier
	logger            zerolog.Logger
	debounceMs        int
	pollInterval      int
	maxFileSize       int64
	chunkOverlap      int
	symbolRegistry    *symbol.Registry
	graphRegistry     *graph.Registry
	frameworkDetector *graph.FrameworkDetector
	embedQueue        *embed.Queue
	dispatcher        *chunker.Dispatcher

	// aliasIndexes caches one *aliasIndexEntry (guarding a *graph.AliasIndex
	// build with a sync.Once) per workspace and collection root, built lazily on first import
	// extraction for that collection. A single Watcher processes many
	// collections/workspaces against a shared graphRegistry, so the alias
	// map cannot live on the extractor instances (see G3 in
	// .planning/phases/02-import-edge-fix/design.md) — it is looked up
	// per file from this cache instead and passed in as an ImportContext.
	aliasIndexes sync.Map

	fsw *fsnotify.Watcher
	mu  sync.Mutex
	// collections/dirty/warmed/startupAdmitted are keyed by collectionKey
	// (workspaceHash + dirPath): two workspaces may watch the same absolute
	// path, so path alone cannot identify a collection (issue #714).
	collections map[collectionKey]watchedCollection
	dirty       map[collectionKey]bool
	// rubyCurrent holds the collections whose last Ruby cross-file pass
	// committed and whose workspace has had no graph change since. A missing
	// entry means the next scan runs the pass.
	rubyCurrent map[collectionKey]bool
	// cleanedDirs holds, per collection, the ignored directories whose rows
	// were already purged, so a scan does not purge them again. It only keeps
	// directories the last walk stopped at.
	cleanedDirs map[collectionKey]map[string]bool
	// contextualReextract records workspaces whose JS/TS export surface changed.
	// It is drained with the debounce batch, so a removed or unparsable event
	// still re-extracts every source file in the owning workspace.
	contextualReextract map[string]bool

	// expressBackfill tracks failed Express extraction upgrade attempts per
	// workspace (#769), to back retries off.
	expressBackfill map[string]*expressBackfillState
	// watchedDirs tracks every directory currently registered with fsnotify.
	// fsnotify is non-recursive, so each subdirectory must be added individually
	// for edits inside it to fire events (issue #497). Physical watches are
	// shared across collections/workspaces on the same path, so this stays
	// path-keyed; Unwatch* prunes entries no remaining collection needs.
	// Guarded by mu.
	watchedDirs map[string]bool
	// startupAdmitted records, per collection key, the files the initial
	// scan admitted — set before the first processAll and released after
	// backfillSymbolSpans, or rebuilt for a deferred backfill. A surviving file doc
	// does not prove a file is admitted (the walk may not have reached it),
	// but this set does (issue #584).
	startupAdmitted        map[collectionKey]map[string]bool
	startupCollectAll      bool
	startupBackfillPending map[collectionKey]bool
	// hotRegisterCh signals Run() that a workspace was registered at runtime so
	// the dirty map should be processed without waiting for fsnotify events.
	// Buffered=1 so WatchWithFilter never blocks. See issue #308.
	hotRegisterCh chan struct{}
	pub           eventbus.Publisher
	rateLimiters  map[string]*rate.Limiter

	globalIgnore *gitignore.GitIgnore

	summarizeNotify func()
	flowNotify      func(string)
	flowPending     map[string]bool

	// fileCache is keyed file path → workspaceHash → state, so two workspaces
	// watching the same path keep independent fingerprints while a
	// path-level delete (file removed/renamed) still clears every workspace
	// at once (issue #714).
	fileCache    map[string]map[string]fileState
	fileCacheMu  sync.RWMutex
	hasNewEvents atomic.Bool

	warmed map[collectionKey]bool

	// gates holds one workspaceGate per workspace hash. Guarded by mu.
	gates map[string]*workspaceGate

	// symlinkWarned holds the paths already reported at Warn as symlinks leaving
	// their workspace root, so repeat scans log them at Debug (issue #655).
	symlinkWarned   map[string]bool
	symlinkWarnedMu sync.Mutex
}

// SetGlobalIgnore configures the watcher to apply a global gitignore-style
// matcher to every collection's file filter. Pass nil to disable. Must be
// called BEFORE any WatchWithFilter — existing filters are not updated.
// See issue #263.
func (w *Watcher) SetGlobalIgnore(gi *gitignore.GitIgnore) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.globalIgnore = gi
}

func (w *Watcher) CollectionsWatched() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.collections)
}

func New(db *sql.DB, queries WatcherQuerier, logger zerolog.Logger, cfg config.Config) *Watcher {
	return &Watcher{
		db:                  db,
		queries:             queries,
		logger:              logger.With().Str("component", "watcher").Logger(),
		debounceMs:          cfg.Watcher.DebounceMs,
		pollInterval:        cfg.Watcher.ReindexInterval,
		maxFileSize:         cfg.Storage.MaxFileSize,
		chunkOverlap:        cfg.Watcher.ChunkOverlap,
		collections:         make(map[collectionKey]watchedCollection),
		dirty:               make(map[collectionKey]bool),
		rubyCurrent:         make(map[collectionKey]bool),
		cleanedDirs:         make(map[collectionKey]map[string]bool),
		contextualReextract: make(map[string]bool),
		watchedDirs:         make(map[string]bool),
		hotRegisterCh:       make(chan struct{}, 1),
		fileCache:           make(map[string]map[string]fileState),
		warmed:              make(map[collectionKey]bool),
		flowPending:         make(map[string]bool),
	}
}

// WithPublisher sets the event bus publisher for watcher file-change events.
func (w *Watcher) WithPublisher(pub eventbus.Publisher) *Watcher {
	w.pub = pub
	w.rateLimiters = make(map[string]*rate.Limiter)
	return w
}

func (w *Watcher) WithSymbolRegistry(r *symbol.Registry) *Watcher {
	w.symbolRegistry = r
	return w
}

func (w *Watcher) WithGraphRegistry(r *graph.Registry, gq GraphQuerier) *Watcher {
	w.graphRegistry = r
	w.graphQuerier = gq
	return w
}

func (w *Watcher) WithFrameworkDetector(fd *graph.FrameworkDetector) *Watcher {
	w.frameworkDetector = fd
	return w
}

func (w *Watcher) WithEmbedQueue(eq *embed.Queue) *Watcher {
	w.embedQueue = eq
	return w
}

func (w *Watcher) WithDispatcher(d *chunker.Dispatcher) *Watcher {
	w.dispatcher = d
	return w
}

func (w *Watcher) WithSummarizeNotify(fn func()) *Watcher {
	w.summarizeNotify = fn
	return w
}

func (w *Watcher) WithFlowNotify(fn func(string)) *Watcher {
	w.flowNotify = fn
	return w
}

// markFlowPending records that workspaceHash needs a flow materialization once
// the tick's mount pass has finished (#785): processFile runs before the
// composed route edges exist, so notifying there would materialize a graph
// without them.
func (w *Watcher) markFlowPending(workspaceHash string) {
	w.mu.Lock()
	w.flowPending[workspaceHash] = true
	w.mu.Unlock()
}

// flushFlowNotify fires the pending notification of workspaceHash, if any,
// without holding w.mu, and at most once per mark.
func (w *Watcher) flushFlowNotify(workspaceHash string) {
	w.mu.Lock()
	pending := w.flowPending[workspaceHash]
	delete(w.flowPending, workspaceHash)
	w.mu.Unlock()
	if pending && w.flowNotify != nil {
		w.flowNotify(workspaceHash)
	}
}

func (w *Watcher) Watch(collectionName, dirPath, workspaceHash, globPattern string) error {
	return w.WatchWithFilter(collectionName, dirPath, workspaceHash, globPattern, nil, nil)
}

func (w *Watcher) WatchWithFilter(collectionName, dirPath, workspaceHash, globPattern string, excludePatterns, allowedExtensions []string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	absPath, err := filepath.Abs(dirPath)
	if err != nil {
		return fmt.Errorf("resolve path %s: %w", dirPath, err)
	}

	filter, ferr := NewFileFilter(absPath, excludePatterns, allowedExtensions, w.globalIgnore)
	if ferr != nil {
		w.logger.Warn().Err(ferr).Str("dir", absPath).Str("collection", collectionName).Msg("workspace .nano-brainignore failed to load, continuing without local matcher")
	} else if filter.localIgnore != nil {
		w.logger.Debug().Str("dir", absPath).Str("collection", collectionName).Msg("loaded workspace .nano-brainignore")
	}
	var detectedFrameworks []string
	if w.frameworkDetector != nil {
		detectedFrameworks = w.frameworkDetector.Detect(absPath)
		if len(detectedFrameworks) > 0 {
			w.logger.Debug().Strs("frameworks", detectedFrameworks).Str("dir", absPath).Msg("detected frameworks")
		}
	}

	key := collectionKey{workspaceHash: workspaceHash, dirPath: absPath}
	w.collections[key] = watchedCollection{
		name:               collectionName,
		dirPath:            absPath,
		workspaceHash:      workspaceHash,
		globPattern:        globPattern,
		excludePatterns:    excludePatterns,
		allowedExtensions:  allowedExtensions,
		filter:             filter,
		detectedFrameworks: detectedFrameworks,
	}
	delete(w.rubyCurrent, key)
	delete(w.cleanedDirs, key)

	if w.fsw != nil {
		if _, err := os.Stat(absPath); err != nil {
			w.logger.Info().Str("dir", absPath).Str("collection", collectionName).Msg("collection path not found, skipping watch")
			return nil
		}
		// fsnotify watches are physical and shared: if another collection (or
		// workspace) already watches this inode, skip fsw.Add but still mark
		// this collection dirty so it gets its own scan (issue #714).
		if !w.watchedDirs[absPath] {
			if err := w.fsw.Add(absPath); err != nil {
				return fmt.Errorf("watch dir %s: %w", absPath, err)
			}
			w.watchedDirs[absPath] = true
		}
		// Mark dirty + nudge Run() so processDirty runs an immediate scan.
		// Without this, fsnotify only fires on FUTURE changes — existing files in a
		// freshly-registered workspace never get queued for embedding until server
		// restart (issue #308).
		w.dirty[key] = true
		select {
		case w.hotRegisterCh <- struct{}{}:
		default:
		}
		w.logger.Info().Str("dir", absPath).Str("collection", collectionName).Msg("watching directory")
	}
	return nil
}

// UnwatchCollection detaches a single (workspace, path) collection from the
// watcher: its state maps are cleared, this workspace's fileCache entries under
// the collection root are dropped, and fsnotify watches no remaining
// collection needs are pruned (issue #714).
func (w *Watcher) UnwatchCollection(workspaceHash, dirPath string) error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	absPath, err := filepath.Abs(dirPath)
	if err != nil {
		return fmt.Errorf("resolve path %s: %w", dirPath, err)
	}

	key := collectionKey{workspaceHash: workspaceHash, dirPath: absPath}
	delete(w.collections, key)
	delete(w.dirty, key)
	delete(w.rubyCurrent, key)
	delete(w.cleanedDirs, key)
	delete(w.warmed, key)
	delete(w.startupAdmitted, key)
	delete(w.startupBackfillPending, key)

	w.fileCacheMu.Lock()
	for cachedPath, byWorkspace := range w.fileCache {
		if cachedPath == absPath || strings.HasPrefix(cachedPath, absPath+string(os.PathSeparator)) {
			delete(byWorkspace, workspaceHash)
			if len(byWorkspace) == 0 {
				delete(w.fileCache, cachedPath)
			}
		}
	}
	w.fileCacheMu.Unlock()

	// contextualReextract/rateLimiters are workspace-scoped: only drop them
	// when this was the workspace's last watched collection (#714 review).
	workspaceGone := true
	for key := range w.collections {
		if key.workspaceHash == workspaceHash {
			workspaceGone = false
			break
		}
	}
	if workspaceGone {
		delete(w.contextualReextract, workspaceHash)
		delete(w.rateLimiters, workspaceHash)
		delete(w.flowPending, workspaceHash)
		w.dropExpressBackfillLocked(workspaceHash)
	}

	w.pruneWatchedDirsLocked()
	return nil
}

// workspaceGate orders a workspace reset against the watcher's own writes to
// that workspace (#782). Scans, re-extractions and the Express backfill hold a
// read lease for their whole run; a reset cancels the leases, waits until they
// end and wipes the workspace while it holds the write side, so a writer
// started before the reset cannot leave rows or a version marker behind.
type workspaceGate struct {
	rw        sync.RWMutex
	mu        sync.Mutex
	ctx       context.Context
	cancel    context.CancelFunc
	reset     chan struct{}
	refs      int
	ephemeral bool
	resetting bool
}

func (w *Watcher) workspaceGate(workspaceHash string) *workspaceGate {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.gates == nil {
		w.gates = make(map[string]*workspaceGate)
	}
	g := w.gates[workspaceHash]
	if g == nil {
		g = &workspaceGate{reset: make(chan struct{}, 1)}
		g.ctx, g.cancel = context.WithCancel(context.Background())
		w.gates[workspaceHash] = g
	}
	return g
}

func (w *Watcher) acquireGate(workspaceHash string, ephemeral bool) (*workspaceGate, func()) {
	w.mu.Lock()
	if w.gates == nil {
		w.gates = make(map[string]*workspaceGate)
	}
	g := w.gates[workspaceHash]
	if g == nil {
		g = &workspaceGate{reset: make(chan struct{}, 1), ephemeral: ephemeral}
		g.ctx, g.cancel = context.WithCancel(context.Background())
		w.gates[workspaceHash] = g
	}
	g.refs++
	w.mu.Unlock()
	return g, func() {
		w.mu.Lock()
		g.refs--
		if g.ephemeral && g.refs == 0 {
			delete(w.gates, workspaceHash)
		}
		w.mu.Unlock()
	}
}

// leaseWorkspace takes a read lease on workspaceHash. The returned ctx is
// cancelled when a reset of the workspace starts; release must be called when
// the work ends. Leases do not nest: never take one inside another for the
// same workspace, or a pending reset deadlocks them.
func (w *Watcher) leaseWorkspace(parent context.Context, workspaceHash string) (context.Context, func()) {
	g, done := w.acquireGate(workspaceHash, false)
	g.rw.RLock()
	g.mu.Lock()
	resetCtx := g.ctx
	g.mu.Unlock()
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(resetCtx, cancel)
	return ctx, func() {
		stop()
		cancel()
		g.rw.RUnlock()
		done()
	}
}

func (w *Watcher) tryLeaseWorkspace(parent context.Context, workspaceHash string) (context.Context, func(), bool) {
	g, done := w.acquireGate(workspaceHash, false)
	g.mu.Lock()
	if g.resetting || !g.rw.TryRLock() {
		g.mu.Unlock()
		done()
		return nil, nil, false
	}
	resetCtx := g.ctx
	g.mu.Unlock()
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(resetCtx, cancel)
	return ctx, func() { stop(); cancel(); g.rw.RUnlock(); done() }, true
}

var ErrResetBusy = errors.New("workspace reset is busy; retry")

const resetDrainTimeout = 30 * time.Second

var beforeResetWake func()

// ResetWorkspace wipes a workspace's index with wipe while none of the
// watcher's writers for it runs (#782): it cancels the workspace's scans and
// backfill, waits for them to end and calls wipe, which must not call back into
// the watcher. After a successful wipe it drops the workspace's fileCache
// entries (other workspaces sharing the paths keep theirs, #714), alias maps
// and watcher state. Either way it marks the workspace's
// collections dirty, so the next tick re-indexes every file. A nil watcher
// (serve-only mode) just calls wipe.
func (w *Watcher) ResetWorkspace(ctx context.Context, workspaceHash string, wipe func(context.Context) error) error {
	if w == nil {
		return wipe(ctx)
	}
	g, done := w.acquireGate(workspaceHash, true)
	defer done()
	waitCtx, cancel := context.WithTimeout(ctx, resetDrainTimeout)
	defer cancel()
	select {
	case g.reset <- struct{}{}:
	case <-waitCtx.Done():
		return ErrResetBusy
	}
	defer func() { <-g.reset }()
	defer func() {
		if beforeResetWake != nil {
			beforeResetWake()
		}
		select {
		case w.hotRegisterCh <- struct{}{}:
		default:
		}
	}()
	g.mu.Lock()
	g.resetting = true
	g.cancel()
	g.mu.Unlock()
	defer func() { g.mu.Lock(); g.resetting = false; g.mu.Unlock() }()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for !g.rw.TryLock() {
		select {
		case <-waitCtx.Done():
			g.mu.Lock()
			g.ctx, g.cancel = context.WithCancel(context.Background())
			g.mu.Unlock()
			w.mu.Lock()
			for key := range w.collections {
				if key.workspaceHash == workspaceHash {
					w.dirty[key] = true
				}
			}
			w.mu.Unlock()
			return ErrResetBusy
		case <-ticker.C:
		}
	}
	defer g.rw.Unlock()
	g.mu.Lock()
	g.ctx, g.cancel = context.WithCancel(context.Background())
	g.mu.Unlock()
	if waitCtx.Err() != nil {
		w.mu.Lock()
		for key := range w.collections {
			if key.workspaceHash == workspaceHash {
				w.dirty[key] = true
			}
		}
		w.mu.Unlock()
		return ErrResetBusy
	}

	err := wipe(ctx)

	w.mu.Lock()
	if err == nil {
		w.dropExpressBackfillLocked(workspaceHash)
		delete(w.contextualReextract, workspaceHash)
		delete(w.flowPending, workspaceHash)
		w.dropFileCacheForWorkspace(workspaceHash)
	}
	for key := range w.collections {
		if key.workspaceHash != workspaceHash {
			continue
		}
		if err == nil {
			delete(w.warmed, key)
			delete(w.startupAdmitted, key)
			delete(w.startupBackfillPending, key)
			// The alias map is rebuilt from the current tsconfig on next use.
			w.aliasIndexes.Delete(key)
			w.aliasIndexes.Delete(collectionKey{workspaceHash: workspaceHash, dirPath: w.collections[key].withRealRoot().dirPath})
		}
		delete(w.rubyCurrent, key)
		delete(w.cleanedDirs, key)
		w.dirty[key] = true
	}
	w.mu.Unlock()
	return err
}

// dropFileCacheForWorkspace removes every fileCache fingerprint of
// workspaceHash, keeping other workspaces' entries for the same paths (#714).
func (w *Watcher) dropFileCacheForWorkspace(workspaceHash string) {
	w.fileCacheMu.Lock()
	defer w.fileCacheMu.Unlock()
	for cachedPath, byWorkspace := range w.fileCache {
		delete(byWorkspace, workspaceHash)
		if len(byWorkspace) == 0 {
			delete(w.fileCache, cachedPath)
		}
	}
}

// UnwatchWorkspace detaches every collection belonging to workspaceHash and
// drops all of that workspace's watcher state, including every fileCache
// entry, then prunes fsnotify watches no remaining collection needs
// (issue #714).
func (w *Watcher) UnwatchWorkspace(workspaceHash string) error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	w.dropExpressBackfillLocked(workspaceHash)
	for key := range w.collections {
		if key.workspaceHash == workspaceHash {
			delete(w.collections, key)
			delete(w.dirty, key)
			delete(w.rubyCurrent, key)
			delete(w.cleanedDirs, key)
			delete(w.warmed, key)
			delete(w.startupAdmitted, key)
			delete(w.startupBackfillPending, key)
		}
	}

	w.dropFileCacheForWorkspace(workspaceHash)

	delete(w.contextualReextract, workspaceHash)
	delete(w.rateLimiters, workspaceHash)
	delete(w.flowPending, workspaceHash)

	w.pruneWatchedDirsLocked()
	return nil
}

// pruneWatchedDirsLocked removes fsnotify watches (and watchedDirs entries)
// that no remaining collection still needs. A watched dir is kept when it
// equals a collection root, sits under one, or is an ancestor of one — the
// last case covers nested collections where a parent dir watch still serves
// a surviving child root. Caller must hold w.mu.
func (w *Watcher) pruneWatchedDirsLocked() {
	if len(w.watchedDirs) == 0 {
		return
	}
	sep := string(os.PathSeparator)
	for dir := range w.watchedDirs {
		needed := false
		for _, col := range w.collections {
			root := col.dirPath
			if dir == root || strings.HasPrefix(dir, root+sep) || strings.HasPrefix(root, dir+sep) {
				needed = true
				break
			}
		}
		if needed {
			continue
		}
		if w.fsw != nil {
			_ = w.fsw.Remove(dir)
		}
		delete(w.watchedDirs, dir)
	}
}

// TriggerRescanByName marks the directory of a named collection dirty so the
// watcher will re-scan it on the next debounce tick. Returns true if the
// collection was found, false if it is not registered with this watcher.
func (w *Watcher) TriggerRescanByName(collectionName, workspaceHash string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for key, col := range w.collections {
		if col.name == collectionName && col.workspaceHash == workspaceHash {
			if w.frameworkDetector != nil {
				fws := w.frameworkDetector.Detect(col.dirPath)
				if len(fws) > 0 {
					w.logger.Debug().Strs("frameworks", fws).Str("dir", col.dirPath).Msg("framework re-detection during reindex")
				}
				updated := w.collections[key]
				updated.detectedFrameworks = fws
				w.collections[key] = updated
			}
			w.dirty[key] = true
			select {
			case w.hotRegisterCh <- struct{}{}:
			default:
			}
			return true
		}
	}
	return false
}

func (w *Watcher) Run(ctx context.Context) error {
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("create fsnotify watcher: %w", err)
	}
	defer func() {
		fsw.Close()
		w.mu.Lock()
		w.fsw = nil
		w.mu.Unlock()
	}()

	w.mu.Lock()
	w.fsw = fsw
	// fsw is brand new here; drop any stale watch bookkeeping from a prior run.
	// Subdirectory watches are re-added by the initial scanCollection walk.
	w.watchedDirs = make(map[string]bool)
	for _, col := range w.collections {
		absPath := col.dirPath
		if _, err := os.Stat(absPath); err != nil {
			w.logger.Info().Str("dir", absPath).Str("collection", col.name).Msg("collection path not found, skipping watch")
			continue
		}
		// Multiple collections/workspaces may share one physical path; the
		// fsnotify watch is added once and shared (issue #714).
		if w.watchedDirs[absPath] {
			continue
		}
		if err := fsw.Add(absPath); err != nil {
			w.logger.Warn().Err(err).Str("dir", absPath).Msg("failed to add watch")
			continue
		}
		w.watchedDirs[absPath] = true
		w.logger.Info().Str("dir", absPath).Str("collection", col.name).Msg("watching directory")
	}
	w.mu.Unlock()

	debounce := time.NewTimer(time.Duration(w.debounceMs) * time.Millisecond)
	debounce.Stop()

	pollTicker := time.NewTicker(time.Duration(w.pollInterval) * time.Second)
	defer pollTicker.Stop()

	w.logger.Info().
		Int("debounce_ms", w.debounceMs).
		Int("poll_interval_s", w.pollInterval).
		Msg("file watcher started")

	w.mu.Lock()
	w.startupAdmitted = make(map[collectionKey]map[string]bool)
	w.startupCollectAll = true
	w.mu.Unlock()
	w.processAll(ctx)
	w.backfillSymbolSpans(ctx)
	w.mu.Lock()
	w.startupAdmitted = nil
	w.startupCollectAll = false
	w.mu.Unlock()

	for {
		select {
		case <-ctx.Done():
			debounce.Stop()
			w.logger.Info().Msg("file watcher stopping")
			return nil

		case event, ok := <-fsw.Events:
			if !ok {
				debounce.Stop()
				return nil
			}
			w.handleFSEvent(event, debounce)

		case err, ok := <-fsw.Errors:
			if !ok {
				debounce.Stop()
				return nil
			}
			w.logger.Error().Err(err).Msg("fsnotify error")

		case <-debounce.C:
			w.processDirty(ctx)

		case <-pollTicker.C:
			if !w.hasNewEvents.Swap(false) {
				continue
			}
			w.processAll(ctx)

		case <-w.hotRegisterCh:
			w.processDirty(ctx)
		}
	}
}

func (w *Watcher) handleFSEvent(event fsnotify.Event, debounce *time.Timer) {
	if event.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Remove|fsnotify.Rename) == 0 {
		return
	}

	for excluded := range defaultExcludeDirs {
		sep := string(os.PathSeparator)
		if strings.Contains(event.Name, sep+excluded+sep) ||
			strings.HasSuffix(event.Name, sep+excluded) {
			return
		}
	}

	w.hasNewEvents.Store(true)

	// Mark the owning collection(s) (by path prefix) dirty, not just the exact
	// parent dir. With recursive watches an event can come from any depth, so
	// matching only collections[parentDir] would miss every subdirectory edit
	// (issue #497). Every workspace sharing the path gets its own dirty key so
	// each is re-walked on the next debounce tick (issue #714).
	w.mu.Lock()
	for key, col := range w.collections {
		if event.Name == col.dirPath || strings.HasPrefix(event.Name, col.dirPath+string(os.PathSeparator)) {
			w.dirty[key] = true
			if isContextualSourcePath(event.Name) {
				w.contextualReextract[col.workspaceHash] = true
			}
		}
	}
	w.mu.Unlock()

	if event.Op&(fsnotify.Remove|fsnotify.Rename) != 0 {
		w.fileCacheMu.Lock()
		delete(w.fileCache, event.Name)
		w.fileCacheMu.Unlock()
		w.mu.Lock()
		w.unwatchTreeLocked(event.Name)
		w.mu.Unlock()
		w.cleanupDeletedPath(event.Name)
	}

	if !debounce.Stop() {
		select {
		case <-debounce.C:
		default:
		}
	}
	debounce.Reset(time.Duration(w.debounceMs) * time.Millisecond)
}

func (w *Watcher) processDirty(ctx context.Context) {
	w.mu.Lock()
	keys := make(map[string][]collectionKey)
	for k := range w.dirty {
		keys[k.workspaceHash] = append(keys[k.workspaceHash], k)
	}
	w.dirty = make(map[collectionKey]bool)
	reextract := w.contextualReextract
	w.contextualReextract = make(map[string]bool)
	w.mu.Unlock()

	workspaces := make([]string, 0, len(keys)+len(reextract))
	for ws := range keys {
		workspaces = append(workspaces, ws)
	}
	for ws := range reextract {
		if _, ok := keys[ws]; !ok {
			workspaces = append(workspaces, ws)
		}
	}
	sort.Strings(workspaces)
	for _, ws := range workspaces {
		w.processWorkspace(ctx, ws, keys[ws], reextract[ws], false)
	}
}

// processWorkspace runs one tick's work for a workspace under its lease: the
// scans of the collections keys name, a contextual re-extraction, the
// extraction version (when record is set and every scan was complete) and
// then, once, the Express mount pass, after all of the tick's extraction and
// Ruby passes. Each key is resolved right before its scan, so a collection
// renamed or unwatched since the tick began is not scanned under its old
// registration.
func (w *Watcher) processWorkspace(ctx context.Context, workspaceHash string, keys []collectionKey, reextract, record bool) {
	ctx, release, ok := w.tryLeaseWorkspace(ctx, workspaceHash)
	if !ok {
		w.mu.Lock()
		for _, key := range keys {
			w.dirty[key] = true
			if w.startupCollectAll && w.symbolRegistry != nil {
				if _, registered := w.collections[key]; registered {
					if w.startupBackfillPending == nil {
						w.startupBackfillPending = make(map[collectionKey]bool)
					}
					w.startupBackfillPending[key] = true
				}
			}
		}
		if reextract {
			w.contextualReextract[workspaceHash] = true
		}
		w.mu.Unlock()
		return
	}
	defer release()
	sort.Slice(keys, func(i, j int) bool { return keys[i].dirPath < keys[j].dirPath })
	complete := true
	for _, k := range keys {
		w.mu.Lock()
		col, ok := w.collections[k]
		retryBackfill := w.startupBackfillPending[k]
		if ok && retryBackfill {
			if w.startupAdmitted == nil {
				w.startupAdmitted = make(map[collectionKey]map[string]bool)
			}
			w.startupAdmitted[k] = make(map[string]bool)
		}
		w.mu.Unlock()
		if !ok {
			continue
		}
		scanned := w.scanCollectionNoMounts(ctx, col)
		if !scanned {
			complete = false
		}
		if retryBackfill {
			if ctx.Err() == nil {
				w.backfillCollectionSymbolSpansLeased(ctx, col)
			}
			w.mu.Lock()
			delete(w.startupAdmitted, k)
			if !w.startupCollectAll && len(w.startupAdmitted) == 0 {
				w.startupAdmitted = nil
			}
			if scanned && ctx.Err() == nil {
				delete(w.startupBackfillPending, k)
			}
			w.mu.Unlock()
		}
	}
	if reextract {
		w.reextractEdges(ctx, workspaceHash)
	}
	// A workspace whose every collection was just extracted in full needs no
	// upgrade pass: record the extraction version before the mount pass looks.
	if record && complete {
		w.recordExpressExtraction(ctx, workspaceHash)
	}
	w.resolveExpressMounts(ctx, workspaceHash)
}

func isContextualSourcePath(filePath string) bool {
	switch strings.ToLower(filepath.Ext(filePath)) {
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts":
		return true
	default:
		return false
	}
}

func (w *Watcher) processAll(ctx context.Context) {
	w.mu.Lock()
	keys := make(map[string][]collectionKey)
	for k := range w.collections {
		keys[k.workspaceHash] = append(keys[k.workspaceHash], k)
	}
	w.mu.Unlock()

	workspaces := make([]string, 0, len(keys))
	for ws := range keys {
		workspaces = append(workspaces, ws)
	}
	sort.Strings(workspaces)
	for _, ws := range workspaces {
		w.processWorkspace(ctx, ws, keys[ws], false, true)
	}
}

// watchDir registers an fsnotify watch on dir unless it is already watched.
// Idempotent and safe to call on every scan, which is how newly-created
// subdirectories get picked up. fsnotify is non-recursive, so each directory
// in the tree must be added individually (issue #497).
//
// ponytail: a watch costs one fd; excluded dirs (node_modules, .git, vendor…)
// are SkipDir'd before this is ever called, so the fd count tracks source
// dirs only. If Add fails (e.g. fd limit), we log and fall back to the
// periodic poll for that subtree rather than aborting the scan.
func (w *Watcher) watchDir(dir string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fsw == nil || w.watchedDirs[dir] {
		return
	}
	if err := w.fsw.Add(dir); err != nil {
		w.logger.Warn().Err(err).Str("dir", dir).
			Msg("failed to add recursive watch; edits here rely on periodic reindex")
		return
	}
	w.watchedDirs[dir] = true
}

// unwatchTreeLocked removes the fsnotify watch for path and every watched
// subdirectory beneath it, clearing them from watchedDirs. Deleting only the
// exact path would strand nested entries, so a later recreate of a subtree
// would be skipped by watchDir and never re-watched (#497 review). Caller must
// hold w.mu.
func (w *Watcher) unwatchTreeLocked(path string) {
	prefix := path + string(os.PathSeparator)
	for dir := range w.watchedDirs {
		if dir == path || strings.HasPrefix(dir, prefix) {
			if w.fsw != nil {
				_ = w.fsw.Remove(dir)
			}
			delete(w.watchedDirs, dir)
		}
	}
}

// setFileCacheEntry records the mtime+size+hash fingerprint for filePath under
// workspaceHash, preserving other workspaces' entries for the same path
// (issue #714). Takes fileCacheMu itself.
func (w *Watcher) setFileCacheEntry(filePath, workspaceHash string, st fileState) {
	w.fileCacheMu.Lock()
	byWorkspace := w.fileCache[filePath]
	if byWorkspace == nil {
		byWorkspace = make(map[string]fileState)
		w.fileCache[filePath] = byWorkspace
	}
	byWorkspace[workspaceHash] = st
	w.fileCacheMu.Unlock()
}

// warmFileCacheFromDB pre-populates the in-memory fileCache for the given
// collection by loading mtime+size fingerprints from the DB. Called once per
// collection (idempotent via w.warmed) at the top of scanCollection, so an
// unchanged file on process restart is skipped by the Stage-1 fast-path
// without any read/hash/extraction (Fix B, plan 03).
func (w *Watcher) warmFileCacheFromDB(ctx context.Context, col watchedCollection) {
	key := col.key()
	w.mu.Lock()
	if w.warmed[key] {
		w.mu.Unlock()
		return
	}
	w.warmed[key] = true
	w.mu.Unlock()

	rows, err := w.queries.PreloadFileStateByWorkspace(ctx, sqlc.PreloadFileStateByWorkspaceParams{
		WorkspaceHash: col.workspaceHash,
		Collection:    col.name,
	})
	if err != nil {
		w.logger.Warn().Err(err).Str("collection", col.name).Msg("warmFileCacheFromDB: preload query failed, continuing with cold scan")
		return
	}

	w.fileCacheMu.Lock()
	count := 0
	for _, row := range rows {
		if !row.ModTime.Valid || !row.FileSize.Valid {
			continue
		}
		byWorkspace := w.fileCache[row.SourcePath]
		if _, exists := byWorkspace[col.workspaceHash]; exists {
			continue
		}
		if byWorkspace == nil {
			byWorkspace = make(map[string]fileState)
			w.fileCache[row.SourcePath] = byWorkspace
		}
		byWorkspace[col.workspaceHash] = fileState{
			ModTime: row.ModTime.Time,
			Size:    row.FileSize.Int64,
			Hash:    row.ContentHash,
		}
		count++
	}
	w.fileCacheMu.Unlock()

	w.logger.Debug().Str("collection", col.name).Int("warmed", count).Msg("warmed file cache from DB")
}

// recordStartupAdmission marks path as admitted by a scan so
// backfillSymbolSpans can distinguish files the scan really processed from
// files whose docs merely survived an unreachable subtree (issue #584).
// No-op outside the startup pass and deferred backfill scans.
func (w *Watcher) recordStartupAdmission(col watchedCollection, path string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.startupAdmitted == nil {
		return
	}
	set := w.startupAdmitted[col.key()]
	if set == nil {
		if !w.startupCollectAll {
			return
		}
		set = make(map[string]bool)
		w.startupAdmitted[col.key()] = set
	}
	set[path] = true
}

func (w *Watcher) scanCollection(ctx context.Context, col watchedCollection) {
	_ = w.scanCollectionNoMounts(ctx, col)
	w.resolveExpressMounts(ctx, col.workspaceHash)
}

// scanCollectionNoMounts is scanCollection without the Express mount pass, so
// a tick that touches several collections of one workspace runs the pass once.
// It reports whether the scan provably extracted graph edges for every file it
// admitted: the walk finished, ctx stayed live and processFile found each
// file's edges current (#775).
func (w *Watcher) scanCollectionNoMounts(ctx context.Context, col watchedCollection) bool {
	w.warmFileCacheFromDB(ctx, col)
	col = col.withRealRoot()

	adm := newWalkAdmitter(col.filter)

	// seen records every file the walk reaches; the missing-document sweep
	// uses it to skip stat calls for files already proven to exist. sweepSafe
	// tracks whether the walk covered the whole tree — any walk error means
	// an unreadable subtree may hide live files, so sweeping then would
	// delete their documents as false positives (issue #768).
	seen := make(map[string]bool)
	ignoredDirs := make(map[string]bool)
	sweepSafe := true
	edgesCurrent := true

	err := filepath.WalkDir(col.dirPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			sweepSafe = false
			w.logger.Warn().Err(err).Str("path", path).Msg("walk error, skipping")
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}

		if adm.ignore(path, d.IsDir()) {
			cleaned := false
			if d.IsDir() {
				ignoredDirs[path] = true
				cleaned = w.cleanupIgnoredDir(ctx, col, path)
			} else {
				cleaned = w.cleanupIgnoredDocument(ctx, col, path)
			}
			if !cleaned {
				edgesCurrent = false
			}
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if d.IsDir() {
			w.watchDir(path)
		} else {
			seen[path] = true
			w.recordStartupAdmission(col, path)
			if !w.processFile(ctx, col, path) {
				edgesCurrent = false
			}
		}
		return nil
	})
	if err != nil {
		sweepSafe = false
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			w.logger.Error().Err(err).Str("dir", col.dirPath).Msg("walk failed")
		}
	}

	w.mu.Lock()
	for dir := range w.cleanedDirs[col.key()] {
		if !ignoredDirs[dir] {
			delete(w.cleanedDirs[col.key()], dir)
		}
	}
	w.mu.Unlock()

	// The sweep reconciles documents whose files were deleted while the
	// server was stopped (or never produced fsnotify events). It must never
	// run when the walk was incomplete — above all when the collection root
	// itself is missing or unmounted, because then every file looks deleted
	// and the sweep would wipe the collection's whole index (issue #768).
	if sweepSafe {
		if st, statErr := os.Stat(col.dirPath); statErr != nil || !st.IsDir() {
			sweepSafe = false
		}
	}
	if sweepSafe && !w.sweepMissingDocuments(ctx, col, seen) {
		edgesCurrent = false
	}

	w.mu.Lock()
	rubyCurrent := w.rubyCurrent[col.key()]
	w.mu.Unlock()
	if !rubyCurrent {
		w.resolveRubyCrossFileCalls(ctx, col)
	}
	return edgesCurrent && sweepSafe && ctx.Err() == nil
}

// sweepMissingDocuments deletes documents (plus their chunks, synthetic symbol
// documents, and graph rows) whose backing file no longer exists on disk.
// os.Stat is the ground truth: a document is removed only when its file —
// or, for synthetic `<file>?symbol=…` documents, the file portion before the
// '?' — definitively does not exist (ENOENT). Any other stat outcome keeps
// the document: permission errors, transient I/O failures, or a path that
// still exists must never cause data loss.
//
// seen is purely an optimization: files the walk just reached exist, so the
// stat is skipped. Runs only after a complete, error-free walk (enforced by
// the caller). No-op when w.db is nil (mock-querier unit tests). It reports
// false when it could not list the documents or remove a missing file's graph
// rows, so a scan does not call the workspace's graph current (#775).
func (w *Watcher) sweepMissingDocuments(ctx context.Context, col watchedCollection, seen map[string]bool) (graphClean bool) {
	if w.db == nil {
		return true
	}

	rows, err := w.db.QueryContext(ctx,
		`SELECT id, source_path FROM documents WHERE workspace_hash = $1 AND collection = $2`,
		col.workspaceHash, col.name)
	if err != nil {
		w.logger.Warn().Err(err).Str("collection", col.name).Msg("sweepMissingDocuments: list documents failed")
		return
	}
	defer rows.Close()

	rootPrefix := filepath.Clean(col.dirPath) + string(os.PathSeparator)
	type missingDoc struct {
		id   uuid.UUID
		base string
	}
	var missing []missingDoc
	missingFiles := make(map[string]bool)

	for rows.Next() {
		var id uuid.UUID
		var sp string
		if err := rows.Scan(&id, &sp); err != nil {
			w.logger.Warn().Err(err).Msg("sweepMissingDocuments: scan row failed")
			return
		}
		if sp == "" || strings.Contains(sp, "://") {
			continue
		}
		base := sp
		if i := strings.IndexByte(sp, '?'); i >= 0 {
			base = sp[:i]
		}
		if base != filepath.Clean(col.dirPath) && !strings.HasPrefix(base, rootPrefix) {
			continue
		}
		if seen[base] {
			continue
		}
		if _, statErr := os.Stat(base); statErr == nil {
			continue
		} else if !errors.Is(statErr, fs.ErrNotExist) {
			// Permission errors and transient I/O failures are not proof of
			// deletion — keep the document.
			continue
		}
		missing = append(missing, missingDoc{id: id, base: base})
		missingFiles[base] = true
	}
	if err := rows.Err(); err != nil {
		w.logger.Warn().Err(err).Msg("sweepMissingDocuments: row iteration failed")
		return
	}
	if len(missing) == 0 {
		return true
	}

	// Delete in batches so a workspace with tens of thousands of stale
	// documents does not build one giant ANY array (issue #768's real-world
	// case was ~51k stale documents in a single collection).
	const batchSize = 1000
	var deletedDocs int64
	for start := 0; start < len(missing); start += batchSize {
		end := start + batchSize
		if end > len(missing) {
			end = len(missing)
		}
		ids := make([]uuid.UUID, 0, end-start)
		for _, m := range missing[start:end] {
			ids = append(ids, m.id)
		}
		if _, err := w.db.ExecContext(ctx,
			`DELETE FROM chunks WHERE document_id = ANY($1::uuid[])`, ids); err != nil {
			w.logger.Warn().Err(err).Msg("sweepMissingDocuments: delete chunks failed")
		}
		res, err := w.db.ExecContext(ctx,
			`DELETE FROM documents WHERE id = ANY($1::uuid[]) AND workspace_hash = $2`,
			ids, col.workspaceHash)
		if err != nil {
			w.logger.Warn().Err(err).Msg("sweepMissingDocuments: delete documents failed")
			continue
		}
		n, _ := res.RowsAffected()
		deletedDocs += n
	}

	// Graph rows have no FK to documents (issue #535); sweep rows whose
	// source_file is one of the missing files, in both stored forms.
	forms := make([]string, 0, len(missingFiles)*2)
	for f := range missingFiles {
		rel := collRelFile(col.dirPath, f)
		forms = append(forms, rel)
		if f != rel {
			forms = append(forms, f)
		}
	}
	graphClean = true
	if len(forms) > 0 {
		if _, err := w.deleteGraphEdges(ctx,
			`DELETE FROM graph_edges ge
			 USING graph_nodes sf
			 WHERE ge.workspace_id = resolve_workspace_short_id($1)
			   AND ge.source_file_id = sf.id
			   AND sf.node_key = ANY($2::text[])`,
			col.workspaceHash, forms); err != nil {
			w.logger.Warn().Err(err).Msg("sweepMissingDocuments: delete graph edges failed")
			graphClean = false
		}
		if _, err := w.db.ExecContext(ctx,
			`DELETE FROM function_flowcharts WHERE workspace_hash = $1 AND source_file = ANY($2::text[])`,
			col.workspaceHash, forms); err != nil {
			w.logger.Warn().Err(err).Msg("sweepMissingDocuments: delete flowcharts failed")
			graphClean = false
		}
	}

	// Drop this workspace's fingerprints for the missing files so a file
	// that later returns is fully re-indexed rather than skipped by a stale
	// cache hit (#714: other workspaces keep their own entries).
	w.fileCacheMu.Lock()
	for f := range missingFiles {
		if byWorkspace := w.fileCache[f]; byWorkspace != nil {
			delete(byWorkspace, col.workspaceHash)
			if len(byWorkspace) == 0 {
				delete(w.fileCache, f)
			}
		}
	}
	w.fileCacheMu.Unlock()

	w.logger.Info().
		Str("collection", col.name).
		Str("workspace", col.workspaceHash).
		Int64("documents", deletedDocs).
		Int("files", len(missingFiles)).
		Msg("swept documents of missing files")
	return graphClean
}

// ShouldSkipPath checks whether the given absolute path matches any of the
// active ignore rules (.nano-brainignore, .gitignore, excludePatterns) for
// the named collection. Returns false if the collection is not found.
func (w *Watcher) ShouldSkipPath(collectionName, workspaceHash, absPath string, isDir bool) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, col := range w.collections {
		if col.name == collectionName && col.workspaceHash == workspaceHash {
			if col.filter != nil {
				return col.filter.ShouldSkip(absPath, isDir)
			}
			return false
		}
	}
	return false
}

// cleanupIgnoredDocument deletes any existing document+chunks for filePath,
// then removes the entry from the file cache. Called when a file newly
// matches .nano-brainignore or .gitignore patterns during a walk.
func (w *Watcher) cleanupIgnoredDocument(ctx context.Context, col watchedCollection, filePath string) (graphClean bool) {
	// Graph rows have no FK to documents, so remove them explicitly (issue #535).
	// Done first — orphan edges can outlive the document, so this must run even
	// when the document lookup below returns ErrNoRows.
	graphClean = w.deleteGraphRowsForFile(ctx, col, filePath)

	doc, err := w.queries.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{
		SourcePath:    filePath,
		WorkspaceHash: col.workspaceHash,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return graphClean
		}
		w.logger.Warn().Err(err).Str("file", filePath).Msg("cleanupIgnoredDocument: get document failed")
		return graphClean
	}

	if err := w.queries.DeleteChunksByDocumentID(ctx, sqlc.DeleteChunksByDocumentIDParams{
		DocumentID:    doc.ID,
		WorkspaceHash: col.workspaceHash,
	}); err != nil {
		w.logger.Warn().Err(err).Str("file", filePath).Msg("cleanupIgnoredDocument: delete chunks failed")
		// fall through — still try to delete the document and cache entry
	}

	if _, err := w.queries.DeleteDocumentByIDAndWorkspace(ctx, sqlc.DeleteDocumentByIDAndWorkspaceParams{
		ID:            doc.ID,
		WorkspaceHash: col.workspaceHash,
	}); err != nil {
		w.logger.Warn().Err(err).Str("file", filePath).Msg("cleanupIgnoredDocument: delete document failed")
	}

	// Only this workspace's fingerprint is dropped — another workspace
	// watching the same path keeps its own cache entry (issue #714).
	w.fileCacheMu.Lock()
	if byWorkspace := w.fileCache[filePath]; byWorkspace != nil {
		delete(byWorkspace, col.workspaceHash)
		if len(byWorkspace) == 0 {
			delete(w.fileCache, filePath)
		}
	}
	w.fileCacheMu.Unlock()

	w.logger.Debug().Str("file", filePath).Str("doc_id", doc.ID.String()).Msg("cleaned up document matching ignore pattern")
	return graphClean
}

// cleanupDeletedPath deletes every document + chunks for a path that was
// removed or renamed on disk. Called from handleFSEvent on Remove/Rename ops.
// The event does not say whether the path was a file or a directory — and for
// a removed directory no per-file events arrive (the subtree watches are gone)
// — so cleanup always covers all three shapes a document source_path can take
// for the removed path (issue #768):
//
//   - the exact path itself (a file's own document),
//   - synthetic symbol documents `<path>?symbol=…` of the exact file,
//   - everything beneath `<path>/` when the path was a directory.
//
// Graph rows (which have no FK to documents, issue #535) are deleted for the
// exact file and for the directory prefix in both stored source_file forms.
// Finds owning collections by matching the path prefix; no-op when no
// collection contains the path.
func (w *Watcher) cleanupDeletedPath(filePath string) {
	w.mu.Lock()
	var cols []watchedCollection
	for _, col := range w.collections {
		if strings.HasPrefix(filePath, col.dirPath+string(os.PathSeparator)) || filePath == col.dirPath {
			cols = append(cols, col)
		}
	}
	w.mu.Unlock()

	if len(cols) == 0 {
		return
	}

	ctx := context.Background()
	for _, col := range cols {
		// Graph rows have no FK to documents (issue #535); delete them explicitly.
		w.deleteGraphRowsForFile(ctx, col, filePath)

		if w.db != nil {
			// Directory descendants plus the exact file and its synthetic
			// symbol documents — one round trip covers every shape at once.
			// starts_with is a literal prefix match, so unlike LIKE it cannot
			// over-match paths containing '_' or '%'.
			if _, err := w.db.ExecContext(ctx,
				`DELETE FROM chunks WHERE document_id IN (
					SELECT id FROM documents
					WHERE workspace_hash = $1
					  AND (source_path = $2
					       OR starts_with(source_path, $3)
					       OR starts_with(source_path, $4))
				)`, col.workspaceHash, filePath, filePath+"?", filePath+string(os.PathSeparator)); err != nil {
				w.logger.Warn().Err(err).Str("path", filePath).Msg("cleanupDeletedPath: delete chunks failed")
			}
			res, err := w.db.ExecContext(ctx,
				`DELETE FROM documents
				 WHERE workspace_hash = $1
				   AND (source_path = $2
				        OR starts_with(source_path, $3)
				        OR starts_with(source_path, $4))`,
				col.workspaceHash, filePath, filePath+"?", filePath+string(os.PathSeparator))
			if err != nil {
				w.logger.Warn().Err(err).Str("path", filePath).Msg("cleanupDeletedPath: delete documents failed")
			} else if n, _ := res.RowsAffected(); n > 0 {
				w.logger.Info().Str("path", filePath).Int64("documents", n).Msg("cleaned up documents of removed path")
			}

			// Graph rows beneath the directory prefix (the exact-file rows
			// are already gone via deleteGraphRowsForFile above).
			w.deleteGraphRowsUnderPrefix(ctx, col, filePath)

			// Drop this workspace's fingerprints for the whole subtree so a
			// re-created file is re-indexed from scratch (#714: other
			// workspaces watching the same paths keep their own entries).
			prefix := filePath + string(os.PathSeparator)
			w.fileCacheMu.Lock()
			for cachedPath := range w.fileCache {
				if cachedPath == filePath || strings.HasPrefix(cachedPath, prefix) {
					byWorkspace := w.fileCache[cachedPath]
					delete(byWorkspace, col.workspaceHash)
					if len(byWorkspace) == 0 {
						delete(w.fileCache, cachedPath)
					}
				}
			}
			w.fileCacheMu.Unlock()
			continue
		}

		// Mock-querier unit tests construct a Watcher without a raw *sql.DB;
		// fall back to the exact-document querier path there. Production
		// New() always supplies db.
		doc, err := w.queries.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{
			SourcePath:    filePath,
			WorkspaceHash: col.workspaceHash,
		})
		if err != nil {
			// Every workspace sharing this path gets its own document lookup;
			// one workspace missing the doc must not skip the others (#714).
			if !errors.Is(err, sql.ErrNoRows) {
				w.logger.Warn().Err(err).Str("file", filePath).Msg("cleanupDeletedPath: get document failed")
			}
			continue
		}

		if err := w.queries.DeleteChunksByDocumentID(ctx, sqlc.DeleteChunksByDocumentIDParams{
			DocumentID:    doc.ID,
			WorkspaceHash: col.workspaceHash,
		}); err != nil {
			w.logger.Warn().Err(err).Str("file", filePath).Msg("cleanupDeletedPath: delete chunks failed")
		}

		if _, err := w.queries.DeleteDocumentByIDAndWorkspace(ctx, sqlc.DeleteDocumentByIDAndWorkspaceParams{
			ID:            doc.ID,
			WorkspaceHash: col.workspaceHash,
		}); err != nil {
			w.logger.Warn().Err(err).Str("file", filePath).Msg("cleanupDeletedPath: delete document failed")
		}

		w.logger.Info().Str("file", filePath).Str("doc_id", doc.ID.String()).Msg("cleaned up deleted document")
	}
}

// deleteGraphRowsUnderPrefix removes graph_edges + function_flowcharts for
// every file beneath dirPath, matching source_file in both stored forms
// (workspace-relative and absolute). starts_with is a literal prefix match —
// LIKE would treat '_' and '%' in real file names as wildcards and over-match.
func (w *Watcher) deleteGraphRowsUnderPrefix(ctx context.Context, col watchedCollection, dirPath string) {
	if w.db == nil {
		return
	}
	prefix := filepath.Clean(dirPath) + "/"
	relPrefix := collRelFile(col.dirPath, filepath.Clean(dirPath)) + "/"
	if _, err := w.deleteGraphEdges(ctx,
		`DELETE FROM graph_edges ge
		 USING graph_nodes sf
		 WHERE ge.workspace_id = resolve_workspace_short_id($1)
		   AND ge.source_file_id = sf.id
		   AND (starts_with(sf.node_key, $2) OR starts_with(sf.node_key, $3))`,
		col.workspaceHash, prefix, relPrefix); err != nil {
		w.logger.Warn().Err(err).Str("prefix", prefix).Msg("deleteGraphRowsUnderPrefix: delete graph edges failed")
	}
	if _, err := w.db.ExecContext(ctx,
		`DELETE FROM function_flowcharts WHERE workspace_hash = $1 AND (starts_with(source_file, $2) OR starts_with(source_file, $3))`,
		col.workspaceHash, prefix, relPrefix); err != nil {
		w.logger.Warn().Err(err).Str("prefix", prefix).Msg("deleteGraphRowsUnderPrefix: delete flowcharts failed")
	}
}

// markRubyStale makes the next scan of every collection of workspaceHash run
// the Ruby cross-file pass. The pass reads the contains, calls and http edges
// of the whole workspace, whatever language or collection they come from, so
// any graph change counts. Call it after the change is committed: a pass that
// began earlier may have missed it.
func (w *Watcher) markRubyStale(workspaceHash string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for key := range w.rubyCurrent {
		if key.workspaceHash == workspaceHash {
			delete(w.rubyCurrent, key)
		}
	}
}

// deleteGraphEdges runs a graph_edges DELETE whose $1 is workspaceHash and
// marks the Ruby pass stale if it removed, or may have removed, any row.
func (w *Watcher) deleteGraphEdges(ctx context.Context, query, workspaceHash string, args ...any) (sql.Result, error) {
	res, err := w.db.ExecContext(ctx, query, append([]any{workspaceHash}, args...)...)
	if err != nil {
		w.markRubyStale(workspaceHash)
		return nil, err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		w.markRubyStale(workspaceHash)
	}
	return res, nil
}

// cleanupIgnoredDir runs cleanupPathPrefix for an ignored directory unless an
// earlier scan already did. The directory is recorded before the purge and
// dropped again when it fails, so a ForgetCleanedDirs that lands meanwhile is
// not overwritten.
func (w *Watcher) cleanupIgnoredDir(ctx context.Context, col watchedCollection, dirPath string) (graphClean bool) {
	key := col.key()
	w.mu.Lock()
	if w.cleanedDirs[key][dirPath] {
		w.mu.Unlock()
		return true
	}
	if w.cleanedDirs[key] == nil {
		w.cleanedDirs[key] = make(map[string]bool)
	}
	w.cleanedDirs[key][dirPath] = true
	w.mu.Unlock()

	if w.cleanupPathPrefix(ctx, col, dirPath) {
		return true
	}
	w.forgetCleanedDir(col, dirPath)
	return false
}

// forgetCleanedDir makes the next scan purge dirPath again if it is ignored.
// Walks that write rows call it for every directory they admit, since the
// ignore rules may have changed after the scan.
func (w *Watcher) forgetCleanedDir(col watchedCollection, dirPath string) {
	w.mu.Lock()
	delete(w.cleanedDirs[col.key()], dirPath)
	w.mu.Unlock()
}

// ForgetCleanedDirsAbove is forgetCleanedDir for every remembered directory that
// contains sourcePath. The code summarizer calls it for each summary it stores:
// the source may have been ignored and purged while the model was working.
// Summaries of files outside purged directories change nothing.
func (w *Watcher) ForgetCleanedDirsAbove(workspaceHash, sourcePath string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for key, dirs := range w.cleanedDirs {
		if key.workspaceHash != workspaceHash {
			continue
		}
		for dir := range dirs {
			if strings.HasPrefix(sourcePath, dir+"/") {
				delete(dirs, dir)
			}
		}
	}
}

// ForgetCleanedDirs makes the next scan purge every ignored directory of
// workspaceHash again. Writers that run alongside the scans and may add rows
// under a directory a scan ignores call it when they are done.
func (w *Watcher) ForgetCleanedDirs(workspaceHash string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for key := range w.cleanedDirs {
		if key.workspaceHash == workspaceHash {
			delete(w.cleanedDirs, key)
		}
	}
}

// cleanupPathPrefix deletes all documents+chunks whose source_path starts
// with the given directory prefix. Called when shouldSkip matches a
// directory — files inside are not walked individually.
func (w *Watcher) cleanupPathPrefix(ctx context.Context, col watchedCollection, dirPath string) (graphClean bool) {
	prefix := filepath.Clean(dirPath) + "/"

	// starts_with is a literal prefix match — LIKE would treat '_' and '%'
	// in real file names as wildcards and delete sibling paths (#768 review).
	if _, err := w.db.ExecContext(ctx,
		`DELETE FROM chunks WHERE document_id IN (
			SELECT id FROM documents WHERE starts_with(source_path, $1) AND workspace_hash = $2
		)`, prefix, col.workspaceHash); err != nil {
		w.logger.Warn().Err(err).Str("prefix", prefix).Msg("cleanupPathPrefix: delete chunks failed")
	}

	res, err := w.db.ExecContext(ctx,
		`DELETE FROM documents WHERE starts_with(source_path, $1) AND workspace_hash = $2`,
		prefix, col.workspaceHash)
	if err != nil {
		w.logger.Warn().Err(err).Str("prefix", prefix).Msg("cleanupPathPrefix: delete documents failed")
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		w.logger.Debug().Str("prefix", prefix).Int64("deleted", n).Msg("cleaned up documents under ignored directory")
	}

	// Graph rows have no FK to documents (issue #535); sweep them under the same
	// prefix. source_file is stored workspace-relative or absolute, so match both.
	relPrefix := collRelFile(col.dirPath, filepath.Clean(dirPath)) + "/"
	graphClean = true
	if _, err := w.deleteGraphEdges(ctx,
		`DELETE FROM graph_edges ge
		 USING graph_nodes sf
		 WHERE ge.workspace_id = resolve_workspace_short_id($1)
		   AND ge.source_file_id = sf.id
		   AND (starts_with(sf.node_key, $2) OR starts_with(sf.node_key, $3))`,
		col.workspaceHash, prefix, relPrefix); err != nil {
		w.logger.Warn().Err(err).Str("prefix", prefix).Msg("cleanupPathPrefix: delete graph edges failed")
		graphClean = false
	}
	if _, err := w.db.ExecContext(ctx,
		`DELETE FROM function_flowcharts WHERE workspace_hash = $1 AND (starts_with(source_file, $2) OR starts_with(source_file, $3))`,
		col.workspaceHash, prefix, relPrefix); err != nil {
		w.logger.Warn().Err(err).Str("prefix", prefix).Msg("cleanupPathPrefix: delete flowcharts failed")
		graphClean = false
	}

	// Drop only this workspace's fingerprints under the prefix — a second
	// workspace watching the same paths keeps its own entries (#714).
	w.fileCacheMu.Lock()
	for cachedPath := range w.fileCache {
		if strings.HasPrefix(cachedPath, prefix) {
			byWorkspace := w.fileCache[cachedPath]
			delete(byWorkspace, col.workspaceHash)
			if len(byWorkspace) == 0 {
				delete(w.fileCache, cachedPath)
			}
		}
	}
	w.fileCacheMu.Unlock()
	return graphClean
}

// hasGraphRowsForFile reports whether graph rows exist for a single file in
// either stored source_file form. A failed lookup reports true, so a file that
// may hold stale rows is never called clean.
func (w *Watcher) hasGraphRowsForFile(ctx context.Context, col watchedCollection, filePath string) bool {
	relFile := collRelFile(col.dirPath, filePath)
	var exists bool
	err := w.db.QueryRowContext(ctx,
		`SELECT EXISTS (
			SELECT 1 FROM graph_edges ge
			JOIN graph_nodes sf ON sf.id = ge.source_file_id
			WHERE ge.workspace_id = resolve_workspace_short_id($1)
			  AND sf.node_key = ANY($2::text[]))`,
		col.workspaceHash, []string{relFile, filePath}).Scan(&exists)
	if err != nil {
		w.logger.Warn().Err(err).Str("file", filePath).Msg("hasGraphRowsForFile: lookup failed")
		return true
	}
	return exists
}

// deleteGraphRowsForFile removes graph_edges + function_flowcharts for a single
// file across both stored source_file formats — workspace-relative (as written
// by extractAndUpsertEdges) and absolute. Best-effort: logs and continues on
// error. Uses raw SQL (like cleanupPathPrefix) because these deletes are not on
// the WatcherQuerier interface and run outside the extraction transaction.
func (w *Watcher) deleteGraphRowsForFile(ctx context.Context, col watchedCollection, filePath string) (ok bool) {
	if w.db == nil {
		// The mock-querier unit tests construct a Watcher without a raw *sql.DB;
		// graph-row deletion needs it. Production New() always supplies one.
		return true
	}
	ok = true
	relFile := collRelFile(col.dirPath, filePath)
	forms := []string{relFile}
	if filePath != relFile {
		forms = append(forms, filePath)
	}
	if _, err := w.deleteGraphEdges(ctx,
		`DELETE FROM graph_edges ge
		 USING graph_nodes sf
		 WHERE ge.workspace_id = resolve_workspace_short_id($1)
		   AND ge.source_file_id = sf.id
		   AND sf.node_key = ANY($2::text[])`,
		col.workspaceHash, forms); err != nil {
		w.logger.Warn().Err(err).Str("file", filePath).Msg("deleteGraphRowsForFile: delete graph edges failed")
		ok = false
	}
	if _, err := w.db.ExecContext(ctx,
		`DELETE FROM function_flowcharts WHERE workspace_hash = $1 AND source_file = ANY($2::text[])`,
		col.workspaceHash, forms); err != nil {
		w.logger.Warn().Err(err).Str("file", filePath).Msg("deleteGraphRowsForFile: delete flowcharts failed")
		ok = false
	}
	return ok
}

// processFile indexes one file. It reports whether the file's graph edges are
// known current: extracted and persisted just now, or a file full re-extraction
// would not extract either (binary extension, non-regular, outside the
// collection). A skipped unchanged file, an oversized file or a file with
// non-UTF8 content (their old edges stay until a full re-extraction replaces
// them), a read or stat failure and an extraction error report false, so a scan can tell whether it covered the whole workspace
// (#775).
func (w *Watcher) processFile(ctx context.Context, col watchedCollection, filePath string) (edgesCurrent bool) {
	if isBinaryExtension(filePath) {
		w.logger.Debug().Str("file", filePath).Msg("skipping binary file (extension)")
		return true
	}

	// Lstat first so a symlink is seen as one: its target must resolve inside
	// the collection root before anything about it is stat'ed or read (#655).
	info, err := os.Lstat(filePath)
	if err != nil {
		w.logger.Warn().Err(err).Str("file", filePath).Msg("stat failed, skipping")
		return
	}
	containmentChecked := false
	if info.Mode()&os.ModeSymlink != 0 {
		// A symlink to a directory (bazel-*, Nix result, …) was never indexed:
		// WalkDir does not descend into it. Skip it before the containment gate
		// so it costs neither a Warn nor a purge round trip on every scan.
		target, statErr := os.Stat(filePath)
		if statErr == nil && target.IsDir() {
			w.logger.Debug().Str("file", filePath).Msg("skipping symlink to directory")
			return true
		}
		if skip, purge := w.skipResolved(col, filePath); skip {
			if purge {
				return w.cleanupIgnoredDocument(ctx, col, filePath)
			}
			return true
		}
		containmentChecked = true
		if statErr != nil {
			w.logger.Warn().Err(statErr).Str("file", filePath).Msg("stat failed, skipping")
			return
		}
		info = target
	}

	if info.IsDir() {
		return true
	}
	// A FIFO blocks the read forever; sockets and devices are not content
	// either (#675). info is the resolved target for a symlink.
	if !info.Mode().IsRegular() {
		w.logger.Debug().Str("file", filePath).Msg("skipping non-regular file")
		return true
	}

	// Re-detect frameworks when manifest files change (go.mod, package.json).
	// The refreshed list is stored on the collection and consumed per-file by
	// ExtractEdgesForFrameworks; no global extractor state is mutated.
	if w.frameworkDetector != nil {
		if base := filepath.Base(filePath); base == "go.mod" || base == "package.json" || base == "Gemfile" {
			fws := w.frameworkDetector.Detect(col.dirPath)
			w.logger.Debug().Strs("frameworks", fws).Str("file", filePath).Msg("framework re-detection triggered by manifest change")
			w.mu.Lock()
			key := col.key()
			// The collection may have been unwatched mid-scan; never write a
			// tombstone entry (zero dirPath) back into the map (#714 review).
			if updated, ok := w.collections[key]; ok {
				updated.detectedFrameworks = fws
				w.collections[key] = updated
			}
			w.mu.Unlock()
		}
	}

	// Fast-path: skip if mtime+size unchanged (biggest perf win from issue #375)
	w.fileCacheMu.RLock()
	cached, exists := w.fileCache[filePath][col.workspaceHash]
	w.fileCacheMu.RUnlock()

	if exists && cached.Size == info.Size() && sameMtime(cached.ModTime, info.ModTime()) {
		return
	}

	if info.Size() > w.maxFileSize {
		w.logger.Warn().
			Str("file", filePath).
			Int64("size", info.Size()).
			Int64("max", w.maxFileSize).
			Msg("file exceeds max size, skipping")
		return false
	}

	// Defence in depth for a leaf that is not itself a symlink. scanCollection,
	// the only caller today, cannot hand over a file beneath a symlinked
	// directory (WalkDir never descends into one), so this only fires if a
	// directory is swapped for a symlink between the walk listing it and this
	// read, or if a future caller passes a path that did not come from the walk.
	// It sits after the unchanged-file fast path, so a steady scan never pays
	// for it.
	if !containmentChecked {
		if skip, purge := w.skipResolved(col, filePath); skip {
			if purge {
				return w.cleanupIgnoredDocument(ctx, col, filePath)
			}
			return true
		}
	}

	content, err := os.ReadFile(filePath)
	if err != nil {
		w.logger.Warn().Err(err).Str("file", filePath).Msg("read failed, skipping")
		return
	}

	if isBinaryContent(content) {
		w.logger.Warn().Str("file", filePath).Msg("skipping binary file (non-UTF8 content)")
		return false
	}

	sum := sha256.Sum256(content)
	contentHash := hex.EncodeToString(sum[:])

	existing, err := w.queries.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{
		SourcePath:    filePath,
		WorkspaceHash: col.workspaceHash,
	})
	if err == nil && existing.ContentHash == contentHash {
		// Backfill the persisted mtime+size fingerprint when missing or stale so
		// the DB-warmed fast-path (warmFileCacheFromDB) can skip this file on the
		// next restart. Without this, unchanged files — and rows indexed before
		// migration 00029 — keep NULL mod_time/file_size forever (warmed stays 0).
		// Only mod_time/file_size are written; title/content/updated_at are left
		// intact so the documents_title_propagate trigger does not re-rank chunks.
		if !existing.ModTime.Valid || !existing.FileSize.Valid ||
			existing.FileSize.Int64 != info.Size() ||
			!sameMtime(existing.ModTime.Time, info.ModTime()) {
			if upErr := w.queries.UpdateDocumentFileState(ctx, sqlc.UpdateDocumentFileStateParams{
				SourcePath:    filePath,
				WorkspaceHash: col.workspaceHash,
				ModTime:       sql.NullTime{Time: info.ModTime(), Valid: true},
				FileSize:      sql.NullInt64{Int64: info.Size(), Valid: true},
			}); upErr != nil {
				w.logger.Warn().Err(upErr).Str("file", filePath).Msg("backfill file fingerprint failed")
			}
		}
		w.setFileCacheEntry(filePath, col.workspaceHash, fileState{ModTime: info.ModTime(), Size: info.Size(), Hash: contentHash})
		return
	}

	if w.graphRegistry != nil {
		edgesCurrent = w.extractAndUpsertEdges(ctx, col, filePath, content, false) == nil
	}

	chunks := w.chunkContent(string(content), filePath)
	title := filepath.Base(filePath)
	meta := pqtype.NullRawMessage{RawMessage: []byte(`{}`), Valid: true}

	params := sqlc.UpsertDocumentBySourcePathParams{
		WorkspaceHash: col.workspaceHash,
		ContentHash:   contentHash,
		Title:         title,
		Content:       string(content),
		SourcePath:    filePath,
		Collection:    col.name,
		Tags:          []string{},
		Metadata:      meta,
		ModTime:       sql.NullTime{Time: info.ModTime(), Valid: true},
		FileSize:      sql.NullInt64{Int64: info.Size(), Valid: true},
	}

	var chunkIDs []uuid.UUID
	if w.db != nil {
		ids, err := w.upsertWithTx(ctx, col.workspaceHash, filePath, params, chunks, meta)
		if err != nil {
			w.logger.Error().Err(err).Str("file", filePath).Msg("index failed")
			return
		}
		chunkIDs = ids
	} else {
		ids, err := w.upsertWithoutTx(ctx, col.workspaceHash, params, chunks, meta)
		if err != nil {
			w.logger.Error().Err(err).Str("file", filePath).Msg("index failed")
			return
		}
		chunkIDs = ids
	}

	w.publishFileEvent(col.workspaceHash, filePath, "modified")

	w.setFileCacheEntry(filePath, col.workspaceHash, fileState{ModTime: info.ModTime(), Size: info.Size(), Hash: contentHash})

	w.logger.Info().
		Str("file", filePath).
		Str("collection", col.name).
		Int("chunks", len(chunkIDs)).
		Msg("indexed file")

	if w.embedQueue != nil {
		for _, id := range chunkIDs {
			w.embedQueue.Enqueue(id)
		}
	}

	w.extractAndInsertEntities(ctx, col.workspaceHash, chunks, chunkIDs)

	if w.symbolRegistry != nil {
		numSyms, _ := w.extractAndUpsertSymbols(ctx, col, filePath, content)
		if numSyms > 0 && w.summarizeNotify != nil {
			w.summarizeNotify()
		}
	}
	if w.graphRegistry != nil {
		if w.graphRegistry.HasControlFlowExtractors() {
			w.extractAndUpsertCFGs(ctx, col, filePath, content)
		}
		if w.flowNotify != nil {
			w.markFlowPending(col.workspaceHash)
		}
	}
	return edgesCurrent
}

// extractAndUpsertSymbols parses filePath for language symbols and upserts them
// as summary-eligible chunks. Returns the number of symbols found so callers can
// avoid waking the code-summarization worker for files with none (e.g. JSON/text).
// complete is false when extraction errored or any symbol failed to persist —
// the caller's symbol docs are then only partially current.
func (w *Watcher) extractAndUpsertSymbols(ctx context.Context, col watchedCollection, filePath string, content []byte) (int, bool) {
	syms, err := w.symbolRegistry.Extract(filePath, content)
	if err != nil {
		w.logger.Warn().Err(err).Str("file", filePath).Msg("symbol extraction failed")
		return 0, false
	}
	if len(syms) == 0 {
		return 0, true
	}

	complete := true
	for _, s := range syms {
		metaBytes, _ := json.Marshal(map[string]string{
			"source_type": "symbol",
			"kind":        string(s.Kind),
			"language":    s.Language,
			"signature":   s.Signature,
			"line":        strconv.Itoa(s.Line),
			"end_line":    strconv.Itoa(s.EndLine),
		})
		sourcePath := filePath + "?symbol=" + s.Name + "&kind=" + string(s.Kind)
		sum := sha256.Sum256([]byte(sourcePath + s.Signature))
		params := sqlc.UpsertDocumentBySourcePathParams{
			WorkspaceHash: col.workspaceHash,
			ContentHash:   hex.EncodeToString(sum[:]),
			Title:         s.Name,
			Content:       s.Signature,
			SourcePath:    sourcePath,
			Collection:    col.name,
			Tags:          []string{"symbol", s.Language, string(s.Kind)},
			Metadata:      pqtype.NullRawMessage{RawMessage: metaBytes, Valid: true},
		}
		docRow, err := w.queries.UpsertDocumentBySourcePath(ctx, params)
		if err != nil {
			w.logger.Warn().Err(err).Str("symbol", s.Name).Msg("symbol upsert failed")
			complete = false
			continue
		}

		chunks := w.chunkContent(s.Signature, sourcePath)
		if len(chunks) == 0 {
			continue
		}
		chunkMeta := pqtype.NullRawMessage{RawMessage: metaBytes, Valid: true}
		chunkIDs, err := w.writeChunks(ctx, w.queries, docRow.ID, col.workspaceHash, chunks, chunkMeta)
		if err != nil {
			w.logger.Warn().Err(err).Str("symbol", s.Name).Msg("symbol chunk write failed")
			complete = false
			continue
		}
		if w.embedQueue != nil {
			for _, id := range chunkIDs {
				w.embedQueue.Enqueue(id)
			}
		}
	}

	w.logger.Info().
		Str("file", filePath).
		Int("symbols", len(syms)).
		Msg("symbols extracted")

	return len(syms), complete
}

// aliasIndexEntry guards a single collection root's *graph.AliasIndex build
// with a sync.Once, so concurrent cold-cache callers for the same dirPath
// block on one BuildAliasIndex walk instead of each running (and discarding)
// their own redundant disk walk.
type aliasIndexEntry struct {
	once sync.Once
	idx  *graph.AliasIndex
}

// aliasIndexFor returns the cached *graph.AliasIndex for a collection root,
// building it (once) on first use via graph.BuildAliasIndex. Building walks
// dirPath for tsconfig.json/jsconfig.json — cheap relative to the file watch
// itself, but still only paid once per collection rather than per file.
func (w *Watcher) aliasIndexFor(workspaceHash, dirPath string) *graph.AliasIndex {
	val, _ := w.aliasIndexes.LoadOrStore(collectionKey{workspaceHash: workspaceHash, dirPath: dirPath}, &aliasIndexEntry{})
	entry := val.(*aliasIndexEntry)
	entry.once.Do(func() {
		idx, err := graph.BuildAliasIndex(dirPath)
		if err != nil {
			w.logger.Warn().Err(err).Str("dir", dirPath).Msg("alias index build failed, imports will not be resolved via aliases")
			idx = &graph.AliasIndex{}
		}
		entry.idx = idx
	})
	return entry.idx
}

// buildEdgeMetadata merges e.Metadata (if non-nil) with {"line", "language"},
// giving the caller-supplied fields priority but always including line+language.
func buildEdgeMetadata(e graph.Edge) ([]byte, error) {
	merged := make(map[string]any, len(e.Metadata)+2)
	for k, v := range e.Metadata {
		merged[k] = v
	}
	merged["line"] = e.Line
	merged["language"] = e.Language
	return json.Marshal(merged)
}

func (w *Watcher) extractAndUpsertEdges(ctx context.Context, col watchedCollection, filePath string, content []byte, quiet bool) error {
	log := w.logger
	if quiet {
		log = zerolog.Nop()
	}
	relPath, err := filepath.Rel(col.dirPath, filePath)
	if err != nil {
		relPath = filePath
	}
	relFile := filepath.ToSlash(relPath)
	isRuby := filepath.Ext(filePath) == ".rb"
	if isRuby {
		defer w.markRubyStale(col.workspaceHash)
	}

	ic := graph.ImportContext{
		AliasMap: w.aliasIndexFor(col.workspaceHash, col.dirPath).AliasMapFor(relFile),
		Exists:   graph.DiskExistsChecker(col.dirPath),
		ReadFile: func(workspaceRelPath string) ([]byte, error) {
			p := filepath.Join(col.dirPath, filepath.FromSlash(workspaceRelPath))
			if skip, _ := w.skipResolved(col, p); skip || !isRegularFile(p) {
				return nil, fmt.Errorf("%s is not readable for indexing", workspaceRelPath)
			}
			return os.ReadFile(p)
		},
	}
	edges, err := w.graphRegistry.ExtractEdgesForFrameworksWithImports(relFile, content, col.detectedFrameworks, ic)
	if err != nil {
		log.Warn().Err(err).Str("file", filePath).Msg("graph edge extraction failed")
		return fmt.Errorf("extract graph edges for %s: %w", filePath, err)
	}
	if !isRuby && (len(edges) > 0 || w.hasGraphRowsForFile(ctx, col, filePath)) {
		defer w.markRubyStale(col.workspaceHash)
	}

	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		log.Warn().Err(err).Str("file", filePath).Msg("graph tx begin failed")
		return fmt.Errorf("begin graph tx for %s: %w", filePath, err)
	}
	defer tx.Rollback() //nolint:errcheck

	tq := sqlc.New(tx)
	for _, sf := range []string{relFile, filePath} {
		if err := tq.DeleteGraphEdgesByFile(ctx, sqlc.DeleteGraphEdgesByFileParams{
			WorkspaceHash: col.workspaceHash,
			SourceFile:    sf,
		}); err != nil {
			log.Warn().Err(err).Str("file", filePath).Msg("graph edge delete failed")
			return fmt.Errorf("delete graph edges for %s: %w", filePath, err)
		}
	}

	for _, e := range edges {
		meta, _ := buildEdgeMetadata(e)
		if err := tq.UpsertGraphEdge(ctx, sqlc.UpsertGraphEdgeParams{
			WorkspaceHash: col.workspaceHash,
			SourceNode:    e.SourceNode,
			TargetNode:    e.TargetNode,
			EdgeType:      string(e.Kind),
			SourceFile:    e.SourceFile,
			Metadata:      meta,
		}); err != nil {
			log.Warn().Err(err).Str("edge", e.SourceNode+"->"+e.TargetNode).Msg("graph edge upsert failed, rolling back")
			return fmt.Errorf("upsert graph edge for %s: %w", filePath, err)
		}
	}

	if err := tx.Commit(); err != nil {
		log.Warn().Err(err).Str("file", filePath).Msg("graph tx commit failed")
		return fmt.Errorf("commit graph edges for %s: %w", filePath, err)
	}

	log.Info().
		Str("file", filePath).
		Int("edges", len(edges)).
		Msg("graph edges extracted")
	return nil
}

// extractAndUpsertCFGs extracts per-function control-flow graphs for a JS/TS
// file and replaces any previously stored flowcharts for that file. Mirrors
// extractAndUpsertEdges: delete-by-file then upsert, all inside one tx.
func (w *Watcher) extractAndUpsertCFGs(ctx context.Context, col watchedCollection, filePath string, content []byte) {
	relPath, err := filepath.Rel(col.dirPath, filePath)
	if err != nil {
		relPath = filePath
	}
	relFile := filepath.ToSlash(relPath)

	cfgs, err := w.graphRegistry.ExtractCFGs(relFile, content)
	if err != nil {
		w.logger.Warn().Err(err).Str("file", filePath).Msg("cfg extraction failed")
		return
	}

	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		w.logger.Warn().Err(err).Str("file", filePath).Msg("cfg tx begin failed")
		return
	}
	defer tx.Rollback() //nolint:errcheck

	tq := sqlc.New(tx)
	if err := tq.DeleteFunctionFlowchartsByFile(ctx, sqlc.DeleteFunctionFlowchartsByFileParams{
		WorkspaceHash: col.workspaceHash,
		SourceFile:    relFile,
	}); err != nil {
		w.logger.Warn().Err(err).Str("file", filePath).Msg("cfg delete failed")
		return
	}

	for _, cfg := range cfgs {
		cfgJSON, mErr := json.Marshal(cfg)
		if mErr != nil {
			w.logger.Warn().Err(mErr).Str("entry", cfg.Entry).Msg("cfg marshal failed, skipping")
			continue
		}
		if err := tq.UpsertFunctionFlowchart(ctx, sqlc.UpsertFunctionFlowchartParams{
			WorkspaceHash: col.workspaceHash,
			Entry:         cfg.Entry,
			SourceFile:    relFile,
			StartLine:     int32(cfg.StartLine),
			EndLine:       int32(cfg.EndLine),
			Status:        cfg.Status,
			Cfg:           cfgJSON,
		}); err != nil {
			w.logger.Warn().Err(err).Str("entry", cfg.Entry).Msg("cfg upsert failed, rolling back")
			return
		}
	}

	if err := tx.Commit(); err != nil {
		w.logger.Warn().Err(err).Str("file", filePath).Msg("cfg tx commit failed")
		return
	}

	if len(cfgs) > 0 {
		w.logger.Info().
			Str("file", filePath).
			Int("flowcharts", len(cfgs)).
			Msg("control-flow graphs extracted")
	}
}

// ReextractSymbolsForWorkspace re-runs symbol extraction for every file in the
// workspace's collections, bypassing the content-hash early-exit. Returns the
// number of files processed.
func (w *Watcher) ReextractSymbolsForWorkspace(ctx context.Context, workspaceHash string) int {
	if w.symbolRegistry == nil {
		return 0
	}
	ctx, release := w.leaseWorkspace(ctx, workspaceHash)
	defer release()
	defer w.ForgetCleanedDirs(workspaceHash)

	w.mu.Lock()
	var cols []watchedCollection
	for _, col := range w.collections {
		if col.workspaceHash == workspaceHash {
			cols = append(cols, col)
		}
	}
	w.mu.Unlock()

	var count int
	for _, col := range cols {
		col = col.withRealRoot()
		adm := newWalkAdmitter(col.filter)
		_ = filepath.WalkDir(col.dirPath, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				return nil
			}
			if adm.ignore(path, d.IsDir()) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			if info, ierr := d.Info(); ierr == nil && info.Size() > w.maxFileSize {
				return nil
			}
			if d.Type()&fs.ModeSymlink != 0 {
				if skip, _ := w.skipResolved(col, path); skip {
					return nil
				}
			}
			if !d.Type().IsRegular() && !isRegularFile(path) {
				return nil
			}
			content, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			w.extractAndUpsertSymbols(ctx, col, path, content)
			count++
			return nil
		})
	}
	return count
}

// backfillSymbolSpans repairs symbol documents written before #539 added
// line/end_line metadata — the content-hash early exit in processFile skips
// their parent files on every scan, so a restart alone never re-extracts
// them (issue #584). It runs once at startup, after the initial processAll,
// and the symbol docs follow the file doc: when the parent file doc is
// gone the row is deleted without a read; while it exists the stale docs
// are deleted only after a complete re-extraction. Every other outcome —
// an ignored, unresolvable, missing, non-regular, oversized, binary or
// unreadable file, an unsupported extension, or a partial upsert — keeps
// the docs for a later start, because deleting them is irreversible: the
// file's unchanged content hash keeps it off every subsequent scan. Once
// the parent doc is gone, !ParentIndexed cleans the row up on a later
// start.
func (w *Watcher) backfillSymbolSpans(ctx context.Context) {
	if w.symbolRegistry == nil {
		return
	}

	w.mu.Lock()
	cols := make([]watchedCollection, 0, len(w.collections))
	for _, col := range w.collections {
		cols = append(cols, col)
	}
	w.mu.Unlock()

	for _, col := range cols {
		w.backfillCollectionSymbolSpans(ctx, col)
		if ctx.Err() != nil {
			return
		}
	}
}

// backfillCollectionSymbolSpans is backfillSymbolSpans for one collection,
// under its workspace's lease. A reset of the workspace stops it early.
func (w *Watcher) backfillCollectionSymbolSpans(ctx context.Context, col watchedCollection) {
	ctx, release, ok := w.tryLeaseWorkspace(ctx, col.workspaceHash)
	if !ok {
		w.mu.Lock()
		if _, registered := w.collections[col.key()]; registered {
			w.dirty[col.key()] = true
			if w.startupBackfillPending == nil {
				w.startupBackfillPending = make(map[collectionKey]bool)
			}
			w.startupBackfillPending[col.key()] = true
		}
		w.mu.Unlock()
		return
	}
	defer release()
	w.mu.Lock()
	pending := w.startupBackfillPending[col.key()]
	w.mu.Unlock()
	if pending {
		return
	}
	w.backfillCollectionSymbolSpansLeased(ctx, col)
}

func (w *Watcher) backfillCollectionSymbolSpansLeased(ctx context.Context, col watchedCollection) {
	col = col.withRealRoot()
	rows, err := w.queries.ListFilesWithStaleSymbolSpans(ctx, sqlc.ListFilesWithStaleSymbolSpansParams{
		WorkspaceHash: col.workspaceHash,
		Collection:    col.name,
	})
	if err != nil {
		w.logger.Warn().Err(err).Str("collection", col.name).Msg("stale symbol span query failed")
		return
	}
	var repaired, removed int64
	for _, row := range rows {
		if ctx.Err() != nil {
			return
		}
		path := row.FilePath
		keep := func(msg string) {
			w.logger.Debug().Str("file", path).Msg("stale symbol docs kept: " + msg)
		}
		remove := func() { removed += w.deleteStaleSymbolSpanDocs(ctx, col, path) }
		// The initial scan deleted the file doc of every ignored file,
		// so a missing parent means the file is not admitted — drop its
		// stale symbols without reading it.
		if !row.ParentIndexed {
			remove()
			continue
		}
		// The file doc exists, so only a complete re-extraction proves
		// the stale docs are orphans. Everything else keeps them —
		// starting with files the initial scan never admitted at all:
		// their doc survived because the walk could not reach them
		// (unreadable parent, transient cleanup failure), not because
		// they passed admission.
		w.mu.Lock()
		admittedByScan := w.startupAdmitted[col.key()][path]
		w.mu.Unlock()
		if !admittedByScan {
			keep("not admitted by initial scan")
			continue
		}
		if col.filter != nil && col.filter.ShouldSkip(path, false) {
			keep("ignored by collection filter")
			continue
		}
		if skip, _ := w.skipResolved(col, path); skip {
			keep("path cannot be resolved")
			continue
		}
		info, statErr := os.Stat(path)
		switch {
		case statErr != nil:
			w.logger.Debug().Err(statErr).Str("file", path).Msg("stale symbol docs kept: stat failed")
			continue
		case !info.Mode().IsRegular():
			keep("not a regular file")
			continue
		case info.Size() > w.maxFileSize:
			keep("file exceeds max_file_size")
			continue
		}
		if !w.symbolRegistry.Supports(filepath.Ext(path)) {
			keep("no extractor for extension")
			continue
		}
		if isBinaryExtension(path) {
			keep("binary extension")
			continue
		}
		content, err := os.ReadFile(path)
		if err != nil {
			w.logger.Debug().Err(err).Str("file", path).Msg("stale symbol docs kept: read failed")
			continue
		}
		if isBinaryContent(content) {
			keep("binary content")
			continue
		}
		n, complete := w.extractAndUpsertSymbols(ctx, col, path, content)
		if n > 0 {
			repaired++
		}
		if !complete {
			w.logger.Warn().Str("file", path).Msg("stale symbol docs kept: re-extraction incomplete")
			continue
		}
		// Re-emitted symbols carry end_line and survive; whatever this
		// deletes was an orphan for a symbol no longer emitted.
		remove()
	}
	if repaired > 0 || removed > 0 {
		w.logger.Info().Str("collection", col.name).
			Int64("repaired", repaired).Int64("removed", removed).
			Msg("backfilled stale symbol line spans")
	}
}

// deleteStaleSymbolSpanDocs removes the pre-#539 symbol docs still lacking a
// span for filePath. Symbols just re-emitted carry end_line and survive, so
// whatever this deletes was an orphan for a symbol no longer emitted.
func (w *Watcher) deleteStaleSymbolSpanDocs(ctx context.Context, col watchedCollection, filePath string) int64 {
	n, err := w.queries.DeleteStaleSymbolSpanDocs(ctx, sqlc.DeleteStaleSymbolSpanDocsParams{
		WorkspaceHash: col.workspaceHash,
		Collection:    col.name,
		FilePath:      filePath,
	})
	if err != nil {
		w.logger.Warn().Err(err).Str("file", filePath).Msg("stale symbol doc delete failed")
		return 0
	}
	return n
}

// ReextractEdgesForWorkspace re-runs graph edge extraction for every file in
// the workspace's collections, bypassing the content-hash early-exit. This is
// needed when a new extractor is added after the workspace was already indexed.
// Returns the number of files processed.
//
// It uses the exact same admission gate as scanCollection (nested gitignore
// stack + max_file_size) so this path can never index a file the startup scan
// would skip (issue #535). After a clean walk it sweeps graph rows for files
// that were not admitted, reconciling orphans left by earlier index runs or by
// files that became gitignored/oversized/deleted.
func (w *Watcher) ReextractEdgesForWorkspace(ctx context.Context, workspaceHash string) int {
	ctx, release := w.leaseWorkspace(ctx, workspaceHash)
	defer release()
	defer w.ForgetCleanedDirs(workspaceHash)
	// A scan's Ruby pass running alongside may commit last with older inputs.
	defer w.markRubyStale(workspaceHash)
	res := w.reextractEdges(ctx, workspaceHash)
	if w.graphRegistry != nil {
		w.resolveExpressMounts(ctx, workspaceHash)
	}
	return res.Count
}

// reextractEdges is ReextractEdgesForWorkspace without the Express mount pass.
// A file that could not be read or persisted, or a walk or ctx that stopped
// early, makes the result incomplete so callers can retry instead of recording
// the workspace as extracted.
func (w *Watcher) reextractEdges(ctx context.Context, workspaceHash string) (res reextractResult) {
	if w.graphRegistry == nil {
		return reextractResult{}
	}

	w.mu.Lock()
	var cols []watchedCollection
	for _, col := range w.collections {
		if col.workspaceHash == workspaceHash {
			cols = append(cols, col)
		}
	}
	w.mu.Unlock()

	count := 0
	failedCount := 0
	var failed []string
	var firstErr error
	fail := func(path string, err error) {
		failedCount++
		if len(failed) < maxReextractFailureSample {
			failed = append(failed, path)
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	admitted := make(map[string]bool)
	sweepSafe := true
	for _, col := range cols {
		col = col.withRealRoot()
		adm := newWalkAdmitter(col.filter)
		walkErr := filepath.WalkDir(col.dirPath, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				// A localized walk error (e.g. permission denied on a subdir) skips
				// that entry's files, so they never enter `admitted` — but the walk
				// still returns nil overall. Disable the sweep for this run so those
				// files' existing graph rows are not deleted as false orphans.
				sweepSafe = false
				fail(path, err)
				return nil
			}
			if adm.ignore(path, d.IsDir()) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				w.forgetCleanedDir(col, path)
				return nil
			}
			if info, ierr := d.Info(); ierr == nil && info.Size() > w.maxFileSize {
				return nil
			}
			// A symlink that leaves the collection root or resolves to an excluded
			// file is not admitted (#655), so the sweep below also removes graph
			// rows a previous run extracted from it. A link's own size says nothing
			// about its target, so the size limit is checked on the target too.
			if d.Type()&fs.ModeSymlink != 0 {
				if skip, _ := w.skipResolved(col, path); skip {
					return nil
				}
				if target, statErr := os.Stat(path); statErr == nil && target.Size() > w.maxFileSize {
					return nil
				}
			}
			if !d.Type().IsRegular() && !isRegularFile(path) {
				return nil
			}
			// Record every admitted file (in both stored forms — workspace-relative
			// as written by extractAndUpsertEdges, and absolute) as soon as it passes
			// the gate + size check, BEFORE ReadFile. A file that passes admission is
			// admitted whether or not this run re-extracts it: a transient read error
			// must not drop it from the set, or the sweep below would delete its live
			// graph rows. Keeping it admitted preserves the existing (stale) rows until
			// a later successful re-extract replaces them.
			admitted[collRelFile(col.dirPath, path)] = true
			admitted[path] = true
			content, err := os.ReadFile(path)
			if err != nil {
				fail(path, err)
				return nil
			}
			// The document indexer keeps the last good document of a file that
			// turned non-UTF8, so the graph keeps that file's rows too: it stays
			// admitted (the sweep below leaves them) and counts as not re-extracted,
			// so the version is not recorded while stale rows may remain.
			if isBinaryContent(content) {
				if w.hasGraphRowsForFile(ctx, col, path) {
					fail(path, fmt.Errorf("%s has non-UTF8 content", path))
				}
				return nil
			}
			if err := w.extractAndUpsertEdges(ctx, col, path, content, true); err != nil {
				fail(path, err)
				return nil
			}
			if w.graphRegistry.HasControlFlowExtractors() {
				w.extractAndUpsertCFGs(ctx, col, path, content)
			}
			count++
			return nil
		})
		if walkErr != nil {
			// An incomplete walk (ctx cancel, fatal walk error) leaves admitted
			// under-populated; sweeping then would delete live files' rows.
			sweepSafe = false
		}
		w.resolveRubyCrossFileCalls(ctx, col)
	}

	sweepOK := true
	if sweepSafe {
		sweepOK = w.sweepOrphanGraphRows(ctx, workspaceHash, admitted)
	}
	if failedCount > 0 {
		w.logger.Warn().Err(firstErr).Str("workspace", workspaceHash).Int("failed_files", failedCount).
			Strs("sample", failed).Msg("graph re-extraction: some files could not be re-extracted")
	}
	complete := sweepSafe && sweepOK && failedCount == 0 && ctx.Err() == nil
	if complete {
		w.recordExpressExtraction(ctx, workspaceHash)
	}
	return reextractResult{Count: count, Complete: complete, Failed: failed, FailedCount: failedCount}
}

// reextractResult reports a full edge re-extraction. Complete is false when a
// file could not be read or persisted, the walk stopped early or ctx ended.
// FailedCount is the total number of such files; Failed keeps only the first
// maxReextractFailureSample paths, so a workspace-wide failure stays bounded
// in memory and in the log.
type reextractResult struct {
	Count       int
	Complete    bool
	Failed      []string
	FailedCount int
}

// sweepOrphanGraphRows deletes graph_edges and function_flowcharts for the
// workspace whose source_file is not in admitted — i.e. files the admission gate
// no longer indexes (gitignored, oversized, or deleted). admitted must hold both
// the workspace-relative and absolute source_file forms of every currently
// indexed file. This enforces issue #535's invariant: a file has graph rows only
// if the document indexer would also index it. It is a no-op when admitted is
// empty, so an empty or failed walk never wipes the graph.
func (w *Watcher) sweepOrphanGraphRows(ctx context.Context, workspaceHash string, admitted map[string]bool) (ok bool) {
	if len(admitted) == 0 {
		return true
	}
	keep := make([]string, 0, len(admitted)+1)
	for f := range admitted {
		keep = append(keep, f)
	}
	keep = append(keep, expressVersionFile)

	edgeRes, err := w.deleteGraphEdges(ctx,
		`DELETE FROM graph_edges ge
		 USING graph_nodes sf
		 WHERE ge.workspace_id = resolve_workspace_short_id($1)
		   AND ge.source_file_id = sf.id
		   AND sf.node_key <> ALL($2::text[])`,
		workspaceHash, keep)
	if err != nil {
		w.logger.Warn().Err(err).Str("workspace", workspaceHash).Msg("sweep orphan graph_edges failed")
		return false
	}
	cfgRes, err := w.db.ExecContext(ctx,
		`DELETE FROM function_flowcharts WHERE workspace_hash = $1 AND source_file <> ALL($2::text[])`,
		workspaceHash, keep)
	if err != nil {
		w.logger.Warn().Err(err).Str("workspace", workspaceHash).Msg("sweep orphan function_flowcharts failed")
		return false
	}

	edges, _ := edgeRes.RowsAffected()
	cfgs, _ := cfgRes.RowsAffected()
	if edges > 0 || cfgs > 0 {
		w.logger.Info().
			Str("workspace", workspaceHash).
			Int64("orphan_edges", edges).
			Int64("orphan_flowcharts", cfgs).
			Msg("swept orphan graph rows")
	}
	return true
}

func (w *Watcher) publishFileEvent(workspace, filePath, action string) {
	if w.pub == nil {
		return
	}
	w.mu.Lock()
	lim, ok := w.rateLimiters[workspace]
	if !ok {
		lim = rate.NewLimiter(rate.Limit(10), 10)
		w.rateLimiters[workspace] = lim
	}
	w.mu.Unlock()

	if !lim.Allow() {
		return
	}

	payload, _ := json.Marshal(map[string]string{
		"path":   filePath,
		"action": action,
	})
	w.pub.Publish(eventbus.Event{
		Type:      "watcher",
		Workspace: workspace,
		Payload:   payload,
		TS:        time.Now(),
	})
}

func (w *Watcher) upsertWithTx(ctx context.Context, workspace, filePath string, params sqlc.UpsertDocumentBySourcePathParams, chunks []chunker.Chunk, meta pqtype.NullRawMessage) ([]uuid.UUID, error) {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // Rollback after Commit is a no-op in database/sql.

	tq := sqlc.New(tx)
	docRow, err := tq.UpsertDocumentBySourcePath(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("upsert document: %w", err)
	}

	ids, err := w.writeChunks(ctx, tq, docRow.ID, workspace, chunks, meta)
	if err != nil {
		return nil, fmt.Errorf("write chunks: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return ids, nil
}

func (w *Watcher) upsertWithoutTx(ctx context.Context, workspace string, params sqlc.UpsertDocumentBySourcePathParams, chunks []chunker.Chunk, meta pqtype.NullRawMessage) ([]uuid.UUID, error) {
	docRow, err := w.queries.UpsertDocumentBySourcePath(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("upsert document: %w", err)
	}

	ids, err := w.writeChunks(ctx, w.queries, docRow.ID, workspace, chunks, meta)
	if err != nil {
		return nil, fmt.Errorf("write chunks: %w", err)
	}
	return ids, nil
}

func (w *Watcher) writeChunks(ctx context.Context, q WatcherQuerier, docID uuid.UUID, workspace string, chunks []chunker.Chunk, meta pqtype.NullRawMessage) ([]uuid.UUID, error) {
	// Step 1: Upsert ALL new chunks (ON CONFLICT handles both new inserts and updates)
	ids := make([]uuid.UUID, 0, len(chunks))
	newHashes := make(map[string]bool, len(chunks))

	for _, ch := range chunks {
		id, err := q.UpsertChunk(ctx, sqlc.UpsertChunkParams{
			DocumentID:        docID,
			WorkspaceHash:     workspace,
			ContentHash:       ch.Hash,
			Content:           ch.Content,
			ChunkIndex:        int32(ch.Sequence),
			StartLine:         sql.NullInt32{Int32: int32(ch.StartLine), Valid: true},
			EndLine:           sql.NullInt32{Int32: int32(ch.EndLine), Valid: true},
			Metadata:          meta,
			SymbolName:        nullString(ch.SymbolName),
			SymbolKind:        nullString(ch.SymbolKind),
			Language:          nullString(ch.Language),
			LineStart:         nullInt32(ch.StartLine),
			LineEnd:           nullInt32(ch.EndLine),
			ChunkType:         string(ch.ChunkType),
			EmbeddingStrategy: string(ch.EmbeddingStrategy),
		})
		if err != nil {
			return nil, fmt.Errorf("upsert chunk: %w", err)
		}
		ids = append(ids, id)
		newHashes[ch.Hash] = true
	}

	// Step 2: Delete old chunks that are no longer present
	existing, err := q.ListChunksByDocumentID(ctx, sqlc.ListChunksByDocumentIDParams{
		DocumentID:    docID,
		WorkspaceHash: workspace,
	})
	if err != nil {
		return nil, fmt.Errorf("list existing chunks: %w", err)
	}

	var staleIDs []uuid.UUID
	for _, ch := range existing {
		if !newHashes[ch.ContentHash] {
			staleIDs = append(staleIDs, ch.ID)
		}
	}

	if len(staleIDs) > 0 {
		if err := q.DeleteChunksByIDs(ctx, staleIDs); err != nil {
			return nil, fmt.Errorf("delete stale chunks: %w", err)
		}
	}

	return ids, nil
}

func (w *Watcher) chunkContent(content string, filePath string) []chunker.Chunk {
	if w.dispatcher != nil {
		return w.dispatcher.Chunk(content, filePath)
	}
	fixed := chunker.NewFixedChunkerWithOverlap(w.chunkOverlap)
	return fixed.Chunk(content, filePath)
}

func (w *Watcher) resolveRubyCrossFileCalls(ctx context.Context, col watchedCollection) {
	if w.graphRegistry == nil || w.db == nil {
		return
	}
	if !hasRailsFramework(col.detectedFrameworks) {
		return
	}

	// Set before the inputs are read and undone unless the pass commits, so a
	// change that arrives while it runs still makes the next scan repeat it.
	key := col.key()
	w.mu.Lock()
	w.rubyCurrent[key] = true
	w.mu.Unlock()
	current := false
	defer func() {
		if !current {
			w.mu.Lock()
			delete(w.rubyCurrent, key)
			w.mu.Unlock()
		}
	}()

	tq := sqlc.New(w.db)
	allEdges, err := tq.ListAllEdgesByWorkspace(ctx, col.workspaceHash)
	if err != nil {
		w.logger.Warn().Err(err).Str("workspace", col.workspaceHash).Msg("ruby resolver: failed to list edges")
		return
	}
	if len(allEdges) == 0 {
		return
	}

	var containsEdges, callsEdges, httpEdges, assocEdges, existingReconcileEdges []graph.Edge
	for _, ge := range allEdges {
		e := sqlcGraphEdgeToGraphEdge(ge)
		switch e.Kind {
		case graph.EdgeContains:
			containsEdges = append(containsEdges, e)
		case graph.EdgeCalls:
			if e.Metadata != nil && e.Metadata["type"] == "association" {
				assocEdges = append(assocEdges, e)
			} else {
				callsEdges = append(callsEdges, e)
			}
		case graph.EdgeHTTP:
			httpEdges = append(httpEdges, e)
		case graph.EdgeReconcile:
			existingReconcileEdges = append(existingReconcileEdges, e)
		}
	}

	if len(callsEdges) == 0 && len(httpEdges) == 0 && len(assocEdges) == 0 && len(existingReconcileEdges) == 0 {
		return
	}

	classIndex := graph.BuildClassIndex(containsEdges)
	resolver := graph.NewRubyCrossFileResolver(classIndex, w.logger)

	fileContents, unread := w.collectRubyContents(col)
	if unread != nil {
		w.logger.Warn().Err(unread).Str("workspace", col.workspaceHash).Msg("ruby resolver: some files could not be read, the next scan repeats the pass")
	}

	var resolvedEdges []graph.Edge
	if len(callsEdges) > 0 {
		resolvedEdges = resolver.ResolveEdges(callsEdges, fileContents)
	} else {
		resolvedEdges = callsEdges
	}

	reconcileEdges := resolver.BuildReconcileEdges(httpEdges)
	assocReconcileEdges := resolver.BuildAssociationReconcileEdges(assocEdges)
	reconcileEdges = append(reconcileEdges, assocReconcileEdges...)

	if len(resolvedEdges) == 0 && len(reconcileEdges) == 0 && len(assocEdges) == 0 {
		return
	}

	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		w.logger.Warn().Err(err).Str("workspace", col.workspaceHash).Msg("ruby resolver: tx begin failed")
		return
	}
	defer tx.Rollback() //nolint:errcheck

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM graph_edges WHERE workspace_id = resolve_workspace_short_id($1) AND edge_type IN ('calls', 'reconcile')`,
		col.workspaceHash); err != nil {
		w.logger.Warn().Err(err).Str("workspace", col.workspaceHash).Msg("ruby resolver: delete old edges failed")
		return
	}

	tqTx := sqlc.New(tx)
	for _, e := range assocEdges {
		meta, _ := buildEdgeMetadata(e)
		if err := tqTx.UpsertGraphEdge(ctx, sqlc.UpsertGraphEdgeParams{
			WorkspaceHash: col.workspaceHash,
			SourceNode:    e.SourceNode,
			TargetNode:    e.TargetNode,
			EdgeType:      string(e.Kind),
			SourceFile:    e.SourceFile,
			Metadata:      meta,
		}); err != nil {
			w.logger.Warn().Err(err).Str("edge", e.SourceNode+"->"+e.TargetNode).Msg("ruby resolver: upsert association edge failed")
			return
		}
	}

	for _, e := range resolvedEdges {
		meta, _ := buildEdgeMetadata(e)
		if err := tqTx.UpsertGraphEdge(ctx, sqlc.UpsertGraphEdgeParams{
			WorkspaceHash: col.workspaceHash,
			SourceNode:    e.SourceNode,
			TargetNode:    e.TargetNode,
			EdgeType:      string(e.Kind),
			SourceFile:    e.SourceFile,
			Metadata:      meta,
		}); err != nil {
			w.logger.Warn().Err(err).Str("edge", e.SourceNode+"->"+e.TargetNode).Msg("ruby resolver: upsert resolved edge failed")
			return
		}
	}

	for _, e := range reconcileEdges {
		meta, _ := buildEdgeMetadata(e)
		if err := tqTx.UpsertGraphEdge(ctx, sqlc.UpsertGraphEdgeParams{
			WorkspaceHash: col.workspaceHash,
			SourceNode:    e.SourceNode,
			TargetNode:    e.TargetNode,
			EdgeType:      string(e.Kind),
			SourceFile:    e.SourceFile,
			Metadata:      meta,
		}); err != nil {
			w.logger.Warn().Err(err).Str("edge", e.SourceNode+"->"+e.TargetNode).Msg("ruby resolver: upsert reconcile edge failed")
			return
		}
	}

	if err := tx.Commit(); err != nil {
		w.logger.Warn().Err(err).Str("workspace", col.workspaceHash).Msg("ruby resolver: tx commit failed")
		return
	}
	current = unread == nil

	w.logger.Info().
		Str("workspace", col.workspaceHash).
		Int("resolved_calls", len(resolvedEdges)).
		Int("reconcile", len(reconcileEdges)).
		Msg("ruby cross-file resolution complete")
}

// isRegularFile reports whether path, with symlinks followed, is a regular
// file. Reading a FIFO blocks until a writer appears, so every read of a
// workspace path that is not a plain directory entry checks this first (#675).
func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// collectRubyContents reads the .rb files of col that a scan would index, so
// the pass adds no edge for a file the scan ignores. unread is the first error
// that may have hidden an existing file.
func (w *Watcher) collectRubyContents(col watchedCollection) (contents map[string][]byte, unread error) {
	contents = make(map[string][]byte)
	col = col.withRealRoot()
	if col.realRoot == "" {
		return contents, fmt.Errorf("cannot resolve collection root %s", col.dirPath)
	}
	note := func(err error) {
		if unread == nil && !errors.Is(err, fs.ErrNotExist) {
			unread = err
		}
	}
	adm := newWalkAdmitter(col.filter)
	_ = filepath.WalkDir(col.dirPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			note(err)
			return nil
		}
		if adm.ignore(path, d.IsDir()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			w.forgetCleanedDir(col, path)
			return nil
		}
		if filepath.Ext(path) != ".rb" {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			if err := checkResolvedPath(col.dirPath, col.realRoot, col.filter, path); err != nil {
				if !errors.Is(err, ErrOutsideRoot) && !errors.Is(err, ErrTargetDenied) {
					note(err)
				}
				return nil
			}
		}
		info, err := os.Stat(path)
		if err != nil {
			note(err)
			return nil
		}
		if !info.Mode().IsRegular() || info.Size() > w.maxFileSize {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			note(err)
			return nil
		}
		if !isBinaryContent(data) {
			contents[path] = data
		}
		return nil
	})
	return contents, unread
}

func hasRailsFramework(fws []string) bool {
	for _, fw := range fws {
		if fw == "rails" {
			return true
		}
	}
	return false
}

func sqlcGraphEdgeToGraphEdge(ge sqlc.GraphEdgeView) graph.Edge {
	e := graph.Edge{
		SourceNode: ge.SourceNode,
		TargetNode: ge.TargetNode,
		Kind:       graph.EdgeKind(ge.EdgeType),
		SourceFile: ge.SourceFile,
	}
	if len(ge.Metadata) > 0 {
		var meta map[string]any
		if err := json.Unmarshal(ge.Metadata, &meta); err == nil {
			if l, ok := meta["line"].(float64); ok {
				e.Line = int(l)
			}
			if l, ok := meta["language"].(string); ok {
				e.Language = l
			}
			e.Metadata = meta
		}
	}
	return e
}

func nullString(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

func nullInt32(v int) sql.NullInt32 {
	if v == 0 {
		return sql.NullInt32{}
	}
	return sql.NullInt32{Int32: int32(v), Valid: true}
}
