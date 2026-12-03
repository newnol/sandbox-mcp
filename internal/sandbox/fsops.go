package sandbox

import (
	"context"
	"encoding/base64"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// writeDenyPrefixes are paths that must never be written to from MCP tools.
var writeDenyPrefixes = []string{"/proc", "/sys", "/dev"}

// ReadFileIn implements the read_file tool.
func (e *Engine) ReadFileIn(path string, offset, limit int64) (string, bool, error) {
	if path == "" {
		return "", false, fmt.Errorf("path must not be empty")
	}
	path = expandPath(path, e.cfg.WorkspaceDir)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false, fmt.Errorf("read %s: %w", path, err)
	}
	if offset > 0 {
		if offset >= int64(len(data)) {
			data = nil
		} else {
			data = data[offset:]
		}
	}
	total := int64(len(data))
	if limit > 0 && limit < total {
		data = data[:limit]
	}
	truncated := false
	if b, t := truncateBytes(data, e.cfg.MaxOutputBytes); t {
		data = b
		truncated = true
	}
	return string(data), truncated, nil
}

// WriteFileIn implements the write_file tool.
func (e *Engine) WriteFileIn(path, content string, appendMode bool) (int, error) {
	if path == "" {
		return 0, fmt.Errorf("path must not be empty")
	}
	path = expandPath(path, e.cfg.WorkspaceDir)
	for _, p := range writeDenyPrefixes {
		if strings.HasPrefix(path, p) {
			return 0, fmt.Errorf("writing under %s is not allowed", p)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return 0, fmt.Errorf("mkdir: %w", err)
	}
	flags := os.O_CREATE | os.O_WRONLY
	if appendMode {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		return 0, fmt.Errorf("write %s: %w", path, err)
	}
	n, err := f.WriteString(content)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return n, fmt.Errorf("write %s: %w", path, err)
	}
	e.Audit("write_file", map[string]any{"path": path, "bytes": n, "append": appendMode})
	return n, nil
}

// DirEntry is one entry of list_directory.
type DirEntry struct {
	Name    string    `json:"name"`
	Type    string    `json:"type"`
	Size    int64     `json:"size"`
	Mode    string    `json:"mode"`
	ModTime time.Time `json:"mod_time"`
}

