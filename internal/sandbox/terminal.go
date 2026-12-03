package sandbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// Session is a persistent interactive bash process attached to a PTY.
// Working directory, environment variables and shell state survive across
// tool calls. Output is buffered while nobody is reading.
type Session struct {
	ID string

	mu        sync.Mutex
	cond      *sync.Cond
	buf       bytes.Buffer
	truncated bool
	ptyFile   *os.File
	cmd       *exec.Cmd
	cwd       string
	lastUsed  time.Time
	pending   string // marker of a call that timed out; skipped on next call
	dead      bool // shell exited; session must be recreated
}

// GetSession returns an existing live session or creates a new one.
func (e *Engine) GetSession(id string) (*Session, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s, ok := e.sessions[id]; ok {
		s.mu.Lock()
		dead := s.dead
		s.mu.Unlock()
		if !dead {
			return s, nil
		}
		// The shell exited (e.g. via `exit`): replace it with a fresh one.
		s.Close()
		delete(e.sessions, id)
	}
	if id == "" {
		return nil, fmt.Errorf("session_id must not be empty")
	}
	if len(id) > 128 {
		return nil, fmt.Errorf("session_id too long")
	}
	s := &Session{
		ID:      id,
		cwd:     e.cfg.WorkspaceDir,
		lastUsed: time.Now(),
	}
	s.cond = sync.NewCond(&s.mu)

	cmd := exec.Command("bash", "--noprofile", "--norc")
	cmd.Dir = e.cfg.WorkspaceDir
	cmd.Env = append(os.Environ(),
		"TERM=xterm-256color",
		"PS1=",
		"PROMPT_COMMAND=",
		"HISTFILE=/dev/null",
	)
	// Setsid alone: the child becomes a session/process-group leader.
	// (Setsid+Setpgid together is rejected by some container seccomp profiles.)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	f, err := pty.Start(cmd)
	if err != nil {
		return nil, fmt.Errorf("start session shell: %w", err)
	}
	s.ptyFile = f
	s.cmd = cmd
	e.sessions[id] = s
	go s.readLoop()

	// Initialize the terminal: no echo, no CR/LF translation, no bracketed
	// paste. Then drain everything up to the init marker so the first real
	// command starts with a clean buffer. The hex part of the marker is quoted
	// in the command text so the pre-stty ECHO of the command line can never
	// match the marker that appears in the real output.
	initHex := hex.EncodeToString(mustRandomHex())
	initMarker := "__MCP_INIT_" + initHex
	init := fmt.Sprintf("stty -echo -onlcr; bind 'set enable-bracketed-paste off' 2>/dev/null; echo __MCP_INIT_\"%s\"\n", initHex)
	if err := s.send([]byte(init)); err != nil {
		return nil, fmt.Errorf("init session shell: %w", err)
	}
	ctxInit, cancelInit := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelInit()
	_, _ = s.waitMarker(ctxInit, initMarker, 1024*1024)

	e.logger.Info("session started", "session_id", id)
	return s, nil
}

// mustRandomHex returns 8 random bytes hex-encoded (panics only on RNG failure).
func mustRandomHex() []byte {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

// readLoop continuously drains the PTY into the session buffer.
func (s *Session) readLoop() {
	tmp := make([]byte, 16*1024)
	for {
		n, err := s.ptyFile.Read(tmp)
		if n > 0 {
			s.mu.Lock()
			if s.buf.Len() > 2*1024*1024 { // hard cap: keep the tail
				s.buf.Next(s.buf.Len() - 1024*1024)
				s.truncated = true
			}
			s.buf.Write(tmp[:n])
			s.cond.Broadcast()
			s.mu.Unlock()
		}
		if err != nil {
			s.mu.Lock()
			s.dead = true
			s.cond.Broadcast()
			s.mu.Unlock()
			return
		}
	}
}

func (s *Session) alive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.dead
}

// send writes raw bytes (commands or control sequences) to the PTY.
func (s *Session) send(b []byte) error {
	if !s.alive() {
		return fmt.Errorf("session shell has exited")
	}
	_, err := s.ptyFile.Write(b)
	return err
}

