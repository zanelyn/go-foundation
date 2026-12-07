// Command format runs the repository's Go formatter and checks staged blobs.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const usage = "usage: go -C engineering tool format write <file.go>... | check [file ...] | staged | stdin [source.go | directory] | version"

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		log.New(os.Stderr, "", 0).Fatal(err)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	command := args[0]
	paths := args[1:]
	switch command {
	case "stdin":
		if len(paths) > 1 {
			return errors.New(usage)
		}
	case "version", "staged":
		if len(paths) != 0 {
			return errors.New(usage)
		}
	case "write":
		if len(paths) == 0 {
			return errors.New(usage)
		}
	case "check":
	default:
		return errors.New(usage)
	}
	if command == "version" {
		_, err := fmt.Fprintln(os.Stdout, formatterVersion)
		return err
	}
	if command == "staged" {
		return checkStaged(ctx)
	}
	root, err := git(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	dir := strings.TrimSuffix(string(root), "\n")
	if command == "stdin" {
		source := "."
		if len(paths) != 0 {
			source = paths[0]
		}
		return formatEditorBuffer(ctx, dir, source, os.Stdin, os.Stdout)
	}
	return formatter{root: dir}.worktree(ctx, paths, command == "write")
}

func formatEditorBuffer(ctx context.Context, root, source string, input io.Reader, result io.Writer) error {
	dir := source
	if filepath.Ext(source) == ".go" {
		// A new buffer need not have a file on disk. A directory named *.go
		// is also valid when Task supplies the editor's launch directory.
		// #nosec G703 -- The editor selects this local path; Stat checks its type and the buffer contents come from stdin.
		info, err := os.Stat(source)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if info == nil || !info.IsDir() {
			dir, _ = filepath.Split(source)
			if dir == "" {
				dir = "."
			}
		}
	}
	module, err := moduleDirectory(dir, root)
	if err != nil {
		return err
	}
	tool, err := newFormatter(ctx, module, filepath.Join(root, formatterConfig))
	if err != nil {
		return err
	}
	src, err := io.ReadAll(input)
	if err != nil {
		return err
	}
	formatted, err := tool.formatSource(ctx, source, src)
	if err != nil {
		return err
	}
	_, err = result.Write(formatted)
	return err
}

func nulList(out []byte) []string {
	if len(out) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
}

// lsFiles lists repository-relative names for the entire tree from any subdirectory.
func lsFiles(ctx context.Context, options ...string) ([]string, error) {
	args := append([]string{"--no-literal-pathspecs", "ls-files", "--full-name", "-z"}, options...)
	out, err := git(ctx, append(args, "--", ":(top,literal)")...)
	if err != nil {
		return nil, err
	}
	return nulList(out), nil
}

func git(ctx context.Context, args ...string) ([]byte, error) {
	// Relative Git environment paths are interpreted in the caller's directory.
	// Replacement refs must not change the committed tree or staged blob we read.
	// #nosec G204 -- Callers supply Git operations and read blob IDs from Git's raw diff.
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks", "--no-replace-objects"}, args...)...)
	return output(cmd)
}

func output(cmd *exec.Cmd) ([]byte, error) {
	var detail bytes.Buffer
	cmd.Stderr = &detail
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %s", cmd.Args[0], err, strings.TrimSpace(detail.String()))
	}
	return out, nil
}