// ListDir implements the list_directory tool.
func (e *Engine) ListDir(path string) ([]DirEntry, error) {
	if path == "" {
		path = e.cfg.WorkspaceDir
	}
	path = expandPath(path, e.cfg.WorkspaceDir)
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", path, err)
	}
	out := make([]DirEntry, 0, len(entries))
	for _, ent := range entries {
		de := DirEntry{Name: ent.Name(), ModTime: time.Time{}}
		info, err := ent.Info()
		if err == nil {
			de.Size = info.Size()
			de.Mode = info.Mode().String()
			de.ModTime = info.ModTime()
		}
		switch {
		case ent.IsDir():
			de.Type = "dir"
		case info != nil && info.Mode()&os.ModeSymlink != 0:
			de.Type = "symlink"
		default:
			de.Type = "file"
		}
		out = append(out, de)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// SearchHit describes one search_files result.
type SearchHit struct {
	Path    string `json:"path"`
	Line    int    `json:"line,omitempty"`
	Context string `json:"context,omitempty"`
}

// SearchFiles implements the search_files tool: glob over names, optionally
// grep-style content matching inside files.
func (e *Engine) SearchFiles(root, pattern, contentPattern string, maxResults int) ([]SearchHit, error) {
	if pattern == "" && contentPattern == "" {
		return nil, fmt.Errorf("pattern or content_pattern is required")
	}
	if root == "" {
		root = e.cfg.WorkspaceDir
	}
	root = expandPath(root, e.cfg.WorkspaceDir)
	if maxResults <= 0 || maxResults > 500 {
		maxResults = 100
	}
	var hits []SearchHit
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // skip unreadable entries
		}
		if len(hits) >= maxResults {
			return fs.SkipAll
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" || name == "__pycache__" || strings.HasPrefix(name, ".venv") {
				return fs.SkipDir
			}
			return nil
		}
		if pattern != "" {
			ok, err := filepath.Match(pattern, d.Name())
			if err != nil {
				return nil // bad pattern: treat as no match
			}
			if !ok {
				return nil
			}
			hits = append(hits, SearchHit{Path: p})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if contentPattern != "" {
		// grep-like content search limited to text files under maxResults hits
		hits = nil
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if len(hits) >= maxResults {
				return fs.SkipAll
			}
			if d.IsDir() {
				name := d.Name()
				if name == ".git" || name == "node_modules" || name == "__pycache__" || strings.HasPrefix(name, ".venv") {
					return fs.SkipDir
				}
				return nil
			}
			info, err := d.Info()
			if err != nil || info.Size() > 5*1024*1024 {
				return nil
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return nil
			}
			for i, line := range strings.Split(string(data), "\n") {
				if strings.Contains(line, contentPattern) {
					hits = append(hits, SearchHit{Path: p, Line: i + 1, Context: truncateString(line, 300)})
					if len(hits) >= maxResults {
						return fs.SkipAll
					}
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return hits, nil
}

// ArtifactInfo describes one artifact file.
type ArtifactInfo struct {
	Path    string    `json:"path"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"mod_time"`
}

// UploadsDir returns the directory for uploaded artifacts.
func (e *Engine) UploadsDir() string { return filepath.Join(e.cfg.ArtifactsDir, "uploads") }

// TaskOutputDir returns the directory where task output snapshots are stored.
func (e *Engine) TaskOutputDir() string { return filepath.Join(e.cfg.DataDir, "task-output") }

// UploadArtifact implements upload_artifact: base64 content -> file in artifacts dir.
func (e *Engine) UploadArtifact(name, contentBase64 string) (ArtifactInfo, error) {
	if name == "" {
		return ArtifactInfo{}, fmt.Errorf("name must not be empty")
	}
	clean := filepath.Clean(name)
	if strings.HasPrefix(clean, "..") || strings.HasPrefix(clean, "/") {
		return ArtifactInfo{}, fmt.Errorf("name must be a relative path under the artifacts directory")
	}
	data, err := base64.StdEncoding.DecodeString(contentBase64)
	if err != nil {
		return ArtifactInfo{}, fmt.Errorf("invalid base64 content: %w", err)
	}
	if int64(len(data)) > e.cfg.MaxArtifactBytes {
		return ArtifactInfo{}, fmt.Errorf("artifact exceeds max size (%d bytes)", e.cfg.MaxArtifactBytes)
	}
	dst := filepath.Join(e.UploadsDir(), clean)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return ArtifactInfo{}, err
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		return ArtifactInfo{}, err
	}
	e.Audit("upload_artifact", map[string]any{"path": dst, "bytes": len(data)})
	return ArtifactInfo{Path: dst, Size: int64(len(data)), ModTime: time.Now()}, nil
}

// DownloadArtifact implements download_artifact: file -> base64 content.
func (e *Engine) DownloadArtifact(path string, artifact bool) (string, int64, error) {
	if path == "" {
		return "", 0, fmt.Errorf("path must not be empty")
	}
	p := expandPath(path, e.cfg.ArtifactsDir)
	info, err := os.Stat(p)
	if err != nil {
		return "", 0, fmt.Errorf("stat %s: %w", p, err)
	}
	if info.Size() > e.cfg.MaxArtifactBytes {
		return "", 0, fmt.Errorf("file too large (%d bytes, max %d)", info.Size(), e.cfg.MaxArtifactBytes)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", 0, err
	}
	e.Audit("download_artifact", map[string]any{"path": p, "bytes": len(data)})
	return base64.StdEncoding.EncodeToString(data), info.Size(), nil
}

// ListArtifacts implements list_artifacts.
func (e *Engine) ListArtifacts() ([]ArtifactInfo, error) {
	var out []ArtifactInfo
	root := e.cfg.ArtifactsDir
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		out = append(out, ArtifactInfo{Path: p, Size: info.Size(), ModTime: info.ModTime()})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, err
}

// expandPath resolves relative paths against the workspace and cleans them.
func expandPath(p, base string) string {
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	return filepath.Clean(p)
}

func truncateString(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

var _ = context.Background
