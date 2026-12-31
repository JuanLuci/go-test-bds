package viewer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestCaptureNoSubscriberFailsFast pins the invariant that asking for a frame
// with nobody rendering errors immediately rather than waiting on a deadline.
func TestCaptureNoSubscriberFailsFast(t *testing.T) {
	hub, err := New(Options{Address: "127.0.0.1:0", ArtifactDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	hub.Register("TestBot")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	start := time.Now()
	_, err = hub.Capture(ctx, "TestBot", "label", 0, false)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, ErrNoSubscriber) {
		t.Fatalf("error=%v", err)
	}
	if elapsed > 200*time.Millisecond {
		t.Fatalf("Capture took %v; must fail immediately, not wait on ctx", elapsed)
	}
}

// The reported path is relative to a folder that a caller of the control API
// does not know, so the file has to be reported too.
func TestArtifactNamesItsFile(t *testing.T) {
	t.Chdir(t.TempDir())
	arts, err := newArtifactStore("shots")
	if err != nil {
		t.Fatal(err)
	}
	art, err := arts.writeArtifact(Artifact{Label: "a chest", Ext: "png"}, []byte("png"))
	if err != nil {
		t.Fatal(err)
	}
	if art.Path != "a-chest.png" || !filepath.IsAbs(art.File) {
		t.Errorf("got %+v", art)
	}
	if raw, err := os.ReadFile(art.File); err != nil || string(raw) != "png" {
		t.Errorf("%s: %q, %v", art.File, raw, err)
	}
}

// The tick starts over when the bot rejoins and the first world frame can leave
// chunks for the next ones. A still that goes by the tick shows an old world.
func TestCaptureWaitsForTheNextWorldFrame(t *testing.T) {
	hub, err := New(Options{Address: "127.0.0.1:0", ArtifactDir: t.TempDir(), EncodeEveryTick: true})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	stream := hub.Register("PaceBot")
	sub := stream.attach()

	seq := func(f encodedFrame) (n uint64) {
		t.Helper()
		var frame struct{ Seq, MinSeq uint64 }
		if err := json.Unmarshal(f.data, &frame); err != nil {
			t.Fatal(err)
		}
		return max(frame.Seq, frame.MinSeq)
	}
	last := func() (n uint64) {
		t.Helper()
		// A new actor each time, like after a rejoin.
		for _, f := range collectStreamFrames(t, stream, sub, populatePacedWorld(t, 0), 2) {
			if isWorldFrame(f.event) {
				n = seq(f)
			}
		}
		return n
	}
	before := last()
	stream.emitCapture("id", "", 0, 0, false)
	capture, ok := sub.next()
	if !ok || capture.event != "capture" {
		t.Fatalf("got %+v", capture)
	}
	want, after := seq(capture), last()
	if before == 0 || want <= before || want > after {
		t.Errorf("the capture asks for world frame %d; sent were %d before and %d after it", want, before, after)
	}
}

func TestIncompletePictureSaysSo(t *testing.T) {
	hub, err := New(Options{Address: "127.0.0.1:0", ArtifactDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	for _, header := range []string{"", "1"} {
		req, err := http.NewRequest(http.MethodPost, "http://"+hub.Addr()+"/artifact", strings.NewReader("png"))
		if err != nil {
			t.Fatal(err)
		}
		for key, value := range map[string]string{"Kind": "screenshot", "Ext": "png", "Bot": "TestBot", "Incomplete": header} {
			req.Header.Set("X-Artifact-"+key, value)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		arts := hub.PullArtifacts()
		if len(arts) != 1 || arts[0].Incomplete != (header != "") {
			t.Errorf("header %q: got %+v", header, arts)
		}
	}
}
