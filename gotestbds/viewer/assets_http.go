package viewer

import (
	"net/http"
	"strings"

	"github.com/smell-of-curry/go-test-bds/gotestbds/assets"
)

func (h *Hub) handlePacks(w http.ResponseWriter, r *http.Request) {
	st, ok := h.awaitAssets(w, r)
	if !ok {
		return
	}
	writeJSON(w, st.Packs())
}

func (h *Hub) handlePacksIndex(w http.ResponseWriter, r *http.Request) {
	st, ok := h.awaitAssets(w, r)
	if !ok {
		return
	}
	writeJSON(w, st.Index())
}

func (h *Hub) handlePackFile(w http.ResponseWriter, r *http.Request) {
	st, ok := h.awaitAssets(w, r)
	if !ok {
		return
	}
	packID := r.PathValue("packId")
	rel := r.PathValue("path")
	if packID == "" || rel == "" {
		http.NotFound(w, r)
		return
	}
	// Reject traversal before hitting the stack — covers encoded and raw forms.
	if _, err := assets.NormalizePath(rel); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	data, ct, err := st.PackFile(packID, rel)
	if err != nil {
		if strings.Contains(err.Error(), "traversal") || strings.Contains(err.Error(), "absolute") || strings.Contains(err.Error(), "empty path") {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ct)
	_, _ = w.Write(data)
}

func (h *Hub) handleAsset(w http.ResponseWriter, r *http.Request) {
	st, ok := h.awaitAssets(w, r)
	if !ok {
		return
	}
	// The stream attaches before pack ingest finishes, so its refreshLang can
	// see a nil stack once and give up (run 26 shipped raw translate keys that
	// way). Asset requests, by construction, only fire when the stack exists —
	// re-check here; the pointer compare makes repeats free.
	h.refreshLang()
	rel := r.PathValue("path")
	if rel == "" {
		http.NotFound(w, r)
		return
	}
	if _, err := assets.NormalizePath(rel); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	_, data, ct, err := st.Resolve(rel)
	if err != nil {
		if strings.Contains(err.Error(), "traversal") || strings.Contains(err.Error(), "absolute") || strings.Contains(err.Error(), "empty path") {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ct)
	_, _ = w.Write(data)
}

// awaitAssets returns the pack stack, holding the request while the baseline is
// still loading. The app asks for its packs once and draws placeholders for the
// rest of the page's life when that fails, so an early 503 would cost a whole
// recording its textures. Held requests show as "loading textures…" instead.
//
// @returns false when there is no stack; the 503 has been written.
func (h *Hub) awaitAssets(w http.ResponseWriter, r *http.Request) (*assets.Stack, bool) {
	if h.assets == nil {
		http.Error(w, "assets not configured", http.StatusServiceUnavailable)
		return nil, false
	}
	st, err := h.assets.Wait(r.Context())
	if err != nil {
		http.Error(w, "assets unavailable: "+err.Error(), http.StatusServiceUnavailable)
		return nil, false
	}
	return st, true
}

// assetsStack returns the stack as it is now, nil while it is loading. Bot ticks
// come through here and must not wait.
func (h *Hub) assetsStack() *assets.Stack {
	if h == nil || h.assets == nil {
		return nil
	}
	return h.assets.Stack()
}
