package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// maxFinishedTasks caps how many finished job records (with their tail
// buffers) are kept around for later get_command_output calls.
const maxFinishedTasks = 200

// TaskKind distinguishes async jobs from long-running managed processes.
type TaskKind string

const (
	KindJob     TaskKind = "job"
	KindProcess TaskKind = "process"
)

// TaskStatus is the lifecycle status of a job or process.
type TaskStatus string

const (
	StatusRunning   TaskStatus = "running"
	StatusSucceeded TaskStatus = "succeeded"
	StatusFailed    TaskStatus = "failed"
	StatusCancelled TaskStatus = "cancelled"
	StatusTimeout   TaskStatus = "timeout"
)

// Task is a tracked background execution (job or long-running process).
type Task struct {
	ID       string
	Kind     TaskKind
	Command  string
	Cwd      string
	Status   TaskStatus
	ExitCode *int
	Started  time.Time
	Ended    *time.Time
	Timeout  time.Duration

	mu        sync.Mutex
	out       []byte // tail buffer
	truncated bool
	cmd       *exec.Cmd
	cancel    context.CancelFunc
}

// TaskInfo is the serializable view of a task.
type TaskInfo struct {
	ID        string     `json:"id"`
	Kind      TaskKind   `json:"kind"`
	Command   string     `json:"command"`
	Status    TaskStatus `json:"status"`
	ExitCode  *int       `json:"exit_code,omitempty"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	DurationMs int64     `json:"duration_ms"`
	Truncated bool       `json:"output_truncated"`
	OutputLen int        `json:"output_bytes"`
}

func (t *Task) info() TaskInfo {
	t.mu.Lock()
	defer t.mu.Unlock()
	ti := TaskInfo{
		ID:         t.ID,
		Kind:       t.Kind,
		Command:    t.Command,
		Status:     t.Status,
		ExitCode:   t.ExitCode,
		StartedAt:  t.Started,
		EndedAt:    t.Ended,
		Truncated:  t.truncated,
		OutputLen:  len(t.out),
	}
	if t.Ended != nil {
		ti.DurationMs = t.Ended.Sub(t.Started).Milliseconds()
	} else {
		ti.DurationMs = time.Since(t.Started).Milliseconds()
	}
	return ti
}

// appendOutput appends to the tail buffer with a hard cap.
func (t *Task) appendOutput(b []byte) {
	const cap = 2 * 1024 * 1024
	t.mu.Lock()
	defer t.mu.Unlock()
	t.out = append(t.out, b...)
	if len(t.out) > cap {
		t.out = t.out[len(t.out)-cap:]
		t.truncated = true
	}
}

func (t *Task) output(tailBytes int64) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := t.out
	if tailBytes > 0 && int64(len(out)) > tailBytes {
		out = out[int64(len(out))-tailBytes:]
	}
	return string(out), t.truncated
}

// ExecInput is the input of the execute_command tool.
type ExecInput struct {
	Command        string   `json:"command"`
	SessionID      string   `json:"session_id,omitempty"`
	Cwd            string   `json:"cwd,omitempty"`
	Env            []string `json:"env,omitempty"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty"`
	Background     bool     `json:"background,omitempty"`
}

