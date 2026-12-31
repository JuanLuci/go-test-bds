package assets

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/resource"
)

// Options configures a Manager.
type Options struct {
	CacheDir              string
	PackDir               string // where server packs are unpacked; CacheDir when empty
	BaselineTag           string
	AcceptServerPacks     bool
	Offline               bool
	MemoryPerformanceTier int // device tier for subpack select; default 5
	Fetcher               Fetcher
	Logger                *slog.Logger
}

// loadLogInterval is how often a baseline that is still loading says so.
const loadLogInterval = 15 * time.Second

// Manager owns the pack cache, vanilla baseline, and live stack.
type Manager struct {
	opts  Options
	cache Cache
	log   *slog.Logger

	// ready is closed once the baseline is on the stack or has been given up on.
	ready chan struct{}

	mu          sync.RWMutex
	err         error // why there is no stack, set before ready closes
	stack       *Stack
	baselineDir string // empty until the baseline has loaded
	stackOrder  []protocol.StackResourcePack
	server      []StackEntry // server packs in apply order
	serverRev   int          // bumped whenever server changes
}

// New creates a Manager and ensures the vanilla baseline is present.
// It blocks for as long as the baseline takes to download; Start does not.
//
// @param ctx Cancellation for baseline fetch.
// @param opts Manager options.
// @returns the Manager with vanilla loaded into the stack.
// @throws when the baseline is missing/mismatched and cannot be fetched.
func New(ctx context.Context, opts Options) (*Manager, error) {
	m := Start(ctx, opts)
	if _, err := m.Wait(ctx); err != nil {
		return nil, err
	}
	return m, nil
}

// Start creates a Manager and loads the vanilla baseline in the background.
// Call only when the viewer is enabled.
//
// On a cold cache the baseline is a large download, and bots and the control API
// must not wait for it. So the Manager is usable at once: server packs ingested
// meanwhile join the stack when the baseline is ready.
//
// @param ctx Cancellation for baseline fetch.
// @param opts Manager options.
// @returns the Manager. Wait reports the stack, or why there is none.
func Start(ctx context.Context, opts Options) *Manager {
	if opts.BaselineTag == "" {
		opts.BaselineTag = DefaultBaselineTag
	}
	if opts.PackDir == "" {
		opts.PackDir = opts.CacheDir
	}
	if opts.MemoryPerformanceTier <= 0 {
		opts.MemoryPerformanceTier = 5
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	m := &Manager{
		opts:  opts,
		cache: Cache{Root: opts.PackDir},
		log:   opts.Logger,
		ready: make(chan struct{}),
	}
	go m.load(ctx)
	return m
}

// load puts the vanilla baseline on the stack and closes ready.
func (m *Manager) load(ctx context.Context) {
	defer close(m.ready)
	start := time.Now()
	dir, err := m.loadBaseline(ctx)
	if err == nil {
		err = m.publishBaseline(dir)
	}
	if err != nil {
		m.mu.Lock()
		m.err = err
		m.mu.Unlock()
		// A shutdown is not a failed download.
		if ctx.Err() == nil {
			m.log.Error("viewer assets unavailable; rendering placeholders",
				"error", err, "cache", m.opts.CacheDir, "baseline", m.opts.BaselineTag)
		}
		return
	}
	m.log.Info("viewer assets ready",
		"baseline", m.opts.BaselineTag, "took", time.Since(start).Round(time.Millisecond))
}

// loadBaseline returns the extracted baseline, saying what it waits for while
// it has to be fetched first.
func (m *Manager) loadBaseline(ctx context.Context) (string, error) {
	if m.opts.CacheDir == "" {
		return "", fmt.Errorf("assets: CacheDir is required")
	}
	dir := filepath.Join(m.opts.CacheDir, "baseline", m.opts.BaselineTag)
	if !m.opts.Offline && VerifyBaseline(dir, m.opts.BaselineTag) != nil {
		m.log.Info("downloading the vanilla baseline for the viewer; bots do not wait for it",
			"baseline", m.opts.BaselineTag, "dir", dir)
		done := make(chan struct{})
		defer close(done)
		go m.reportWaiting(done)
	}
	return EnsureBaseline(ctx, m.opts.CacheDir, m.opts.BaselineTag, m.opts.Fetcher, m.opts.Offline)
}

// reportWaiting logs that the baseline is still on its way until done closes.
func (m *Manager) reportWaiting(done <-chan struct{}) {
	start := time.Now()
	tick := time.NewTicker(loadLogInterval)
	defer tick.Stop()
	for {
		select {
		case <-done:
			return
		case <-tick.C:
			m.log.Info("still fetching the vanilla baseline",
				"baseline", m.opts.BaselineTag, "elapsed", time.Since(start).Round(time.Second))
		}
	}
}

// publishBaseline builds the first stack from the baseline and the server packs
// ingested so far. It builds outside the lock: indexing the baseline is slow
// and a bot's tick reads the stack.
func (m *Manager) publishBaseline(dir string) error {
	for {
		m.mu.RLock()
		server, rev := m.server, m.serverRev
		m.mu.RUnlock()

		st, err := m.buildStack(dir, server)
		if err != nil && len(server) > 0 {
			// One bad server pack must not take the vanilla textures with it.
			m.log.Error("ingest resource packs", "error", err)
			server = nil
			st, err = m.buildStack(dir, nil)
		}
		if err != nil {
			return err
		}

		m.mu.Lock()
		if rev != m.serverRev {
			m.mu.Unlock()
			continue
		}
		m.server, m.baselineDir, m.stack = server, dir, st
		m.mu.Unlock()
		return nil
	}
}

// Wait blocks until the baseline has loaded or failed to.
//
// @param ctx Cancelled to stop waiting. The load itself carries on.
// @returns the current resolved stack.
// @throws when the baseline could not be loaded, or ctx is done first.
func (m *Manager) Wait(ctx context.Context) (*Stack, error) {
	select {
	case <-m.ready:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.stack, m.err
}

// Loading reports whether the baseline is still on its way.
func (m *Manager) Loading() bool {
	if m == nil {
		return false
	}
	select {
	case <-m.ready:
		return false
	default:
		return true
	}
}

// Stack returns the current resolved stack without waiting. It is nil while the
// baseline is loading and stays nil when that failed.
func (m *Manager) Stack() *Stack {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.stack
}

// CacheDir is the pack cache root, for an offline take.json.
func (m *Manager) CacheDir() string {
	if m == nil {
		return ""
	}
	return m.opts.CacheDir
}

// BaselineTag is the pinned vanilla baseline tag.
func (m *Manager) BaselineTag() string {
	if m == nil {
		return ""
	}
	return m.opts.BaselineTag
}

// SetStackOrder records the ResourcePackStack apply order from the wire.
// Safe to call from PacketFunc.
func (m *Manager) SetStackOrder(packs []protocol.StackResourcePack) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stackOrder = append([]protocol.StackResourcePack(nil), packs...)
}

// StackOrder returns the last captured ResourcePackStack texture list.
func (m *Manager) StackOrder() []protocol.StackResourcePack {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]protocol.StackResourcePack(nil), m.stackOrder...)
}

