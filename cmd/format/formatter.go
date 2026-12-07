package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const (
	formatterVersion = "2.15.0"
	formatterConfig  = ".golangci.yml"
)

type formatter struct {
	binary string
	root   string
	config string
}

func newFormatter(ctx context.Context, root, config string) (formatter, error) {
	config, err := filepath.Abs(config)
	if err != nil {
		return formatter{}, err
	}
	if _, err := os.Stat(config); err != nil {
		return formatter{}, fmt.Errorf("locate formatter configuration: %w", err)
	}
	binary, err := exec.LookPath("golangci-lint")
	if err != nil {
		return formatter{}, err
	}
	binary, err = filepath.Abs(binary)
	if err != nil {
		return formatter{}, err
	}
	// #nosec G204 G702 -- The executable is resolved from PATH and receives fixed version arguments.
	out, err := output(exec.CommandContext(ctx, binary, "version", "--short"))
	if err != nil {
		return formatter{}, err
	}
	if version := strings.TrimSpace(string(out)); version != formatterVersion {
		return formatter{}, fmt.Errorf("golangci-lint %s is required for formatting, found %s", formatterVersion, version)
	}
	return formatter{binary: binary, root: root, config: config}, nil
}

func (f formatter) formatSource(ctx context.Context, path string, src []byte) ([]byte, error) {
	if err := checkGoSyntax(path, src); err != nil {
		return nil, err
	}
	// #nosec G204 G702 -- The formatter accepts explicit repository configuration and source on stdin.
	cmd := exec.CommandContext(ctx, f.binary, "fmt", "--stdin", "--config", f.config)
	cmd.Dir = f.root
	cmd.Stdin = bytes.NewReader(src)
	formatted, err := output(cmd)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(formatted)) == 0 {
		return nil, errors.New("formatter returned empty source")
	}
	return formatted, nil
}

func checkGoSyntax(path string, src []byte) error {
	// golangci-lint can warn about invalid Go and still exit successfully.
	_, err := parser.ParseFile(token.NewFileSet(), path, src, parser.SkipObjectResolution)
	return err
}

func (f formatter) checkGoFiles(ctx context.Context, paths []string) error {
	const maxCommandBytes = 16 << 10
	args := []string{"fmt", "--diff", "--config", f.config, "--"}
	var problems []error
	for len(paths) > 0 {
		// Leave room for Windows command-line quoting and the inherited environment on Unix.
		size := len(f.binary) + len(f.config) + 64
		count := 0
		for count < len(paths) {
			size += len(paths[count]) + 3
			if size > maxCommandBytes && count > 0 {
				break
			}
			count++
		}
		if err := f.checkGoBatch(ctx, append(args, paths[:count]...)); err != nil {
			problems = append(problems, err)
		}
		paths = paths[count:]
	}
	return errors.Join(problems...)
}

func (f formatter) checkGoBatch(ctx context.Context, args []string) error {
	// #nosec G204 G702 -- Paths are resolved Go files selected by Git or the caller.
	cmd := exec.CommandContext(ctx, f.binary, args...)
	cmd.Dir = f.root
	var detail bytes.Buffer
	cmd.Stderr = &detail
	diff, err := cmd.Output()
	if err == nil {
		return nil
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 && len(diff) != 0 {
		return fmt.Errorf("source needs Go formatting; run go -C engineering tool format write on the files shown:\n%s", bytes.TrimSuffix(diff, []byte("\n")))
	}
	return fmt.Errorf("check Go formatting: %w: %s", err, strings.TrimSpace(detail.String()))
}

func checkedFile(path string) bool {
	switch filepath.Base(path) {
	case ".editorconfig", ".gitattributes", ".gitignore", "go.mod", "go.sum":
		return true
	}
	switch filepath.Ext(path) {
	case ".go", ".md", ".yaml", ".yml", ".sql":
		return true
	}
	return jsonSyntax(path) != ""
}

func (f formatter) checkContents(ctx context.Context, path string, src []byte) error {
	if err := checkTextContents(path, src); err != nil {
		return err
	}
	if filepath.Ext(path) != ".go" {
		return nil
	}
	formatted, err := f.formatSource(ctx, path, src)
	if err != nil {
		return err
	}
	if !bytes.Equal(src, formatted) {
		return errors.New("needs Go formatting; review the staged diff and stage the intended formatting changes")
	}
	return nil
}

func checkTextContents(path string, src []byte) error {
	if !utf8.Valid(src) || bytes.HasPrefix(src, []byte("\xef\xbb\xbf")) {
		return errors.New("expected UTF-8 without a BOM")
	}
	if bytes.ContainsRune(src, '\x00') {
		return errors.New("unexpected NUL byte")
	}
	if bytes.ContainsRune(src, '\r') || (len(src) > 0 && src[len(src)-1] != '\n') {
		return errors.New("expected LF line endings and a final newline")
	}
	if syntax := jsonSyntax(path); syntax != "" {
		return checkJSON(src, syntax)
	}
	if ext := filepath.Ext(path); ext == ".yml" || ext == ".yaml" {
		return checkYAMLConflictMarkers(src)
	}
	return nil
}
