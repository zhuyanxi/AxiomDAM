package ingest

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

var ErrSourceChanged = errors.New("source file changed during import; rerun the scan")

type SourceFile struct {
	Relative string
	Path     string
	Size     int64
	ModTime  int64
}

func canonicalDirectory(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("source and state paths must be directories")
	}
	return filepath.Clean(resolved), nil
}

func Scan(ctx context.Context, source, state string) (string, []SourceFile, error) {
	root, err := canonicalDirectory(source)
	if err != nil {
		return "", nil, err
	}
	stateRoot, err := canonicalCandidate(state)
	if err != nil {
		return "", nil, err
	}
	if inside(root, stateRoot) {
		return "", nil, errors.New("checkpoint and staging directory must be outside the source folder")
	}
	files := []SourceFile{}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkError error) error {
		if walkError != nil {
			return walkError
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		if !utf8.ValidString(relative) {
			return errors.New("source file path is not valid UTF-8")
		}
		files = append(files, SourceFile{Relative: relative, Path: path, Size: info.Size(), ModTime: info.ModTime().UnixNano()})
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	sort.Slice(files, func(left, right int) bool { return files[left].Relative < files[right].Relative })
	return root, files, nil
}

func canonicalCandidate(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	current := filepath.Clean(absolute)
	suffix := []string{}
	for {
		if _, err := os.Lstat(current); err == nil {
			resolved, err := filepath.EvalSymlinks(current)
			if err != nil {
				return "", err
			}
			for index := len(suffix) - 1; index >= 0; index-- {
				resolved = filepath.Join(resolved, suffix[index])
			}
			return filepath.Clean(resolved), nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", errors.New("state directory has no existing parent")
		}
		suffix = append(suffix, filepath.Base(current))
		current = parent
	}
}

func ensureStateOutside(root, state string) error {
	stateRoot, err := canonicalCandidate(state)
	if err != nil {
		return err
	}
	if inside(root, stateRoot) {
		return errors.New("checkpoint and staging directory must be outside the source folder")
	}
	return nil
}

func inside(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && (relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))))
}
