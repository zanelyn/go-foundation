package main

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
)

func readRegularFile(root *os.Root, name string) ([]byte, fs.FileMode, error) {
	info, err := make(pathInventory).inspect(root, name)
	if err != nil {
		return nil, 0, err
	}
	if info == nil {
		return nil, 0, &fs.PathError{Op: "read", Path: name, Err: fs.ErrNotExist}
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("%q: expected a regular file", name)
	}
	data, err := root.ReadFile(name)
	return data, info.Mode().Perm(), err
}

func unchangedFile(root *os.Root, name string, previous []byte, existed bool) (fs.FileMode, error) {
	current, mode, err := readRegularFile(root, name)
	if !existed && errors.Is(err, fs.ErrNotExist) {
		return 0600, nil
	}
	if err != nil {
		return 0, err
	}
	if !existed || !bytes.Equal(current, previous) {
		return 0, fmt.Errorf("%q changed during foundation update", name)
	}
	return mode, nil
}

func publishFile(root *os.Root, name string, data, previous []byte, existed bool) (result error) {
	// A sibling temporary file and its destination share a filesystem.
	temporary := path.Join(path.Dir(name), ".foundation-sync-"+rand.Text())
	file, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if err := root.Remove(temporary); err != nil && !errors.Is(err, fs.ErrNotExist) {
			result = errors.Join(result, err)
		}
	}()
	if _, err := file.Write(data); err != nil {
		return errors.Join(err, file.Close())
	}
	mode, err := unchangedFile(root, name, previous, existed)
	if err != nil {
		return errors.Join(err, file.Close())
	}
	if err := errors.Join(file.Chmod(mode), file.Close()); err != nil {
		return err
	}
	// Rename replaces the destination in one filesystem operation. An open or
	// otherwise protected destination can fail on Windows; leave it in place.
	return root.Rename(temporary, name)
}

// pathInventory records each component without traversing links. Children of
// absent paths and regular files do not exist in the current directory tree.
type pathInventory map[string]fs.FileInfo

func (p pathInventory) inspect(root *os.Root, name string) (fs.FileInfo, error) {
	if info, ok := p[name]; ok {
		return info, nil
	}
	if name != "." {
		parent, err := p.inspect(root, path.Dir(name))
		if err != nil {
			return nil, err
		}
		if parent == nil || !parent.IsDir() {
			p[name] = nil
			return nil, nil
		}
	}
	info, err := root.Lstat(name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if info != nil && !info.IsDir() && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%q: expected a regular file or directory", name)
	}
	if info != nil && name != "." {
		// A lookup on a case-insensitive volume (including an 8.3 alias) can
		// succeed for a different directory entry. Never adopt that entry.
		entries, err := fs.ReadDir(root.FS(), path.Dir(name))
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Name() == path.Base(name) }) {
			return nil, fmt.Errorf("%q aliases a differently named directory entry", name)
		}
	}
	p[name] = info
	return info, nil
}

type destinationName struct {
	name string
	info fs.FileInfo // nil when this path has yet to be created
}

type destinationDirectory struct {
	parent, path string
	info         fs.FileInfo
	names        []destinationName
}

// Compare names on the destination volume, including paths that have not been
// created yet. Mount points and per-directory case sensitivity can differ.
func checkPathAliases(dest *os.Root, paths pathInventory) error {
	var directories []*destinationDirectory
	for _, name := range slices.Sorted(maps.Keys(paths)) {
		if name == "." {
			continue
		}
		parent := path.Dir(name)
		at := slices.IndexFunc(directories, func(d *destinationDirectory) bool {
			return parent == d.parent || (paths[parent] != nil && paths[parent].IsDir() && os.SameFile(paths[parent], d.info))
		})
		if at == -1 {
			at = len(directories)
			// A future directory inherits the naming rules of its nearest
			// existing directory.
			probeParent := parent
			for paths[probeParent] == nil || !paths[probeParent].IsDir() {
				probeParent = path.Dir(probeParent)
			}
			directories = append(directories, &destinationDirectory{parent: parent, path: probeParent, info: paths[parent]})
		}
		d := directories[at]
		d.names = append(d.names, destinationName{name, paths[name]})
	}
	for _, d := range directories {
		if err := d.check(dest); err != nil {
			return err
		}
	}
	return nil
}

func (d *destinationDirectory) check(dest *os.Root) (result error) {
	// Existing files can alias only when the filesystem reports the same
	// identity. Distinct hard links can have that identity and remain valid
	// independent rename destinations. Probe their names, not their inodes.
	var probe string
	for _, entry := range d.names {
		possible := slices.ContainsFunc(d.names, func(other destinationName) bool {
			if entry.name == other.name {
				return false
			}
			if entry.info == nil || other.info == nil {
				return entry.info == other.info
			}
			return os.SameFile(entry.info, other.info)
		})
		if !possible {
			continue
		}
		if probe == "" {
			probe = path.Join(d.path, ".foundation-sync-"+rand.Text())
			if err := dest.Mkdir(probe, 0700); err != nil {
				return err
			}
			defer func() { result = errors.Join(result, dest.RemoveAll(probe)) }()
		}
		suffix := path.Base(entry.name)
		if runtime.GOOS == "windows" && entry.info != nil {
			// Expand existing 8.3 aliases before testing the directory entry.
			full, err := filepath.EvalSymlinks(filepath.Join(dest.Name(), filepath.FromSlash(entry.name)))
			if err != nil {
				return err
			}
			suffix = filepath.Base(full)
		}
		marker := path.Join(probe, suffix)
		file, err := dest.OpenFile(marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, fs.ErrExist) {
			previous, err := dest.ReadFile(marker)
			if err != nil {
				return fmt.Errorf("destination path %q: %w", entry.name, err)
			}
			return fmt.Errorf("%q and %q refer to the same destination path", previous, entry.name)
		}
		if err != nil {
			return err
		}
		_, err = file.WriteString(entry.name)
		if err := errors.Join(err, file.Close()); err != nil {
			return err
		}
	}
	return nil
}

func checkBlockingPaths(paths pathInventory, next snapshot) error {
	for _, name := range slices.Sorted(maps.Keys(next)) {
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if info := paths[dir]; info != nil && !info.IsDir() {
				return fmt.Errorf("project file %q blocks %q", dir, name)
			}
		}
	}
	return nil
}
