package store

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/VITCS/super-couscous/backend/internal/engine"
)

const (
	maxFiles     = 5000
	maxFileBytes = 1 << 20
)

// CleanPath normalizes a user-supplied relative path and rejects traversal.
func CleanPath(p string) (string, error) {
	p = strings.ReplaceAll(p, "\\", "/")
	p = path.Clean("/" + p)[1:]
	if p == "" || p == "." || strings.HasPrefix(p, "../") || strings.Contains(p, "/../") {
		return "", fmt.Errorf("invalid path %q", p)
	}
	return p, nil
}

func (s *Store) projectDir(id string) string { return filepath.Join(s.dir, "projects", id) }

// SaveFiles writes files into a project's working copy (merging with existing files).
func (s *Store) SaveFiles(projectID string, files []engine.File) (int, error) {
	root := s.projectDir(projectID)
	n := 0
	for _, f := range files {
		if n >= maxFiles {
			return n, fmt.Errorf("too many files (max %d)", maxFiles)
		}
		p, err := CleanPath(f.Path)
		if err != nil {
			return n, err
		}
		if len(f.Content) > maxFileBytes || engine.Skip(p) {
			continue
		}
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return n, err
		}
		if err := os.WriteFile(full, []byte(f.Content), 0o644); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// SaveZip extracts a zip archive into the project, guarding against zip-slip.
func (s *Store) SaveZip(projectID string, r io.ReaderAt, size int64) (int, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return 0, fmt.Errorf("not a valid zip: %w", err)
	}
	// Strip a single common top-level folder (GitHub-style archives).
	prefix := commonPrefix(zr.File)
	var files []engine.File
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() || zf.UncompressedSize64 > maxFileBytes {
			continue
		}
		name := strings.TrimPrefix(zf.Name, prefix)
		rc, err := zf.Open()
		if err != nil {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(rc, maxFileBytes+1))
		rc.Close()
		if err != nil || len(b) > maxFileBytes {
			continue
		}
		files = append(files, engine.File{Path: name, Content: string(b)})
		if len(files) > maxFiles {
			return 0, fmt.Errorf("too many files (max %d)", maxFiles)
		}
	}
	return s.SaveFiles(projectID, files)
}

func commonPrefix(files []*zip.File) string {
	var prefix string
	for i, f := range files {
		i0 := strings.Index(f.Name, "/")
		if i0 < 0 {
			return ""
		}
		top := f.Name[:i0+1]
		if i == 0 {
			prefix = top
		} else if top != prefix {
			return ""
		}
	}
	return prefix
}

// LoadFiles reads every file in a project's working copy.
func (s *Store) LoadFiles(projectID string) ([]engine.File, error) {
	root := s.projectDir(projectID)
	var out []engine.File
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out = append(out, engine.File{Path: filepath.ToSlash(rel), Content: string(b)})
		return nil
	})
	return out, err
}

// ReadFile reads one file from a project.
func (s *Store) ReadFile(projectID, rel string) (string, error) {
	p, err := CleanPath(rel)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(filepath.Join(s.projectDir(projectID), filepath.FromSlash(p)))
	return string(b), err
}

// WriteFile overwrites one project file.
func (s *Store) WriteFile(projectID, rel, content string) error {
	_, err := s.SaveFiles(projectID, []engine.File{{Path: rel, Content: content}})
	return err
}

// DeleteProjectFiles removes a project's working copy.
func (s *Store) DeleteProjectFiles(projectID string) error {
	return os.RemoveAll(s.projectDir(projectID))
}
