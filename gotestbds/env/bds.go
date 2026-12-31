package env

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// DefaultBDSVersion is the server used when none is asked for. It is pinned so
// that a new Minecraft release cannot break every agent at once: the bot speaks
// one protocol version. Move it together with gophertunnel.
const DefaultBDSVersion = "1.26.71.1"

const (
	linksURL = "https://net-secondary.web.minecraft-services.net/api/v1.0/download/links"
	bdsURL   = "https://www.minecraft.net/bedrockdedicatedserver/%s/bedrock-server-%s.zip"
	// Mojang's download host does not answer Go's default client name.
	userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/129.0.0.0 Safari/537.36"
)

var validVersion = regexp.MustCompile(`^\d+(\.\d+){2,3}$`)

// ensureBDS returns the folder of an unpacked server, downloading it on first
// use. Concurrent callers share one download.
func (m *Manager) ensureBDS(ctx context.Context, version string) (dir, resolved string, err error) {
	if version == "latest" {
		if version, err = latestBDS(ctx); err != nil {
			return "", "", err
		}
	}
	if !validVersion.MatchString(version) {
		return "", "", fmt.Errorf("invalid BDS version %q: want e.g. %s, or latest", version, DefaultBDSVersion)
	}
	cache := filepath.Join(m.Root, "bds")
	dir = filepath.Join(cache, version)
	err = withLock(ctx, filepath.Join(cache, version+".lock"), func() error {
		if _, err := os.Stat(filepath.Join(dir, bdsBinary)); err == nil {
			return nil
		}
		return downloadBDS(ctx, fmt.Sprintf(bdsURL, bdsPlatform, version), dir)
	})
	return dir, version, err
}

// latestBDS asks Mojang which release is current.
func latestBDS(ctx context.Context) (string, error) {
	res, err := get(ctx, linksURL)
	if err != nil {
		return "", fmt.Errorf("look up the latest BDS: %w", err)
	}
	defer res.Body.Close()
	var body struct {
		Result struct {
			Links []struct {
				DownloadType string `json:"downloadType"`
				DownloadURL  string `json:"downloadUrl"`
			} `json:"links"`
		} `json:"result"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		return "", fmt.Errorf("look up the latest BDS: %w", err)
	}
	for _, link := range body.Result.Links {
		if link.DownloadType != bdsLinkType {
			continue
		}
		name := link.DownloadURL[strings.LastIndexByte(link.DownloadURL, '/')+1:]
		return strings.TrimSuffix(strings.TrimPrefix(name, "bedrock-server-"), ".zip"), nil
	}
	return "", fmt.Errorf("look up the latest BDS: no %s link", bdsLinkType)
}

func get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		_ = res.Body.Close()
		return nil, fmt.Errorf("GET %s: %s", url, res.Status)
	}
	return res, nil
}

// downloadBDS unpacks into a temporary folder and renames it at the end, so an
// interrupted download is never mistaken for a server.
func downloadBDS(ctx context.Context, url, dir string) error {
	tmp, err := os.MkdirTemp(filepath.Dir(dir), "download-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	res, err := get(ctx, url)
	if err != nil {
		return fmt.Errorf("download BDS: %w", err)
	}
	defer res.Body.Close()
	archive := filepath.Join(tmp, "bds.zip")
	if err := writeFile(archive, res.Body, 0o644); err != nil {
		return fmt.Errorf("download BDS: %w", err)
	}
	r, err := zip.OpenReader(archive)
	if err != nil {
		return fmt.Errorf("open BDS download: %w", err)
	}
	defer r.Close()
	unpacked := filepath.Join(tmp, "server")
	if err := copyTree(r, ".", unpacked, nil); err != nil {
		return fmt.Errorf("unpack BDS: %w", err)
	}
	if err := os.Chmod(filepath.Join(unpacked, bdsBinary), 0o755); err != nil {
		return fmt.Errorf("unpack BDS: %w", err)
	}
	return retryBriefly(func() error { return os.Rename(unpacked, dir) })
}

// cloneBDS gives an environment its own server folder. Files the server only
// reads are hard-linked from the cache where possible; everything it may write
// is copied, because a write through a link would reach every environment.
func cloneBDS(src, dst string, link bool) error {
	if _, err := os.Stat(filepath.Join(src, bdsBinary)); err != nil {
		return fmt.Errorf("no server in %s: %w", src, err)
	}
	return copyTree(os.DirFS(src), ".", dst, func(name, target string) (done, skip bool) {
		top, _, nested := strings.Cut(name, "/")
		switch top {
		case "worlds":
			return false, true
		case "behavior_packs", "resource_packs", "definitions", "data":
		default:
			if strings.HasSuffix(name, ".pdb") {
				return false, true
			}
			if nested || !linkExecutables || name != bdsBinary {
				return false, false
			}
		}
		return link && os.Link(filepath.Join(src, filepath.FromSlash(name)), target) == nil, false
	})
}

// copyTree copies a folder of fsys to dst, following symbolic links so that a
// pack linked together in a development checkout arrives whole. place may put a
// file at target itself (done) or leave an entry out (skip).
func copyTree(fsys fs.FS, dir, dst string, place func(name, target string) (done, skip bool)) error {
	return copyDir(fsys, dir, "", dst, place)
}

func copyDir(fsys fs.FS, dir, rel, dst string, place func(name, target string) (done, skip bool)) error {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	for _, entry := range entries {
		name, relName := joinSlash(dir, entry.Name()), joinSlash(rel, entry.Name())
		// Archives are untrusted: a name must stay a single local element.
		if !filepath.IsLocal(entry.Name()) {
			return fmt.Errorf("unsafe file name %q", relName)
		}
		target := filepath.Join(dst, entry.Name())
		if place != nil {
			done, skip := place(relName, target)
			if done || skip {
				continue
			}
		}
		info, err := fs.Stat(fsys, name)
		if err != nil {
			return err
		}
		switch {
		case info.IsDir():
			err = copyDir(fsys, name, relName, target, place)
		case info.Mode().IsRegular():
			err = copyFile(fsys, name, target, info.Mode().Perm()|0o600)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func joinSlash(dir, name string) string {
	if dir == "" || dir == "." {
		return name
	}
	return dir + "/" + name
}

func copyFile(fsys fs.FS, name, target string, perm os.FileMode) error {
	in, err := fsys.Open(name)
	if err != nil {
		return err
	}
	defer in.Close()
	return writeFile(target, in, perm)
}

func writeFile(path string, content io.Reader, perm os.FileMode) error {
	out, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, content)
	return errors.Join(err, out.Close())
}
