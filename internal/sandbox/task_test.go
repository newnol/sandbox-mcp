package sandbox

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

// The task/job tests exercise the real process machinery (bash + pipes) and
// run on every platform the CI uses.

func TestExecuteOneShot(t *testing.T) {
	e, _ := newTestEngine(t)
	out, err := e.Execute(ExecInput{Command: "echo one-shot"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Output != "one-shot\n" || out.ExitCode != 0 {
		t.Errorf("got %+v", out)
	}
}

func TestExecuteOneShotExitCodeAndStderr(t *testing.T) {
	e, _ := newTestEngine(t)
	out, err := e.Execute(ExecInput{Command: "echo err-msg >&2; exit 42"})
	if err != nil {
		t.Fatal(err)
	}
	if out.ExitCode != 42 {
		t.Errorf("exit code = %d, want 42", out.ExitCode)
	}
	if !strings.Contains(out.Output, "err-msg") {
		t.Errorf("stderr missing from output: %q", out.Output)
	}
}

func TestExecuteRejectsEmptyAndBlocked(t *testing.T) {
	e, _ := newTestEngine(t)
	if _, err := e.Execute(ExecInput{Command: "   "}); err == nil {
		t.Error("empty command must be rejected")
	}
	e.blocked = compilePatterns(t, `\bshutdown\b`)
	if _, err := e.Execute(ExecInput{Command: "shutdown now"}); err == nil {
		t.Error("blocked command must be rejected")
	}
}

func TestExecuteTimeout(t *testing.T) {
	e, _ := newTestEngine(t)
	out, err := e.Execute(ExecInput{Command: "sleep 5", TimeoutSeconds: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !out.TimedOut {
		t.Errorf("expected timed_out, got %+v", out)
	}
}

func TestBackgroundJobLifecycle(t *testing.T) {
	e, _ := newTestEngine(t)
	out, err := e.Execute(ExecInput{Command: "echo job-started && sleep 0.2 && echo job-done", Background: true})
	if err != nil {
		t.Fatal(err)
	}
	jobID := out.JobID
	if jobID == "" {
		t.Fatal("background job must return a job_id")
	}

	// poll until finished
	deadline := time.Now().Add(10 * time.Second)
	var info TaskInfo
	var output string
	for time.Now().Before(deadline) {
		info, output, err = e.TaskOutput(jobID, 0)
		if err != nil {
			t.Fatal(err)
		}
		if info.Status != StatusRunning {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if info.Status != StatusSucceeded {
		t.Errorf("job status = %q, want succeeded", info.Status)
	}
	if info.ExitCode == nil || *info.ExitCode != 0 {
		t.Errorf("job exit code = %v, want 0", info.ExitCode)
	}
	if !strings.Contains(output, "job-started") || !strings.Contains(output, "job-done") {
		t.Errorf("job output missing lines: %q", output)
	}
}

func TestCancelJob(t *testing.T) {
	e, _ := newTestEngine(t)
	out, err := e.Execute(ExecInput{Command: "sleep 300", Background: true})
	if err != nil {
		t.Fatal(err)
	}
	info, err := e.CancelTask(out.JobID)
	if err != nil {
		t.Fatal(err)
	}
	if info.Status != StatusCancelled {
		t.Errorf("status = %q, want cancelled", info.Status)
	}
	// cancelling twice is a no-op, not an error
	if _, err := e.CancelTask(out.JobID); err != nil {
		t.Errorf("second cancel should be a no-op: %v", err)
	}
}

func TestUnknownTaskErrors(t *testing.T) {
	e, _ := newTestEngine(t)
	if _, _, err := e.TaskOutput("job-doesnotexist", 0); err == nil {
		t.Error("unknown task must error")
	}
	if _, err := e.CancelTask("job-doesnotexist"); err == nil {
		t.Error("unknown task cancel must error")
	}
}

func TestStartProcessAndList(t *testing.T) {
	e, _ := newTestEngine(t)
	info, err := e.StartProcess("echo proc-alive && sleep 300", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if info.Kind != KindProcess || info.Status != StatusRunning {
		t.Fatalf("unexpected %+v", info)
	}
	list := e.ListTasks(KindProcess)
	if len(list) != 1 || list[0].ID != info.ID {
		t.Errorf("ListTasks = %+v", list)
	}
	if _, err := e.CancelTask(info.ID); err != nil {
		t.Fatal(err)
	}
}

func TestBackgroundJobPolicyChecked(t *testing.T) {
	e, _ := newTestEngine(t)
	e.blocked = compilePatterns(t, `\bshutdown\b`)
	if _, err := e.Execute(ExecInput{Command: "shutdown now", Background: true}); err == nil {
		t.Error("blocked background command must be rejected")
	}
	if _, err := e.StartProcess("shutdown now", "", nil); err == nil {
		t.Error("blocked start_process command must be rejected")
	}
}

func compilePatterns(t *testing.T, pats ...string) (out []*regexp.Regexp) {
	t.Helper()
	for _, p := range pats {
		re, err := regexp.Compile(p)
		if err != nil {
			t.Fatalf("pattern %q: %v", p, err)
		}
		out = append(out, re)
	}
	return out
}
