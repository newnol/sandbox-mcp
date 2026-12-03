package sandbox

import (
	"testing"
	"time"
)

func TestParseMarkerLine(t *testing.T) {
	tests := []struct {
		line string
		rc   int
		cwd  string
	}{
		{"__MCP_DONE_abc123_rc=0_cwd=/workspace", 0, "/workspace"},
		{"__MCP_DONE_abc123_rc=7_cwd=/workspace/proj/src", 7, "/workspace/proj/src"},
		{"__MCP_DONE_abc123_rc=127_cwd=/dir with space", 127, "/dir with space"},
		{"__MCP_DONE_abc123_rc=0", 0, ""},           // cwd missing
		{"__MCP_DONE_abc123_cwd=/x", 0, ""},          // rc missing
		{"no marker at all", 0, ""},                  // nothing parseable
		{"__MCP_DONE_abc123_rc=notanumber_cwd=/x", 0, "/x"},
	}
	for _, tt := range tests {
		rc, cwd := parseMarkerLine(tt.line)
		if rc != tt.rc || cwd != tt.cwd {
			t.Errorf("parseMarkerLine(%q) = (%d, %q), want (%d, %q)", tt.line, rc, cwd, tt.rc, tt.cwd)
		}
	}
}

func TestStripANSI(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"plain text\n", "plain text\n"},
		{"\x1b[?2004hecho hi\x1b[?2004l\n", "echo hi\n"},
		{"\x1b[31mred\x1b[0m and \x1b[2Kclear", "red and clear"},
		{"\x1b[1;32m✔ ok\x1b[0m\n", "✔ ok\n"},
		{"no esc \x1b other", "no esc \x1b other"}, // ESC not part of CSI: kept
	}
	for _, tt := range tests {
		got := string(stripANSI([]byte(tt.in)))
		if got != tt.want {
			t.Errorf("stripANSI(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestTruncateBytes(t *testing.T) {
	b := []byte("0123456789")
	if got, trunc := truncateBytes(b, 20); string(got) != "0123456789" || trunc {
		t.Error("short input must not be truncated")
	}
	if got, trunc := truncateBytes(b, 4); string(got) != "6789" || !trunc {
		t.Errorf("truncateBytes keeps the tail, got %q trunc=%v", got, trunc)
	}
}

func TestRandomIDFormat(t *testing.T) {
	id := randomID("job-")
	if len(id) != len("job-")+12 { // 6 bytes hex = 12 chars
		t.Errorf("randomID length = %d, want %d", len(id), len("job-")+12)
	}
	if id2 := randomID("job-"); id == id2 {
		t.Error("randomID must not repeat")
	}
}

var _ = time.Second
