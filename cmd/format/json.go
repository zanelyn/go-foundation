package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

func jsonSyntax(path string) string {
	switch filepath.Ext(path) {
	case ".jsonc", ".code-workspace", ".code-snippets":
		return "JSONC"
	case ".json":
		if filepath.IsLocal(path) && filepath.Base(filepath.Dir(path)) == ".vscode" {
			switch filepath.Base(path) {
			case "settings.json", "extensions.json", "launch.json", "tasks.json", "mcp.json":
				return "JSONC"
			}
		}
		return "JSON"
	default:
		return ""
	}
}

func checkJSON(src []byte, syntax string) error {
	if syntax == "JSONC" {
		normalized, err := normalizeJSONC(src)
		if err != nil {
			return err
		}
		src = normalized
	}
	var value json.RawMessage
	if err := json.Unmarshal(src, &value); err != nil {
		if invalid, ok := errors.AsType[*json.SyntaxError](err); ok && invalid.Offset > 0 {
			prefix := src[:invalid.Offset-1]
			line := bytes.Count(prefix, []byte{'\n'}) + 1
			column := len(prefix) - bytes.LastIndexByte(prefix, '\n')
			return fmt.Errorf("invalid %s at line %d, byte column %d: %w", syntax, line, column, err)
		}
		return fmt.Errorf("invalid %s: %w", syntax, err)
	}
	return nil
}

// normalizeJSONC masks comments and trailing commas so JSON errors retain their source offsets.
func normalizeJSONC(src []byte) ([]byte, error) {
	normalized := bytes.Clone(src)
	previous, beforePrevious := -1, -1
	for i := 0; i < len(src); i++ {
		switch src[i] {
		case ' ', '\t', '\n', '\r':
			continue
		case '"':
			// Skip string contents, leaving escape and termination checks to encoding/json.
			for i++; i < len(src) && src[i] != '"'; i++ {
				if src[i] == '\\' {
					i++
				}
			}
		case '/':
			end := i
			switch {
			case bytes.HasPrefix(src[i:], []byte("//")):
				end = len(src)
				if newline := bytes.IndexByte(src[i:], '\n'); newline >= 0 {
					end = i + newline
				}
			case bytes.HasPrefix(src[i:], []byte("/*")):
				closing := bytes.Index(src[i+2:], []byte("*/"))
				if closing < 0 {
					return nil, fmt.Errorf("invalid JSONC: unterminated block comment at byte %d", i+1)
				}
				end = i + 2 + closing + 2
			}
			if end > i {
				for j := i; j < end; j++ {
					if src[j] != '\n' {
						normalized[j] = ' '
					}
				}
				i = end - 1
				continue
			}
		case ']', '}':
			// An opening delimiter, colon, or another comma cannot end a value.
			if previous >= 0 && src[previous] == ',' && beforePrevious >= 0 &&
				strings.IndexByte("{[:,", src[beforePrevious]) < 0 {
				normalized[previous] = ' '
			}
		}
		beforePrevious, previous = previous, i
	}
	return normalized, nil
}
