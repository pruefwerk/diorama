package configpath

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

var ErrContentRefOutsideRoot = errors.New("contentRef resolves outside configuration root")

func CleanRelativeContentRef(ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" || filepath.IsAbs(ref) {
		return "", false
	}
	clean := filepath.Clean(ref)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", false
	}
	return clean, true
}

func ResolveContentRef(root string, ref string) (string, error) {
	clean, ok := CleanRelativeContentRef(ref)
	if !ok {
		return "", ErrContentRefOutsideRoot
	}
	rootPath, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	rootPath, err = filepath.EvalSymlinks(rootPath)
	if err != nil {
		return "", err
	}
	targetPath := filepath.Join(rootPath, clean)
	targetPath, err = filepath.EvalSymlinks(targetPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		return "", err
	}
	rel, err := filepath.Rel(rootPath, targetPath)
	if err != nil {
		return "", err
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", ErrContentRefOutsideRoot
	}
	return targetPath, nil
}
