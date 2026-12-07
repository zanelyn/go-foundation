package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

func checkStaged(ctx context.Context) (result error) {
	// Without rename detection each move has an ordinary deletion and addition.
	// Full object IDs identify exactly the staged bytes even on an unborn branch.
	out, err := git(ctx, "diff", "--cached", "--raw", "--no-abbrev", "--no-renames", "--no-relative", "-z", "--")
	if err != nil {
		return err
	}
	records := nulList(out)
	var problems []error
	var staged *indexFormatter
	for i := 0; i < len(records); i += 2 {
		fields := strings.Fields(records[i])
		if i+1 >= len(records) || len(fields) != 5 {
			return errors.New("invalid raw diff from git")
		}
		path := records[i+1]
		if fields[4] == "U" {
			return fmt.Errorf("%q: resolve the index conflict before committing", path)
		}
		regular := fields[1] == "100644" || fields[1] == "100755"
		if !regular {
			if path == formatterConfig || path == "go.mod" {
				return missingFormatterInput(path)
			}
			continue // Deleted paths, symlinks and submodules have no source to check.
		}
		if !checkedFile(path) {
			continue
		}
		var f formatter
		if filepath.Ext(path) == ".go" {
			if staged == nil {
				dir, err := os.MkdirTemp("", "go-format-*")
				if err != nil {
					return err
				}
				defer func() { result = errors.Join(result, os.RemoveAll(dir)) }()
				staged, err = newIndexFormatter(ctx, dir)
				if err != nil {
					return err
				}
			}
			f, err = staged.forSource(ctx, path)
			if err != nil {
				return err
			}
		}
		blob, err := git(ctx, "cat-file", "blob", fields[3])
		if err != nil {
			return fmt.Errorf("read staged %q: %w", path, err)
		}
		if err := f.checkContents(ctx, path, blob); err != nil {
			problems = append(problems, fmt.Errorf("staged %q: %w", path, err))
		}
	}
	return errors.Join(problems...)
}

// Each indexed module has a private working directory containing its own
// go.mod. GCI reads the local module there, including during partial staging.
type indexFormatter struct {
	tool    formatter
	modules map[string]string // indexed go.mod path to its blob ID
	dirs    map[string]string // indexed go.mod path to its temporary directory
}

func newIndexFormatter(ctx context.Context, dir string) (*indexFormatter, error) {
	records, err := lsFiles(ctx, "--stage")
	if err != nil {
		return nil, err
	}
	var configBlob string
	modules := make(map[string]string)
	for _, record := range records {
		metadata, name, _ := strings.Cut(record, "\t")
		if name != formatterConfig && path.Base(name) != "go.mod" {
			continue
		}
		fields := strings.Fields(metadata)
		var blob string
		if len(fields) == 3 && fields[2] == "0" && (fields[0] == "100644" || fields[0] == "100755") {
			blob = fields[1]
		}
		if name == formatterConfig {
			configBlob = blob
		} else {
			modules[name] = blob
		}
	}
	if configBlob == "" {
		return nil, missingFormatterInput(formatterConfig)
	}
	config := filepath.Join(dir, formatterConfig)
	if err := writeIndexBlob(ctx, configBlob, config); err != nil {
		return nil, err
	}
	tool, err := newFormatter(ctx, dir, config)
	if err != nil {
		return nil, err
	}
	return &indexFormatter{tool: tool, modules: modules, dirs: make(map[string]string)}, nil
}

func (f *indexFormatter) forSource(ctx context.Context, source string) (formatter, error) {
	for dir := path.Dir(source); ; dir = path.Dir(dir) {
		name := path.Join(dir, "go.mod")
		if blob, found := f.modules[name]; found {
			if blob == "" {
				return formatter{}, missingFormatterInput(name)
			}
			moduleDir := f.dirs[name]
			if moduleDir == "" {
				var err error
				moduleDir, err = os.MkdirTemp(f.tool.root, "module-*")
				if err != nil {
					return formatter{}, err
				}
				if err := writeIndexBlob(ctx, blob, filepath.Join(moduleDir, "go.mod")); err != nil {
					return formatter{}, err
				}
				f.dirs[name] = moduleDir
			}
			tool := f.tool
			tool.root = moduleDir
			return tool, nil
		}
		if dir == "." {
			return formatter{}, missingFormatterInput("go.mod")
		}
	}
}

func writeIndexBlob(ctx context.Context, blob, destination string) error {
	contents, err := git(ctx, "cat-file", "blob", blob)
	if err != nil {
		return err
	}
	return os.WriteFile(destination, contents, 0o600)
}

func missingFormatterInput(name string) error {
	return fmt.Errorf("%s: restore and stage as a regular file without index conflicts", name)
}
