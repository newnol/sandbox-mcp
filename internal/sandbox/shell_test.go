package sandbox

import (
	"strings"
	"testing"
)

// TestSafeNameNoShellMetacharacters is the regression test for the
// install_package shell-injection finding (CWE-78): characters bash would
// interpret even in an unquoted word must never be considered "safe".
func TestSafeNameNoShellMetacharacters(t *testing.T) {
	unsafe := []string{
		"foo>/tmp/pwned", // redirection (the original finding)
		"foo</etc/passwd",
		"a*b",    // glob
		"a=b",    // env assignment
		"a;b",    // command separator
		"a&b",    // background/and
		"a|b",    // pipe
		"a$b",    // expansion
		"a`id`b", // command substitution
		"a!b",    // history/negation
		"a~b",    // home expansion
		"a(b",    // subshell
		"-rf",    // option injection
		"",       // empty
	}
	for _, p := range unsafe {
		if safeName(p) {
			t.Errorf("safeName(%q) must be false — shell metacharacter or empty", p)
		}
	}

	safe := []string{
		"jq", "ripgrep", "python3", "numpy", "org.apache.commons:commons-lang3",
		"lodash@4.17.21", "github.com/spf13/cobra", "pkg-name_v2", "c++",
	}
	for _, p := range safe {
		if !safeName(p) {
			t.Errorf("safeName(%q) should be true — a legitimate package name", p)
		}
	}
}

func TestShellJoinQuotesUnsafeNames(t *testing.T) {
	joined := shellJoin([]string{"jq", "foo>/tmp/x", "it's"})
	// jq unquoted; the redirection name single-quoted; the apostrophe escaped.
	if !strings.Contains(joined, " jq ") && !strings.HasPrefix(joined, "jq") {
		t.Errorf("plain name should pass unquoted: %q", joined)
	}
	if !strings.Contains(joined, `'foo>/tmp/x'`) {
		t.Errorf("metacharacter name must be quoted: %q", joined)
	}
	if !strings.Contains(joined, `'it'\''s'`) {
		t.Errorf("embedded quote must be escaped: %q", joined)
	}
}

// TestShellJoinComposedScriptNoRedirection proves the composed install
// command cannot contain an unquoted redirection from a package name.
func TestShellJoinComposedScriptNoRedirection(t *testing.T) {
	script := "apt-get install " + shellJoin([]string{"foo>/tmp/pwned"})
	// The payload must appear quoted in the script.
	if !strings.Contains(script, `'foo>/tmp/pwned'`) {
		t.Errorf("injection payload must be quoted in %q", script)
	}
}
