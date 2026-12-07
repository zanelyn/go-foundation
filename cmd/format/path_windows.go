package main

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// The resolved name follows Windows directory junctions as well as symlinks.
func resolveWorktreePath(path string) (_ string, result error) {
	// #nosec G304 G703 -- The formatter inspects paths selected from Git or supplied by the caller.
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { result = errors.Join(result, file.Close()) }()

	for size := uint32(windows.MAX_PATH); ; {
		buffer := make([]uint16, size)
		length, err := windows.GetFinalPathNameByHandle(windows.Handle(file.Fd()), &buffer[0], size, 0)
		if err != nil {
			return "", err
		}
		if length < size {
			return windows.UTF16ToString(buffer[:length]), nil
		}
		size = length
	}
}
