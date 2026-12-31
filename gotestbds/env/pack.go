package env

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/df-mc/jsonc"
)

// installedPack is a pack copied into an environment, as listed in the world's
// world_behavior_packs.json or world_resource_packs.json.
type installedPack struct {
	Kind packKind `json:"kind"`
	ID   string   `json:"packId"`
	// Version is kept as written: [1, 0, 0] or, in newer manifests, "1.0.0".
	Version json.RawMessage `json:"version"`
	// Folder is the pack's folder name in the staging area.
	Folder string `json:"folder"`
}

type packKind string

const (
	behaviorPack packKind = "behavior"
	resourcePack packKind = "resource"
)

// foundPack is a folder with a manifest.json inside a source.
type foundPack struct {
	installedPack
	fsys fs.FS
	dir  string
}

// maxPackDepth is how far below --pack a manifest may be. An unpacked add-on
// holds its packs one or two folders down.
const maxPackDepth = 3

var validUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

// stagePacks copies the packs found at the given paths into dir. A path is a
// pack folder, a folder holding packs, or a .mcpack, .mcaddon or .zip file.
// Copying means the environment never writes to the caller's files.
func stagePacks(paths []string, dir string) ([]installedPack, error) {
	var staged []installedPack
	seen := map[string]string{}
	for _, source := range paths {
		packs, closeSource, err := openPacks(source)
		if err != nil {
			return nil, fmt.Errorf("pack %s: %w", source, err)
		}
		err = func() error {
			defer closeSource()
			for _, pack := range packs {
				if other, ok := seen[pack.ID]; ok {
					return fmt.Errorf("pack id %s is also used by %s", pack.ID, other)
				}
				seen[pack.ID] = source
				pack.Folder = pack.ID
				if err := copyTree(pack.fsys, pack.dir, filepath.Join(dir, pack.Folder), skipTooling); err != nil {
					return err
				}
				staged = append(staged, pack.installedPack)
			}
			return nil
		}()
		if err != nil {
			return nil, fmt.Errorf("pack %s: %w", source, err)
		}
	}
	return staged, nil
}

func skipTooling(name, _ string) (done, skip bool) { return false, isTooling(path.Base(name)) }

func isTooling(name string) bool { return name == ".git" || name == "node_modules" }

func openPacks(source string) ([]foundPack, func(), error) {
	info, err := os.Stat(source)
	if err != nil {
		return nil, nil, err
	}
	closeSource := func() {}
	var fsys fs.FS
	if info.IsDir() {
		fsys = os.DirFS(source)
	} else {
		r, err := zip.OpenReader(source)
		if err != nil {
			return nil, nil, fmt.Errorf("not a folder or a pack archive: %w", err)
		}
		fsys, closeSource = r, func() { _ = r.Close() }
	}
	packs, err := findPacks(fsys, ".", 0)
	if err == nil && len(packs) == 0 {
		err = errors.New("no manifest.json found")
	}
	if err != nil {
		closeSource()
		return nil, nil, err
	}
	return packs, closeSource, nil
}

func findPacks(fsys fs.FS, dir string, depth int) ([]foundPack, error) {
	raw, err := fs.ReadFile(fsys, path.Join(dir, "manifest.json"))
	if err == nil {
		pack, err := parseManifest(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path.Join(dir, "manifest.json"), err)
		}
		return []foundPack{{installedPack: pack, fsys: fsys, dir: dir}}, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	var packs []foundPack
	for _, entry := range entries {
		name := path.Join(dir, entry.Name())
		var found []foundPack
		var err error
		if strings.EqualFold(path.Ext(name), ".mcpack") {
			found, err = findNested(fsys, name, depth)
		} else if info, statErr := fs.Stat(fsys, name); statErr == nil && info.IsDir() && depth < maxPackDepth && !isTooling(entry.Name()) {
			found, err = findPacks(fsys, name, depth+1)
		}
		if err != nil {
			return nil, err
		}
		packs = append(packs, found...)
	}
	return packs, nil
}

// findNested reads a .mcpack inside an add-on.
func findNested(fsys fs.FS, name string, depth int) ([]foundPack, error) {
	if depth >= maxPackDepth {
		return nil, nil
	}
	raw, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, err
	}
	r, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return findPacks(r, ".", depth+1)
}

func parseManifest(raw []byte) (installedPack, error) {
	var manifest struct {
		Header struct {
			UUID    string          `json:"uuid"`
			Version json.RawMessage `json:"version"`
		} `json:"header"`
		Modules []struct {
			Type string `json:"type"`
		} `json:"modules"`
	}
	// Minecraft accepts comments and a byte order mark in manifests.
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if err := jsonc.Unmarshal(raw, &manifest); err != nil {
		return installedPack{}, err
	}
	if !validUUID.MatchString(manifest.Header.UUID) {
		return installedPack{}, fmt.Errorf("invalid header.uuid %q", manifest.Header.UUID)
	}
	if len(manifest.Header.Version) == 0 {
		return installedPack{}, errors.New("missing header.version")
	}
	pack := installedPack{ID: strings.ToLower(manifest.Header.UUID), Version: manifest.Header.Version}
	var types []string
	for _, module := range manifest.Modules {
		types = append(types, module.Type)
		switch module.Type {
		case "data", "script", "javascript":
			pack.Kind = behaviorPack
		case "resources":
			pack.Kind = resourcePack
		}
	}
	if pack.Kind == "" {
		return installedPack{}, fmt.Errorf("neither a behavior nor a resource pack: modules %q", types)
	}
	return pack, nil
}

// installPacks moves staged packs into a world and enables them there.
func installPacks(packs []installedPack, staging, world string) error {
	type entry struct {
		ID      string          `json:"pack_id"`
		Version json.RawMessage `json:"version"`
	}
	enabled := map[packKind][]entry{}
	for _, pack := range packs {
		target := filepath.Join(world, string(pack.Kind)+"_packs", pack.Folder)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := retryBriefly(func() error { return os.Rename(filepath.Join(staging, pack.Folder), target) }); err != nil {
			return err
		}
		enabled[pack.Kind] = append(enabled[pack.Kind], entry{pack.ID, pack.Version})
	}
	for kind, entries := range enabled {
		raw, err := json.MarshalIndent(entries, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(world, "world_"+string(kind)+"_packs.json"), raw, 0o644); err != nil {
			return err
		}
	}
	return nil
}
