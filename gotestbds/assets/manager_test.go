package assets

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

const (
	testTag        = "v1.26.30.5"
	testServerPack = "22222222-2222-2222-2222-222222222222"
)

// gatedFetcher is a download that finishes when the test says so.
type gatedFetcher struct {
	started chan struct{}
	finish  chan error
}

func newGatedFetcher() *gatedFetcher {
	return &gatedFetcher{started: make(chan struct{}), finish: make(chan error, 1)}
}

func (f *gatedFetcher) Fetch(ctx context.Context, _, dest string) error {
	close(f.started)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-f.finish:
		if err != nil {
			return err
		}
		return copyDir(filepath.Join("testdata", "samples"), dest)
	}
}

// startGated returns a Manager whose baseline download is under way, and the
// log it writes. Read the log only after waitReady.
func startGated(t *testing.T, ctx context.Context) (*Manager, *gatedFetcher, *bytes.Buffer) {
	t.Helper()
	var log bytes.Buffer
	f := newGatedFetcher()
	m := Start(ctx, Options{
		CacheDir:          t.TempDir(),
		BaselineTag:       testTag,
		AcceptServerPacks: true,
		Fetcher:           f,
		Logger:            slog.New(slog.NewTextHandler(&log, nil)),
	})
	select {
	case <-f.started:
	case <-time.After(10 * time.Second):
		t.Fatal("the baseline download never started")
	}
	return m, f, &log
}

func waitReady(t *testing.T, m *Manager) (*Stack, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := m.Wait(ctx)
	if ctx.Err() != nil {
		t.Fatal("the baseline load never finished")
	}
	return st, err
}

// ingestTestPack gives m a server pack the way a joining bot does.
func ingestTestPack(t *testing.T, m *Manager) {
	t.Helper()
	id := uuid.MustParse(testServerPack)
	if _, err := m.cache.PutDirectory(id, "1.2.3", filepath.Join("testdata", "server")); err != nil {
		t.Fatal(err)
	}
	m.SetStackOrder([]protocol.StackResourcePack{{UUID: testServerPack, Version: "1.2.3"}})
	if err := m.IngestServerPacks(nil); err != nil {
		t.Fatal(err)
	}
}

// A bot can join and ingest its packs long before the baseline has arrived.
func TestServerPacksIngestedWhileBaselineLoads(t *testing.T) {
	m, f, log := startGated(t, context.Background())
	if !m.Loading() || m.Stack() != nil {
		t.Fatalf("loading=%v stack=%v before the download finished", m.Loading(), m.Stack())
	}
	if !m.ShouldDownload(uuid.New(), "1.0.0") {
		t.Fatal("a server pack offered while the baseline loads was refused")
	}
	ingestTestPack(t, m)

	f.finish <- nil
	st, err := waitReady(t, m)
	if err != nil {
		t.Fatal(err)
	}
	if m.Loading() || m.Stack() != st {
		t.Fatal("Stack does not return what Wait returned")
	}
	if got := st.Winner("textures/blocks/stone.png"); got != testServerPack {
		t.Fatalf("stone winner=%q, want the server pack ingested meanwhile", got)
	}
	if got := st.Winner("textures/blocks/dirt.png"); got != PackIDVanilla {
		t.Fatalf("dirt winner=%q, want vanilla", got)
	}
	for _, want := range []string{"downloading the vanilla baseline", "viewer assets ready"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log does not say %q:\n%s", want, log)
		}
	}
}

func TestServerPacksIngestedAfterBaseline(t *testing.T) {
	m, f, _ := startGated(t, context.Background())
	f.finish <- nil
	if _, err := waitReady(t, m); err != nil {
		t.Fatal(err)
	}
	ingestTestPack(t, m)
	if got := m.Stack().Winner("textures/blocks/stone.png"); got != testServerPack {
		t.Fatalf("stone winner=%q, want the server pack", got)
	}
}

func TestFailedBaselineLeavesUsableManager(t *testing.T) {
	m, f, log := startGated(t, context.Background())
	f.finish <- errors.New("network down")
	if _, err := waitReady(t, m); err == nil || !strings.Contains(err.Error(), "network down") {
		t.Fatalf("Wait error = %v, want the download's own reason", err)
	}
	if m.Loading() || m.Stack() != nil {
		t.Fatalf("loading=%v stack=%v after a failed download", m.Loading(), m.Stack())
	}
	// Nothing can render the packs, so the join must not pay for them.
	if m.ShouldDownload(uuid.New(), "1.0.0") {
		t.Fatal("server packs are still downloaded after the baseline failed")
	}
	ingestTestPack(t, m)
	if !strings.Contains(log.String(), "viewer assets unavailable") {
		t.Fatalf("the failure was not logged:\n%s", log)
	}
}

func TestShutdownWhileBaselineLoadsIsNotAFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	m, _, log := startGated(t, ctx)
	cancel()
	if _, err := waitReady(t, m); !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait error = %v, want context.Canceled", err)
	}
	if strings.Contains(log.String(), "unavailable") {
		t.Fatalf("a shutdown was logged as a failed download:\n%s", log)
	}
}
