//go:build linux

package sandbox

import (
	"strings"
	"testing"
	"time"
)

// The PTY session machinery requires setsid, which macOS test sandboxes and
// capability-dropped containers may forbid; on CI (ubuntu) it runs for real.

func TestSessionStatePersists(t *testing.T) {
	e, _ := newTestEngine(t)

	s, err := e.GetSession("it-session")
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	res, err := e.ExecInSession(s, "cd /tmp && export ITVAR=persisted && pwd", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 || res.Cwd != "/tmp" {
		t.Fatalf("first exec: %+v", res)
	}

	// second call: cwd and env must survive
	res, err = e.ExecInSession(s, "pwd && echo $ITVAR", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Output, "/tmp") || !strings.Contains(res.Output, "persisted") {
		t.Errorf("session state lost, output=%q cwd=%q", res.Output, res.Cwd)
	}
}

func TestSessionExitCodeAndRecreate(t *testing.T) {
	e, _ := newTestEngine(t)

	s, _ := e.GetSession("die-session")
	res, err := e.ExecInSession(s, "exit 7", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	// the shell exits before printing the marker; the result notes it
	if !strings.Contains(res.Output, "shell exited") {
		t.Errorf("expected shell-exited note, got %+v", res)
	}

	// the next call transparently recreates the session
	res, err = e.ExecInSession(s, "echo reborn && pwd", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != "reborn\n/workspace\n" && res.ExitCode != 0 {
		t.Errorf("recreated session: %+v", res)
	}
	if res.Cwd != e.Config().WorkspaceDir {
		t.Errorf("recreated session cwd = %q, want workspace", res.Cwd)
	}
}

func TestSessionOutputCleanOfEchoAndANSI(t *testing.T) {
	e, _ := newTestEngine(t)
	s, _ := e.GetSession("clean-session")
	res, err := e.ExecInSession(s, "echo clean-output", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != "clean-output\n" {
		t.Errorf("output must be exactly the command output, no echo/ANSI: %q", res.Output)
	}
}

func TestSessionPolicyBypassViaSessionBlocked(t *testing.T) {
	e, _ := newTestEngine(t)
	e.blocked = compilePatterns(t, `\bshutdown\b`)
	if _, err := e.Execute(ExecInput{Command: "shutdown now", SessionID: "pol"}); err == nil {
		t.Error("session commands must go through the policy gate too")
	}
}
