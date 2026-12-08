package main

import (
	"errors"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// safeUploadFilename reduces a filename picked on this computer to the plain
// base name the catalog stores: no directory components, no control
// characters and at most 240 characters. native_bridge.go applies it to the
// files the native UI imports.
func safeUploadFilename(filename string) (string, error) {
	filename = filepath.Base(strings.ReplaceAll(filename, `\`, "/"))
	filename = strings.TrimSpace(filename)
	if filename == "." || filename == "" || filename == "/" || !utf8.ValidString(filename) || utf8.RuneCountInString(filename) > 240 {
		return "", errors.New("filename must contain 1 to 240 characters")
	}
	for _, character := range filename {
		if unicode.IsControl(character) {
			return "", errors.New("filename cannot contain control characters")
		}
	}
	return filename, nil
}