// waitMarker blocks until the marker appears in the buffer, the buffer
// overflows, or the context deadline passes. It returns the output preceding
// the marker and the full marker line (which encodes exit code and cwd).
func (s *Session) waitMarker(ctx context.Context, marker string, maxBuf int64) (out []byte, markerLine string) {
	deadline, hasDeadline := ctx.Deadline()
	for {
		s.mu.Lock()
		if i := bytes.Index(s.buf.Bytes(), []byte(marker)); i >= 0 {
			rest := s.buf.Bytes()[i:]
			nl := bytes.IndexByte(rest, '\n')
			var line []byte
			if nl >= 0 {
				line = rest[:nl]
			} else {
				line = rest
			}
			out = append([]byte(nil), s.buf.Bytes()[:i]...)
			s.buf.Next(i + len(line) + 1)
			trunc := s.truncated
			s.truncated = false
			s.mu.Unlock()
			if trunc {
				out = append([]byte("[earlier output truncated]\n"), out...)
			}
			return out, string(line)
		}
		if int64(s.buf.Len()) >= maxBuf {
			out = append([]byte(nil), s.buf.Bytes()...)
			s.buf.Reset()
			s.truncated = false
			s.mu.Unlock()
			return out, ""
		}
		if s.dead {
			// Shell exited without printing the marker (e.g. `exit`): flush
			// whatever output is left.
			out = append([]byte(nil), s.buf.Bytes()...)
			s.buf.Reset()
			s.truncated = false
			s.mu.Unlock()
			return out, ""
		}
		s.mu.Unlock()

		if hasDeadline {
			if !time.Now().Before(deadline) {
				s.mu.Lock()
				out = append([]byte(nil), s.buf.Bytes()...)
				s.truncated = false
				s.mu.Unlock()
				return out, ""
			}
			select {
			case <-ctx.Done():
				s.mu.Lock()
				out = append([]byte(nil), s.buf.Bytes()...)
				s.truncated = false
				s.mu.Unlock()
				return out, ""
			case <-time.After(50 * time.Millisecond):
			}
		} else {
			s.mu.Lock()
			s.cond.Wait()
		}
	}
}

// ExecResult is the outcome of a synchronous command execution.
type ExecResult struct {
	Output    string `json:"output"`
	ExitCode  int    `json:"exit_code"`
	TimedOut  bool   `json:"timed_out"`
	DurationMs int64 `json:"duration_ms"`
	Cwd       string `json:"cwd"`
	Truncated bool   `json:"truncated"`
}

// ExecInSession runs a command inside a persistent session and waits for it.
func (e *Engine) ExecInSession(s *Session, command string, timeout time.Duration) (*ExecResult, error) {
	// Self-heal: if this session's shell died (e.g. a previous call ran
	// `exit`), GetSession replaces it with a fresh one under the same id.
	s.mu.Lock()
	dead := s.dead
	s.mu.Unlock()
	if dead {
		ns, err := e.GetSession(s.ID)
		if err != nil {
			return nil, err
		}
		s = ns
	}

	markerHex := make([]byte, 8)
	if _, err := rand.Read(markerHex); err != nil {
		return nil, err
	}
	marker := "__MCP_DONE_" + hex.EncodeToString(markerHex)
	script := fmt.Sprintf("%s; __rc=$?; printf '%s_rc=%%d_cwd=%%s\\n' \"$__rc\" \"$PWD\"\n", command, marker)

	s.mu.Lock()
	s.lastUsed = time.Now()
	// If a previous call timed out, swallow output up to its marker so stale
	// output does not pollute the next result.
	if s.pending != "" {
		if i := bytes.Index(s.buf.Bytes(), []byte(s.pending)); i >= 0 {
			rest := s.buf.Bytes()[i:]
			if nl := bytes.IndexByte(rest, '\n'); nl >= 0 {
				s.buf.Next(i + nl + 1)
			}
		}
	}
	s.pending = marker
	s.mu.Unlock()

	if err := s.send([]byte(script)); err != nil {
		return nil, fmt.Errorf("send to session %s: %w", s.ID, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	start := time.Now()
	out, markerLine := s.waitMarker(ctx, marker, e.cfg.MaxSessionBufferBytes)

	res := &ExecResult{DurationMs: time.Since(start).Milliseconds(), Cwd: s.cwd}
	out = stripANSI(out)
	if b, trunc := truncateBytes(out, e.cfg.MaxOutputBytes); trunc {
		res.Output = string(b)
		res.Truncated = true
	} else {
		res.Output = string(out)
	}
	if markerLine == "" {
		s.mu.Lock()
		wasDead := s.dead
		s.mu.Unlock()
		if wasDead {
			// The shell exited (e.g. user ran `exit`) before printing the
			// marker; the next call will recreate the session.
			res.Output += "\n[shell exited; session will be recreated on next use]"
		} else {
			res.TimedOut = true
		}
		res.ExitCode = -1
	} else {
		res.ExitCode, res.Cwd = parseMarkerLine(markerLine)
		s.mu.Lock()
		s.cwd = res.Cwd
		s.pending = ""
		s.lastUsed = time.Now()
		s.mu.Unlock()
	}
	return res, nil
}

// ansiRe matches terminal escape sequences (CSI), which the marker protocol
// does not need and which only confuse output parsing.
var ansiRe = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")

// stripANSI removes terminal escape sequences from sandbox output.
func stripANSI(b []byte) []byte {
	if !bytes.Contains(b, []byte{0x1b}) {
		return b
	}
	return ansiRe.ReplaceAll(b, nil)
}

// parseMarkerLine extracts "rc=<n>_cwd=<path>" from a marker line.
func parseMarkerLine(line string) (int, string) {
	// line looks like: __MCP_DONE_<hex>_rc=0_cwd=/workspace
	i := strings.Index(line, "_rc=")
	if i < 0 {
		return 0, ""
	}
	rest := line[i+len("_rc="):]
	j := strings.Index(rest, "_cwd=")
	if j < 0 {
		if rc, err := strconv.Atoi(rest); err == nil {
			return rc, ""
		}
		return 0, ""
	}
	rc, err := strconv.Atoi(rest[:j])
	if err != nil {
		rc = 0
	}
	return rc, rest[j+len("_cwd="):]
}

// Interrupt sends SIGINT (Ctrl-C) to the session's current foreground command.
func (s *Session) Interrupt() error { return s.send([]byte{0x03}) }

// Close terminates the session shell.
func (s *Session) Close() {
	_ = s.ptyFile.Close()
	if s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
}

// CloseSession removes and terminates a session by id.
func (e *Engine) CloseSession(id string) bool {
	e.mu.Lock()
	s, ok := e.sessions[id]
	if ok {
		delete(e.sessions, id)
	}
	e.mu.Unlock()
	if ok {
		s.Close()
	}
	return ok
}

// SessionInfo describes a session for status reporting.
type SessionInfo struct {
	ID          string    `json:"id"`
	Alive       bool      `json:"alive"`
	Cwd         string    `json:"cwd"`
	LastUsed    time.Time `json:"last_used"`
	BufferBytes int       `json:"buffer_bytes"`
}

// ListSessions returns info about all known sessions.
func (e *Engine) ListSessions() []SessionInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]SessionInfo, 0, len(e.sessions))
	for _, s := range e.sessions {
		s.mu.Lock()
		out = append(out, SessionInfo{
			ID:          s.ID,
			Alive:       !s.dead,
			Cwd:         s.cwd,
			LastUsed:    s.lastUsed,
			BufferBytes: s.buf.Len(),
		})
		s.mu.Unlock()
	}
	return out
}

