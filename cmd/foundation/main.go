// Command foundation installs and checks the embedded engineering assets.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const usage = "usage: foundation {check|init|sync} [-root directory]"

func run(args []string) (result error) {
	if len(args) == 0 {
		return errors.New(usage)
	}
	var command string
	if args[0] == "check" || args[0] == "init" || args[0] == "sync" {
		command, args = args[0], args[1:]
	}
	flags := flag.NewFlagSet("foundation", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	rootPath := flags.String("root", "", "consumer repository root")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("%s: %w", usage, err)
	}
	if command == "" && flags.NArg() == 1 {
		command = flags.Arg(0)
	} else if flags.NArg() != 0 {
		return errors.New(usage)
	}
	if command != "check" && command != "init" && command != "sync" {
		return errors.New(usage)
	}
	dir := *rootPath
	if dir == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		dir, err = consumerRoot(cwd)
		if err != nil {
			return err
		}
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%q: expected a repository directory", dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, root.Close()) }()
	next, err := embeddedAssets()
	if err != nil {
		return err
	}
	if command == "check" {
		return next.verify(root)
	}
	return update(root, next, command == "init")
}

// consumerRoot finds the nearest Git checkout or installed foundation. A lock
// also identifies an adopted source export without Git metadata.
func consumerRoot(cwd string) (string, error) {
	for dir := cwd; ; dir = filepath.Dir(dir) {
		marker, err := os.Lstat(filepath.Join(dir, ".git"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		// Linked worktrees and submodules use a regular .git file.
		if marker != nil && (marker.IsDir() || marker.Mode().IsRegular()) {
			return dir, nil
		}

		engineering, err := os.Lstat(filepath.Join(dir, "engineering"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if engineering != nil && engineering.IsDir() {
			lock, err := os.Lstat(filepath.Join(dir, lockName))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
			if lock != nil {
				if !lock.Mode().IsRegular() {
					return "", fmt.Errorf("%q: expected a regular foundation lock", filepath.Join(dir, lockName))
				}
				return dir, nil
			}
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	if filepath.Base(cwd) == "engineering" {
		return filepath.Dir(cwd), nil
	}
	return cwd, nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
