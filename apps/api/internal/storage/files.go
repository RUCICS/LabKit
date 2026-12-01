package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ErrFileTooLarge is returned by Put when the content exceeds its limit.
var ErrFileTooLarge = errors.New("file too large")

// ErrBadPath is returned for a path segment that is empty, "." or "..", or
// contains a separator.
var ErrBadPath = errors.New("bad path segment")

// FileStore keeps files that staff upload for download: lab materials and
// CLI builds. Files are addressed by a directory and a name, each a single
// path segment under the root.
type FileStore struct {
	root string
}

func NewFileStore(root string) *FileStore {
	return &FileStore{root: root}
}

// PutResult describes a stored file.
type PutResult struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Put stores content as dir/name, replacing any previous file atomically:
// a reader never sees a half-written file.
func (s *FileStore) Put(dir, name string, content io.Reader, limit int64) (PutResult, error) {
	path, err := s.path(dir, name)
	if err != nil {
		return PutResult{}, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return PutResult{}, fmt.Errorf("create directory: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".upload-*")
	if err != nil {
		return PutResult{}, fmt.Errorf("create temporary file: %w", err)
	}
	defer os.Remove(tmp.Name())
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(content, limit+1))
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return PutResult{}, fmt.Errorf("write file: %w", err)
	}
	if n > limit {
		return PutResult{}, ErrFileTooLarge
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return PutResult{}, fmt.Errorf("chmod file: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return PutResult{}, fmt.Errorf("replace file: %w", err)
	}
	return PutResult{Name: name, Size: n, SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}

// Open opens dir/name for reading. A missing file is reported with an error
// that satisfies errors.Is(err, os.ErrNotExist).
func (s *FileStore) Open(dir, name string) (*os.File, os.FileInfo, error) {
	path, err := s.path(dir, name)
	if err != nil {
		return nil, nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, nil, fmt.Errorf("%s: %w", name, os.ErrNotExist)
	}
	return f, info, nil
}

// Missing returns the names that have no regular file under dir.
func (s *FileStore) Missing(dir string, names []string) ([]string, error) {
	var missing []string
	for _, name := range names {
		path, err := s.path(dir, name)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			missing = append(missing, name)
		case err != nil:
			return nil, err
		case !info.Mode().IsRegular():
			missing = append(missing, name)
		}
	}
	return missing, nil
}

func (s *FileStore) path(dir, name string) (string, error) {
	for _, segment := range []string{dir, name} {
		if segment == "" || segment == "." || segment == ".." || strings.ContainsAny(segment, `/\`) {
			return "", fmt.Errorf("%w: %q", ErrBadPath, segment)
		}
	}
	return filepath.Join(s.root, dir, name), nil
}