// ShouldDownload reports whether Dialer.DownloadResourcePack should accept a pack.
// Returns false when the viewer is not accepting packs, offline, or the pack is
// cached, and when the baseline failed: nothing renders a server pack then.
func (m *Manager) ShouldDownload(id uuid.UUID, version string) bool {
	if m == nil || !m.opts.AcceptServerPacks || m.opts.Offline {
		return false
	}
	m.mu.RLock()
	failed := m.err != nil
	m.mu.RUnlock()
	if failed {
		return false
	}
	return !m.cache.Has(id, version)
}

// IngestServerPacks caches Conn.ResourcePacks() and rebuilds the stack using
// the captured ResourcePackStack order (index 0 highest priority). Packs without a
// resources module are skipped — behaviour packs are never an asset source.
// While the baseline is loading the packs are only recorded; they reach the
// stack together with it.
//
// @param downloaded Packs from conn.ResourcePacks().
// @throws when a pack cannot be cached or the stack cannot be rebuilt.
func (m *Manager) IngestServerPacks(downloaded []*resource.Pack) error {
	byKey := make(map[string]*resource.Pack, len(downloaded))
	for _, p := range downloaded {
		if p == nil || !p.HasTextures() {
			continue
		}
		if _, err := m.cache.PutPack(p); err != nil {
			return err
		}
		byKey[packKey(p.UUID().String(), p.Version())] = p
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	var serverEntries []StackEntry
	order := m.stackOrder
	if len(order) == 0 {
		// No stack packet captured — fall back to download order.
		for _, p := range downloaded {
			if p == nil || !p.HasTextures() {
				continue
			}
			order = append(order, protocol.StackResourcePack{
				UUID:    p.UUID().String(),
				Version: p.Version(),
			})
		}
	}
	for _, entry := range order {
		id, err := uuid.Parse(entry.UUID)
		if err != nil {
			m.log.Warn("assets: skip stack entry with bad uuid", "uuid", entry.UUID)
			continue
		}
		dir := m.cache.PackDir(id, entry.Version)
		if !m.cache.Has(id, entry.Version) {
			// Exempted / vanilla editor packs and ignored packs are not in
			// our cache; skip rather than failing the whole stack.
			m.log.Debug("assets: stack pack not in cache, skipping", "uuid", entry.UUID, "version", entry.Version)
			continue
		}
		serverEntries = append(serverEntries, StackEntry{
			ID:          strings.ToLower(id.String()),
			UUID:        strings.ToLower(id.String()),
			Version:     entry.Version,
			SubPackName: entry.SubPackName,
			Dir:         dir,
		})
		_ = byKey // kept for future content-key handling
	}
	return m.rebuildLocked(applyOrder(serverEntries))
}

// applyOrder turns ResourcePackStack wire order into BuildStack apply order.
// The client gives wire index 0 the highest priority (it tops the in-game
// Active list), so it must be applied last.
func applyOrder(wire []StackEntry) []StackEntry {
	out := slices.Clone(wire)
	slices.Reverse(out)
	return out
}

// rebuildLocked puts server on the stack. Caller must hold m.mu.
func (m *Manager) rebuildLocked(server []StackEntry) error {
	if m.baselineDir != "" {
		st, err := m.buildStack(m.baselineDir, server)
		if err != nil {
			return err
		}
		m.stack = st
	}
	m.server = server
	m.serverRev++
	return nil
}

// buildStack resolves the vanilla baseline in dir with server packs over it.
func (m *Manager) buildStack(dir string, server []StackEntry) (*Stack, error) {
	entries := []StackEntry{{
		ID:      PackIDVanilla,
		UUID:    PackIDVanilla,
		Version: TagVersion(m.opts.BaselineTag),
		Dir:     filepath.Join(dir, "resource_pack"),
	}}
	return BuildStack(append(entries, server...), m.opts.MemoryPerformanceTier)
}

func packKey(id, version string) string {
	return strings.ToLower(id) + "_" + version
}