// sessionReaper closes sessions idle beyond the TTL.
func (e *Engine) sessionReaper() {
	t := time.NewTicker(time.Minute)
	for range t.C {
		cutoff := time.Now().Add(-e.cfg.SessionIdleTTL)
		e.mu.Lock()
		var stale []*Session
		for id, s := range e.sessions {
			s.mu.Lock()
			idle := s.lastUsed.Before(cutoff)
			s.mu.Unlock()
			if idle {
				stale = append(stale, s)
				delete(e.sessions, id)
			}
		}
		e.mu.Unlock()
		for _, s := range stale {
			e.logger.Info("session reaped (idle)", "session_id", s.ID)
			s.Close()
		}
	}
}

// execOneShot runs a command in a fresh bash without a persistent session.
func (e *Engine) execOneShot(ctx context.Context, command, cwd string, env []string) (*ExecResult, error) {
	cmd := exec.CommandContext(ctx, "bash", "-c", command)
	if cwd == "" {
		cwd = e.cfg.WorkspaceDir
	}
	cmd.Dir = cwd
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	start := time.Now()
	runErr := cmd.Run()

	res := &ExecResult{DurationMs: time.Since(start).Milliseconds(), Cwd: cwd}
	res.Output = out.String()
	if errb.Len() > 0 {
		if res.Output != "" && !strings.HasSuffix(res.Output, "\n") {
			res.Output += "\n"
		}
		res.Output += errb.String()
	}
	res.ExitCode = 0
	if runErr != nil {
		if ee, ok := runErr.(*exec.ExitError); ok {
			res.ExitCode = ee.ExitCode()
		} else {
			res.ExitCode = -1
		}
	}
	if ctx.Err() == context.DeadlineExceeded {
		res.TimedOut = true
		res.ExitCode = -1
	}
	if b, trunc := truncateBytes([]byte(res.Output), e.cfg.MaxOutputBytes); trunc {
		res.Output = string(b)
		res.Truncated = true
	}
	return res, nil
}

// randomID returns a short hex id with the given prefix.
func randomID(prefix string) string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return prefix + time.Now().Format("150405")
	}
	return prefix + hex.EncodeToString(b)
}
