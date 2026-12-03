package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteFileInWorkspaceRelative(t *testing.T) {
	e, cfg := newTestEngine(t)
	n, err := e.WriteFileIn("sub/dir/file.txt", "hello", false)
	if err != nil || n != 5 {
		t.Fatalf("WriteFileIn: %v, n=%d", err, n)
	}
	data, _ := os.ReadFile(filepath.Join(cfg.WorkspaceDir, "sub/dir/file.txt"))
	if string(data) != "hello" {
		t.Errorf("file content = %q", data)
	}

	// append mode
	if _, err := e.WriteFileIn("sub/dir/file.txt", " world", true); err != nil {
		t.Fatal(err)
	}
	content, trunc, err := e.ReadFileIn("sub/dir/file.txt", 0, 0)
	if err != nil || content != "hello world" || trunc {
		t.Fatalf("read after append: %q trunc=%v err=%v", content, trunc, err)
	}
}

func TestWriteFileInDenyPrefixes(t *testing.T) {
	e, _ := newTestEngine(t)
	for _, p := range []string{"/proc/x", "/sys/y", "/dev/z", "/proc", "/sys", "/dev"} {
		if _, err := e.WriteFileIn(p, "x", false); err == nil {
			t.Errorf("WriteFileIn(%q) must be denied", p)
		}
	}
	// A normal workspace write still works.
	if _, err := e.WriteFileIn("ok.txt", "x", false); err != nil {
		t.Errorf("workspace write should pass: %v", err)
	}
}

func TestReadFileInOffsetLimit(t *testing.T) {
	e, _ := newTestEngine(t)
	if _, err := e.WriteFileIn("data.bin", "0123456789", false); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		offset, limit int64
		want          string
	}{
		{0, 0, "0123456789"},
		{4, 0, "456789"},
		{0, 3, "012"},
		{2, 4, "2345"},
		{100, 0, ""}, // offset past EOF
	}
	for _, c := range cases {
		got, _, err := e.ReadFileIn("data.bin", c.offset, c.limit)
		if err != nil || got != c.want {
			t.Errorf("ReadFileIn(offset=%d,limit=%d) = %q, err=%v; want %q", c.offset, c.limit, got, err, c.want)
		}
	}
}

func TestReadFileInTruncationKeepsTail(t *testing.T) {
	e, _ := newTestEngine(t)
	e.cfg.MaxOutputBytes = 4
	if _, err := e.WriteFileIn("big.txt", "0123456789", false); err != nil {
		t.Fatal(err)
	}
	got, trunc, err := e.ReadFileIn("big.txt", 0, 0)
	if err != nil || got != "6789" || !trunc {
		t.Errorf("want tail 6789 truncated=true, got %q trunc=%v err=%v", got, trunc, err)
	}
}

func TestListDir(t *testing.T) {
	e, _ := newTestEngine(t)
	_, _ = e.WriteFileIn("a.txt", "x", false)
	_, _ = e.WriteFileIn("nested/b.txt", "x", false)
	entries, err := e.ListDir("")
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, en := range entries {
		names[en.Name] = true
		if en.Name == "a.txt" && en.Type != "file" {
			t.Errorf("a.txt type = %q, want file", en.Type)
		}
		if en.Name == "nested" && en.Type != "dir" {
			t.Errorf("nested type = %q, want dir", en.Type)
		}
	}
	if !names["a.txt"] || !names["nested"] {
		t.Errorf("missing entries: %v", names)
	}
}

func TestSearchFiles(t *testing.T) {
	e, _ := newTestEngine(t)
	_, _ = e.WriteFileIn("a/main.go", "func main() {}", false)
	_, _ = e.WriteFileIn("a/util.go", "TODO fix", false)
	_, _ = e.WriteFileIn("b/notes.txt", "nothing", false)

	// glob
	hits, err := e.SearchFiles("", "*.go", "", 0)
	if err != nil || len(hits) != 2 {
		t.Errorf("glob *.go: %d hits, err=%v; want 2", len(hits), err)
	}

	// content
	hits, err = e.SearchFiles("", "", "TODO", 0)
	if err != nil || len(hits) != 1 || hits[0].Line != 1 {
		t.Errorf("content TODO: %+v, err=%v; want 1 hit at line 1", hits, err)
	}

	// needs at least one pattern
	if _, err := e.SearchFiles("", "", "", 0); err == nil {
		t.Error("empty patterns must error")
	}

	// maxResults cap
	hits, _ = e.SearchFiles("", "*", "", 1)
	if len(hits) > 1 {
		t.Errorf("maxResults=1 but got %d hits", len(hits))
	}
}

func TestUploadArtifactTraversalBlocked(t *testing.T) {
	e, _ := newTestEngine(t)
	bad := []string{"../escape.txt", "../../etc/passwd", "/etc/abs.txt", "a/../../escape"}
	for _, name := range bad {
		if _, err := e.UploadArtifact(name, "aGk="); err == nil {
			t.Errorf("UploadArtifact(%q) must be rejected", name)
		}
	}
	// a clean nested name works
	info, err := e.UploadArtifact("nested/report.md", "aGk=")
	if err != nil {
		t.Fatalf("valid upload: %v", err)
	}
	if !strings.HasPrefix(info.Path, e.UploadsDir()) {
		t.Errorf("artifact path %q must be under uploads dir", info.Path)
	}
}

func TestUploadArtifactRejectsInvalidBase64(t *testing.T) {
	e, _ := newTestEngine(t)
	if _, err := e.UploadArtifact("x.bin", "!!!not-base64!!!"); err == nil {
		t.Error("invalid base64 must be rejected")
	}
}

func TestArtifactRoundtrip(t *testing.T) {
	e, _ := newTestEngine(t)
	payload := "hello artifact roundtrip"
	_, err := e.UploadArtifact("out.bin", base64Encode(payload))
	if err != nil {
		t.Fatal(err)
	}
	b64, size, err := e.DownloadArtifact("uploads/out.bin", true)
	if err != nil || size != int64(len(payload)) {
		t.Fatalf("download: err=%v size=%d", err, size)
	}
	if base64Decode(t, b64) != payload {
		t.Error("roundtrip mismatch")
	}
	list, err := e.ListArtifacts()
	if err != nil || len(list) != 1 {
		t.Errorf("ListArtifacts: %d items, err=%v; want 1", len(list), err)
	}
}

func TestDownloadArtifactSizeCap(t *testing.T) {
	e, _ := newTestEngine(t)
	e.cfg.MaxArtifactBytes = 4
	_, err := e.UploadArtifact("big.bin", base64Encode("0123456789"))
	if err == nil {
		t.Fatal("upload above cap must fail")
	}
	// direct write to artifacts dir bypassing upload cap, then download cap
	if err := os.WriteFile(filepath.Join(e.cfg.ArtifactsDir, "big2.bin"), []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.DownloadArtifact("big2.bin", true); err == nil {
		t.Error("download above cap must fail")
	}
}
