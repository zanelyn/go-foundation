package main

import (
	"bytes"
	"fmt"
)

func checkYAMLConflictMarkers(src []byte) error {
	// Require a complete column-zero block regardless of YAML scalar style.
	// Git uses the same configurable width for each marker in a block.
	type opening struct {
		line    int
		divided bool
	}
	openings := make(map[int]opening)
	lineNumber := 0
	for line := range bytes.SplitSeq(src, []byte{'\n'}) {
		lineNumber++
		kind, width := yamlConflictMarker(line)
		start := openings[width]
		switch kind {
		case '<':
			if !start.divided {
				openings[width] = opening{line: lineNumber}
			}
		case '=':
			if start.line != 0 {
				start.divided = true
				openings[width] = start
			}
		case '>':
			if start.divided {
				return fmt.Errorf("leftover Git conflict markers at line %d", start.line)
			}
		}
	}
	return nil
}

func yamlConflictMarker(line []byte) (byte, int) {
	if len(line) == 0 {
		return 0, 0
	}
	kind := line[0]
	switch kind {
	case '<', '=', '>':
	default:
		return 0, 0
	}

	width := 1
	for width < len(line) && line[width] == kind {
		width++
	}
	suffix := line[width:]
	if kind == '=' {
		if len(bytes.Trim(suffix, " \t")) != 0 {
			return 0, 0
		}
	} else if len(suffix) > 0 && suffix[0] != ' ' && suffix[0] != '\t' {
		return 0, 0
	}
	return kind, width
}
