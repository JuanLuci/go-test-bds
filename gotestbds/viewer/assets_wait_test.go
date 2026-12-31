package viewer

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/smell-of-curry/go-test-bds/gotestbds/assets"
)

// slowFetcher is a baseline download that ends when the test says so.
type slowFetcher struct{ finish chan error }

func (f slowFetcher) Fetch(ctx context.Context, _, dest string) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-f.finish:
		if err != nil {
			return err
		}
		return copyTree(filepath.Join("..", "assets", "testdata", "samples"), dest)
	}
}

type packsReply struct {
	code int
	body string
	err  error
}

// requestPacks starts a hub whose baseline is still downloading and asks it for
// the pack list, as a page opened that early does.
func requestPacks(t *testing.T) (slowFetcher, *Hub, <-chan packsReply) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	f := slowFetcher{finish: make(chan error, 1)}
	hub, err := New(Options{
		Address:     "127.0.0.1:0",
		ArtifactDir: t.TempDir(),
		Assets: assets.Start(ctx, assets.Options{
			CacheDir:    t.TempDir(),
			BaselineTag: "v1.26.30.5",
			Fetcher:     f,
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hub.Close() })

	replies := make(chan packsReply, 1)
	go func() {
		resp, err := http.Get("http://" + hub.Addr() + "/packs")
		if err != nil {
			replies <- packsReply{err: err}
			return
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		replies <- packsReply{code: resp.StatusCode, body: string(body), err: err}
	}()
	select {
	case r := <-replies:
		t.Fatalf("GET /packs answered %+v before the baseline had loaded", r)
	case <-time.After(300 * time.Millisecond):
	}
	return f, hub, replies
}

func reply(t *testing.T, replies <-chan packsReply) packsReply {
	t.Helper()
	select {
	case r := <-replies:
		if r.err != nil {
			t.Fatal(r.err)
		}
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("GET /packs never answered")
		return packsReply{}
	}
}

// The app draws placeholders for the life of the page when its first pack
// request fails, so a page opened during the download has to be held.
func TestPackRequestsWaitForBaseline(t *testing.T) {
	f, hub, replies := requestPacks(t)

	// Everything that does not need a pack keeps answering meanwhile.
	resp, err := http.Get("http://" + hub.Addr() + "/health")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /health while loading: status %d", resp.StatusCode)
	}

	f.finish <- nil
	if r := reply(t, replies); r.code != http.StatusOK || !strings.Contains(r.body, `"vanilla"`) {
		t.Fatalf("GET /packs = %d %q, want the vanilla pack", r.code, r.body)
	}
}

func TestPackRequestsReportFailedBaseline(t *testing.T) {
	f, _, replies := requestPacks(t)
	f.finish <- errors.New("network down")
	if r := reply(t, replies); r.code != http.StatusServiceUnavailable || !strings.Contains(r.body, "network down") {
		t.Fatalf("GET /packs = %d %q, want 503 with the reason", r.code, r.body)
	}
}