// ExecOutput is the result of the execute_command tool.
type ExecOutput struct {
	JobID      string `json:"job_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	Output     string `json:"output,omitempty"`
	ExitCode   int    `json:"exit_code,omitempty"`
	TimedOut   bool   `json:"timed_out,omitempty"`
	DurationMs int64  `json:"duration_ms,omitempty"`
	Cwd        string `json:"cwd,omitempty"`
	Truncated   bool   `json:"truncated,omitempty"`
}

// Execute implements the execute_command tool: synchronous (session or
// one-shot) or background job execution.
func (e *Engine) Execute(in ExecInput) (*ExecOutput, error) {
	if strings.TrimSpace(in.Command) == "" {
		return nil, fmt.Errorf("command must not be empty")
	}
	if err := e.CheckPolicy(in.Command); err != nil {
		return nil, err
	}
	timeout := e.cfg.DefaultTimeout
	if in.TimeoutSeconds > 0 {
		timeout = time.Duration(in.TimeoutSeconds) * time.Second
		if timeout > e.cfg.MaxTimeout {
			timeout = e.cfg.MaxTimeout
		}
	}

	if in.Background {
		task, err := e.startTask(KindJob, in.Command, in.Cwd, in.Env, timeout)
		if err != nil {
			return nil, err
		}
		e.Audit("execute_command", map[string]any{"background": true, "job_id": task.ID, "command": in.Command})
		return &ExecOutput{JobID: task.ID}, nil
	}

	if in.SessionID != "" {
		s, err := e.GetSession(in.SessionID)
		if err != nil {
			return nil, err
		}
		res, err := e.ExecInSession(s, in.Command, timeout)
		if err != nil {
			return nil, err
		}
		e.Audit("execute_command", map[string]any{"session_id": s.ID, "command": in.Command, "exit_code": res.ExitCode})
		return &ExecOutput{
			SessionID:  s.ID,
			Output:     res.Output,
			ExitCode:   res.ExitCode,
			TimedOut:   res.TimedOut,
			DurationMs: res.DurationMs,
			Cwd:        res.Cwd,
			Truncated:  res.Truncated,
		}, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	res, err := e.execOneShot(ctx, in.Command, in.Cwd, in.Env)
	if err != nil {
		return nil, err
	}
	e.Audit("execute_command", map[string]any{"command": in.Command, "exit_code": res.ExitCode})
	return &ExecOutput{
		Output:     res.Output,
		ExitCode:   res.ExitCode,
		TimedOut:   res.TimedOut,
		DurationMs: res.DurationMs,
		Cwd:        res.Cwd,
		Truncated:  res.Truncated,
	}, nil
}

// startTask launches a background job or long-running process.
func (e *Engine) startTask(kind TaskKind, command, cwd string, env []string, timeout time.Duration) (*Task, error) {
	if cwd == "" {
		cwd = e.cfg.WorkspaceDir
	}
	ctx := context.Background()
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	prefix := "job-"
	if kind == KindProcess {
		prefix = "proc-"
	}
	id := randomID(prefix)

	cmd := exec.CommandContext(ctx, "bash", "-c", command)
	cmd.Dir = cwd
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	t := &Task{
		ID:      id,
		Kind:    kind,
		Command: command,
		Cwd:     cwd,
		Status:  StatusRunning,
		Started: time.Now(),
		Timeout: timeout,
		cmd:     cmd,
		cancel:  cancel,
	}
	pipeOut, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	cmd.Stderr = cmd.Stdout // merge stderr into the same stream

	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start %s: %w", command, err)
	}
	e.mu.Lock()
	e.tasks[id] = t
	// Prune old finished tasks so the map and their output buffers do not
	// grow without bound over the server's lifetime.
	if len(e.tasks) > maxFinishedTasks {
		oldest := time.Now()
		var oldestID string
		for tid, tt := range e.tasks {
			if tt.Kind == KindJob && tt.Status != StatusRunning {
				tt.mu.Lock()
				ended := tt.Ended
				tt.mu.Unlock()
				if ended != nil && ended.Before(oldest) {
					oldest = *ended
					oldestID = tid
				}
			}
		}
		if oldestID != "" {
			delete(e.tasks, oldestID)
		}
	}
	e.mu.Unlock()

	// Drain the pipe fully BEFORE calling Wait (the exec package documents
	// that Wait must not be called before all reads complete), then finalize
	// the status — so a finished task never exposes incomplete output.
	go func() {
		buf := make([]byte, 16*1024)
		for {
			n, rerr := pipeOut.Read(buf)
			if n > 0 {
				t.appendOutput(buf[:n])
			}
			if rerr != nil {
				break
			}
		}
		waitErr := cmd.Wait()
		cancel()
		t.mu.Lock()
		now := time.Now()
		t.Ended = &now
		switch {
		case t.Status == StatusCancelled:
			// already recorded by CancelTask
		case ctx.Err() == context.DeadlineExceeded:
			t.Status = StatusTimeout
		case waitErr != nil:
			t.Status = StatusFailed
		default:
			t.Status = StatusSucceeded
		}
		if cmd.ProcessState != nil {
			code := cmd.ProcessState.ExitCode()
			t.ExitCode = &code
		}
		t.mu.Unlock()
		e.logger.Info("task finished", "id", id, "kind", kind, "status", t.Status)
	}()

	verb := "start_process"
	if kind == KindJob {
		verb = "execute_background"
	}
	e.Audit(verb, map[string]any{"id": id, "command": command})
	return t, nil
}

// StartProcess starts a long-running managed process (no timeout).
func (e *Engine) StartProcess(command, cwd string, env []string) (TaskInfo, error) {
	if strings.TrimSpace(command) == "" {
		return TaskInfo{}, fmt.Errorf("command must not be empty")
	}
	if err := e.CheckPolicy(command); err != nil {
		return TaskInfo{}, err
	}
	t, err := e.startTask(KindProcess, command, cwd, env, 0)
	if err != nil {
		return TaskInfo{}, err
	}
	return t.info(), nil
}

// TaskOutput returns status and output (tail) of a job or process.
func (e *Engine) TaskOutput(id string, tailBytes int64) (TaskInfo, string, error) {
	t, ok := e.task(id)
	if !ok {
		return TaskInfo{}, "", fmt.Errorf("unknown task id %q", id)
	}
	out, trunc := t.output(tailBytes)
	ti := t.info()
	ti.Truncated = ti.Truncated || trunc
	return ti, out, nil
}

func (e *Engine) task(id string) (*Task, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	t, ok := e.tasks[id]
	return t, ok
}

// CancelTask stops a running job or process (SIGKILL to its process group).
func (e *Engine) CancelTask(id string) (TaskInfo, error) {
	t, ok := e.task(id)
	if !ok {
		return TaskInfo{}, fmt.Errorf("unknown task id %q", id)
	}
	t.mu.Lock()
	if t.Status != StatusRunning {
		t.mu.Unlock()
		return t.info(), nil
	}
	// Cancel and kill the process group while holding the task lock, so a
	// concurrently finishing Wait goroutine cannot leave a stale pid that a
	// recycled process might own.
	t.cancel() // SIGKILL via exec.CommandContext on ctx cancel
	if t.cmd.Process != nil && t.cmd.Process.Pid > 0 {
		_ = syscall.Kill(-t.cmd.Process.Pid, syscall.SIGKILL)
	}
	t.Status = StatusCancelled
	t.mu.Unlock()
	e.Audit("cancel_task", map[string]any{"id": id})
	return t.info(), nil
}

// ListTasks returns task infos, optionally filtered by kind.
func (e *Engine) ListTasks(kind TaskKind) []TaskInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]TaskInfo, 0, len(e.tasks))
	for _, t := range e.tasks {
		if kind == "" || t.Kind == kind {
			out = append(out, t.info())
		}
	}
	return out
}

// InterruptSession sends Ctrl-C to a persistent session (cancels the running command).
func (e *Engine) InterruptSession(id string) error {
	e.mu.Lock()
	s, ok := e.sessions[id]
	e.mu.Unlock()
	if !ok {
		return fmt.Errorf("unknown session %q", id)
	}
	e.Audit("interrupt_session", map[string]any{"session_id": id})
	return s.Interrupt()
}
