package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/zanelyn/go-foundation"
)

const lockName = "engineering/foundation.lock"
const assetCount = 11

type snapshot map[string][]byte

func embeddedAssets() (snapshot, error) {
	src := foundation.Assets()
	next := make(snapshot)
	err := fs.WalkDir(src, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(src, name)
		if err == nil {
			next[name] = data
		}
		return err
	})
	if err == nil && len(next) != assetCount {
		return nil, fmt.Errorf("expected %d embedded assets, found %d", assetCount, len(next))
	}
	return next, err
}

func (s snapshot) manifest() []byte {
	lines := make([]string, 0, len(s))
	for name, data := range s {
		lines = append(lines, fmt.Sprintf("%s  %x\n", name, sha256.Sum256(data)))
	}
	slices.Sort(lines)
	return []byte(strings.Join(lines, ""))
}

func (s snapshot) verify(root *os.Root) error {
	for _, name := range slices.Sorted(maps.Keys(s)) {
		got, _, err := readRegularFile(root, name)
		if err != nil {
			return err
		}
		if !bytes.Equal(got, s[name]) {
			return fmt.Errorf("%s differs from embedded asset", name)
		}
	}
	lock, _, err := readRegularFile(root, lockName)
	if err != nil {
		return err
	}
	if !bytes.Equal(lock, s.manifest()) {
		return fmt.Errorf("%s differs from embedded asset manifest", lockName)
	}
	return nil
}

func lockEntries(data []byte, next snapshot) (map[string]string, error) {
	pinned := make(map[string]string, len(next))
	var previous string
	for line := range strings.Lines(string(data)) {
		name, hash, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "  ")
		if _, current := next[name]; !ok || !current {
			return nil, fmt.Errorf("unknown or malformed foundation lock path %q", name)
		}
		if !strings.HasSuffix(line, "\n") || name <= previous {
			return nil, fmt.Errorf("invalid order, duplicate path, or unterminated line at %q", name)
		}
		if len(hash) != sha256.Size*2 || strings.ToLower(hash) != hash {
			return nil, fmt.Errorf("invalid digest for %q", name)
		}
		if _, err := hex.DecodeString(hash); err != nil {
			return nil, fmt.Errorf("invalid digest for %q", name)
		}
		pinned[name] = hash
		previous = name
	}
	if len(pinned) != len(next) {
		return nil, fmt.Errorf("%s must match a complete foundation asset set", lockName)
	}
	return pinned, nil
}

// updatable permits a retry after an interrupted copy and rejects unrelated local edits.
func updatable(pinned map[string]string, current, next snapshot) error {
	for name, content := range current {
		if desired, ok := next[name]; ok && bytes.Equal(content, desired) {
			continue
		}
		if fmt.Sprintf("%x", sha256.Sum256(content)) != pinned[name] {
			return fmt.Errorf("%s has local changes", name)
		}
	}
	for name := range pinned {
		if _, present := current[name]; !present {
			return fmt.Errorf("%s was removed locally", name)
		}
	}
	return nil
}

func update(dest *os.Root, next snapshot, initialize bool) error {
	previousLock, _, err := readRegularFile(dest, lockName)
	lockExists := err == nil
	if initialize && lockExists {
		return fmt.Errorf("%s already exists; run check or sync", lockName)
	}
	if err != nil && (!initialize || !errors.Is(err, fs.ErrNotExist)) {
		return err
	}
	pinned := map[string]string{}
	if lockExists {
		pinned, err = lockEntries(previousLock, next)
		if err != nil {
			return err
		}
	}
	return apply(dest, next, pinned, previousLock, lockExists)
}

func apply(dest *os.Root, next snapshot, pinned map[string]string, previousLock []byte, lockExists bool) error {
	paths := make(pathInventory)
	if _, err := paths.inspect(dest, lockName); err != nil {
		return err
	}
	if parent := paths[path.Dir(lockName)]; parent != nil && !parent.IsDir() {
		return fmt.Errorf("project file %q blocks %q", path.Dir(lockName), lockName)
	}
	old := make(snapshot)
	for _, name := range slices.Sorted(maps.Keys(next)) {
		info, err := paths.inspect(dest, name)
		if err != nil {
			return err
		}
		if info == nil {
			continue
		}
		if info.IsDir() {
			if _, wasFile := pinned[name]; wasFile {
				return fmt.Errorf("project directory %q replaced a managed file", name)
			}
			return fmt.Errorf("project directory %q blocks the update", name)
		}
		old[name], _, err = readRegularFile(dest, name)
		if err != nil {
			return err
		}
	}
	if err := checkPathAliases(dest, paths); err != nil {
		return err
	}
	if err := checkBlockingPaths(paths, next); err != nil {
		return err
	}
	if err := updatable(pinned, old, next); err != nil {
		return fmt.Errorf("destination: %w", err)
	}
	for _, name := range slices.Sorted(maps.Keys(next)) {
		data := next[name]
		previous, existed := old[name]
		if existed && bytes.Equal(previous, data) {
			continue
		}
		if err := dest.MkdirAll(path.Dir(name), 0750); err != nil {
			return err
		}
		if err := publishFile(dest, name, data, previous, existed); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(next)) {
		if _, err := unchangedFile(dest, name, next[name], true); err != nil {
			return err
		}
	}
	manifest := next.manifest()
	if lockExists && bytes.Equal(previousLock, manifest) {
		_, err := unchangedFile(dest, lockName, previousLock, true)
		return err
	}
	return publishFile(dest, lockName, manifest, previousLock, lockExists)
}
