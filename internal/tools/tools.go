// Package tools registers all Sandbox MCP tools on the MCP server.
package tools

import (
	"context"
	"fmt"

	"github.com/boxplane/sandbox-mcp/internal/sandbox"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Register adds every sandbox tool to the MCP server.
func Register(s *mcp.Server, e *sandbox.Engine) {
	registerTerminal(s, e)
	registerFilesystem(s, e)
	registerProcess(s, e)
	registerPackage(s, e)
	registerArtifact(s, e)
	registerSystem(s, e)
}

// ---------- Terminal ----------

type execIn struct {
	Command        string   `json:"command" jsonschema:"command to execute in bash"`
	SessionID      string   `json:"session_id,omitempty" jsonschema:"optional persistent terminal session id; reuse to keep cwd/env across calls"`
	Cwd            string   `json:"cwd,omitempty" jsonschema:"working directory for one-shot (non-session) execution"`
	Env            []string `json:"env,omitempty" jsonschema:"extra environment variables KEY=VALUE for one-shot execution"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty" jsonschema:"timeout in seconds; defaults to server default, capped at server max"`
	Background     bool     `json:"background,omitempty" jsonschema:"run as a background job and return immediately with a job_id"`
}

func registerTerminal(s *mcp.Server, e *sandbox.Engine) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "execute_command",
		Description: "Execute a bash command in the sandbox. Default mode: fresh one-shot shell. Pass session_id for a persistent terminal whose cwd/env survive across calls. For long commands (builds, installs, tests), set background=true to return a job_id without waiting; use get_command_output with task_id set to job_id. Background mode uses a fresh shell, so pass cwd and env directly. Default working directory: /workspace.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in execIn) (*mcp.CallToolResult, *sandbox.ExecOutput, error) {
		out, err := e.Execute(sandbox.ExecInput{
			Command: in.Command, SessionID: in.SessionID, Cwd: in.Cwd,
			Env: in.Env, TimeoutSeconds: in.TimeoutSeconds, Background: in.Background,
		})
		if err != nil {
			return nil, nil, err
		}
		return nil, out, nil
	})

	type taskOutIn struct {
		TaskID    string `json:"task_id" jsonschema:"job or process id returned by execute_command (background) or start_process"`
		TailBytes int64  `json:"tail_bytes,omitempty" jsonschema:"return only the last N bytes of output"`
	}
	type taskOutOut struct {
		Status     string `json:"status"`
		ExitCode   *int   `json:"exit_code,omitempty"`
		Output     string `json:"output,omitempty"`
		Truncated  bool   `json:"output_truncated,omitempty"`
		StartedAt  string `json:"started_at"`
		DurationMs int64  `json:"duration_ms"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_command_output",
		Description: "Fetch the status and stdout/stderr of a background job or managed process. For a background job, set task_id to the job_id returned by execute_command. Poll with a short delay while status is running; a final status ends polling.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in taskOutIn) (*mcp.CallToolResult, *taskOutOut, error) {
		ti, out, err := e.TaskOutput(in.TaskID, in.TailBytes)
		if err != nil {
			return nil, nil, err
		}
		res := &taskOutOut{
			Status: string(ti.Status), ExitCode: ti.ExitCode, Output: out,
			Truncated: ti.Truncated, StartedAt: ti.StartedAt.Format("2006-01-02T15:04:05Z07:00"),
			DurationMs: ti.DurationMs,
		}
		return nil, res, nil
	})

	type cancelIn struct {
		TaskID    string `json:"task_id,omitempty" jsonschema:"job/process id to stop"`
		SessionID string `json:"session_id,omitempty" jsonschema:"send Ctrl-C to this persistent session instead of stopping a task"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "cancel_command",
		Description: "Stop a running background job or managed process (task_id), or send Ctrl-C to the current foreground command of a persistent session (session_id).",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in cancelIn) (*mcp.CallToolResult, map[string]any, error) {
		if in.TaskID != "" {
			ti, err := e.CancelTask(in.TaskID)
			if err != nil {
				return nil, nil, err
			}
			return nil, map[string]any{"cancelled": in.TaskID, "status": string(ti.Status)}, nil
		}
		if in.SessionID != "" {
			if err := e.InterruptSession(in.SessionID); err != nil {
				return nil, nil, err
			}
			return nil, map[string]any{"interrupted": in.SessionID}, nil
		}
		return nil, nil, fmt.Errorf("task_id or session_id is required")
	})
}

// ---------- Filesystem ----------

func registerFilesystem(s *mcp.Server, e *sandbox.Engine) {
	type readIn struct {
		Path   string `json:"path" jsonschema:"absolute path, or relative to /workspace"`
		Offset int64  `json:"offset,omitempty" jsonschema:"start reading from this byte offset"`
		Limit  int64  `json:"limit,omitempty" jsonschema:"read at most this many bytes"`
	}
	type readOut struct {
		Content   string `json:"content"`
		Truncated bool   `json:"truncated,omitempty"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "read_file",
		Description: "Read a text file from the sandbox (paths are resolved against /workspace when relative).",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in readIn) (*mcp.CallToolResult, *readOut, error) {
		content, trunc, err := e.ReadFileIn(in.Path, in.Offset, in.Limit)
		if err != nil {
			return nil, nil, err
		}
		return nil, &readOut{Content: content, Truncated: trunc}, nil
	})

	type writeIn struct {
		Path    string `json:"path" jsonschema:"destination path (relative paths resolve under /workspace)"`
		Content string `json:"content" jsonschema:"UTF-8 content to write"`
		Append  bool   `json:"append,omitempty" jsonschema:"append instead of overwrite"`
	}
	type writeOut struct {
		BytesWritten int `json:"bytes_written"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "write_file",
		Description: "Create or overwrite a UTF-8 text file in the sandbox; parent directories are created automatically. Use append=true to add to an existing file.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in writeIn) (*mcp.CallToolResult, *writeOut, error) {
		n, err := e.WriteFileIn(in.Path, in.Content, in.Append)
		if err != nil {
			return nil, nil, err
		}
		return nil, &writeOut{BytesWritten: n}, nil
	})

	type listDirIn struct {
		Path string `json:"path,omitempty" jsonschema:"directory path (defaults to /workspace)"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_directory",
		Description: "List entries of a directory in the sandbox with type, size and modification time.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in listDirIn) (*mcp.CallToolResult, []sandbox.DirEntry, error) {
		entries, err := e.ListDir(in.Path)
		if err != nil {
			return nil, nil, err
		}
		return nil, entries, nil
	})

	type searchIn struct {
		Path           string `json:"path,omitempty" jsonschema:"root of the search (defaults to /workspace)"`
		Pattern        string `json:"pattern,omitempty" jsonschema:"glob pattern for file names, e.g. *.go"`
		ContentPattern string `json:"content_pattern,omitempty" jsonschema:"substring to search inside file contents (grep-like)"`
		MaxResults     int    `json:"max_results,omitempty" jsonschema:"cap on number of results (default 100, max 500)"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "search_files",
		Description: "Search files in the sandbox: by name glob (pattern) and/or by content substring (content_pattern, grep-like with file/line). Provide at least one of pattern or content_pattern.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, []sandbox.SearchHit, error) {
		hits, err := e.SearchFiles(in.Path, in.Pattern, in.ContentPattern, in.MaxResults)
		if err != nil {
			return nil, nil, err
		}
		return nil, hits, nil
	})
}

// ---------- Process ----------

func registerProcess(s *mcp.Server, e *sandbox.Engine) {
	type startProcIn struct {
		Command string   `json:"command" jsonschema:"command line to run as a long-running process"`
		Cwd     string   `json:"cwd,omitempty" jsonschema:"working directory (defaults to /workspace)"`
		Env     []string `json:"env,omitempty" jsonschema:"extra environment variables KEY=VALUE"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "start_process",
		Description: "Start a long-running background process (dev server, watcher, daemon) and manage it later. Returns a process id; read its output with get_command_output, stop it with stop_process.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in startProcIn) (*mcp.CallToolResult, *sandbox.TaskInfo, error) {
		ti, err := e.StartProcess(in.Command, in.Cwd, in.Env)
		if err != nil {
			return nil, nil, err
		}
		return nil, &ti, nil
	})

	type listProcIn struct {
		IncludeFinished bool `json:"include_finished,omitempty" jsonschema:"also include finished jobs and stopped processes"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_processes",
		Description: "List processes started via start_process (and optionally finished background jobs), with status, runtime and output size.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in listProcIn) (*mcp.CallToolResult, map[string]any, error) {
		tasks := e.ListTasks("")
		procs := make([]sandbox.TaskInfo, 0)
		for _, t := range tasks {
			if t.Kind == "process" || in.IncludeFinished {
				procs = append(procs, t)
			}
		}
		return nil, map[string]any{"processes": procs, "count": len(procs)}, nil
	})

	type stopProcIn struct {
		TaskID string `json:"task_id" jsonschema:"process id returned by start_process"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "stop_process",
		Description: "Stop a managed process started with start_process.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in stopProcIn) (*mcp.CallToolResult, *sandbox.TaskInfo, error) {
		ti, err := e.CancelTask(in.TaskID)
		if err != nil {
			return nil, nil, err
		}
		return nil, &ti, nil
	})
}

// ---------- Package ----------

func registerPackage(s *mcp.Server, e *sandbox.Engine) {
	type installIn struct {
		Packages []string `json:"packages" jsonschema:"package names to install"`
		Manager  string   `json:"manager,omitempty" jsonschema:"apt, apk, pip, npm, go, cargo or auto (default: inferred from project files)"`
		Cwd      string   `json:"cwd,omitempty" jsonschema:"project directory for language managers (defaults to /workspace)"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "install_package",
		Description: "Install packages/dependencies in the sandbox. Manager is auto-detected from project files (package.json -> npm, requirements.txt/pyproject.toml -> pip, go.mod -> go, Cargo.toml -> cargo, otherwise the system package manager).",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in installIn) (*mcp.CallToolResult, *sandbox.PackageOutput, error) {
		out, err := e.InstallPackage(in.Manager, in.Packages, in.Cwd)
		if err != nil {
			if out != nil {
				return nil, out, err
			}
			return nil, nil, err
		}
		return nil, out, nil
	})

	type listPkgIn struct {
		Manager string `json:"manager,omitempty" jsonschema:"apt, apk, pip, npm, go, or all (default: all available)"`
		Cwd     string `json:"cwd,omitempty" jsonschema:"project directory for language managers"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_packages",
		Description: "List installed packages (system and/or language-level).",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in listPkgIn) (*mcp.CallToolResult, *sandbox.PackageOutput, error) {
		out, err := e.ListPackages(in.Manager, in.Cwd)
		if err != nil {
			return nil, nil, err
		}
		return nil, out, nil
	})
}

// ---------- Artifact ----------

func registerArtifact(s *mcp.Server, e *sandbox.Engine) {
	type uploadIn struct {
		Name          string `json:"name" jsonschema:"relative file name under the artifacts directory, e.g. report.md or data/run.csv"`
		ContentBase64 string `json:"content_base64" jsonschema:"base64-encoded file content"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "upload_artifact",
		Description: "Import a file into the sandbox artifacts store (base64 payload). Use write_file for text content inside the sandbox instead.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in uploadIn) (*mcp.CallToolResult, *sandbox.ArtifactInfo, error) {
		info, err := e.UploadArtifact(in.Name, in.ContentBase64)
		if err != nil {
			return nil, nil, err
		}
		return nil, &info, nil
	})

	type downloadIn struct {
		Path string `json:"path" jsonschema:"path of the file in the sandbox (relative paths resolve against the artifacts directory)"`
	}
	type downloadOut struct {
		Path          string `json:"path"`
		Size          int64  `json:"size"`
		ContentBase64 string `json:"content_base64"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "download_artifact",
		Description: "Export a file out of the sandbox as base64 (reports, binaries, logs, images). Size capped by the server configuration.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in downloadIn) (*mcp.CallToolResult, *downloadOut, error) {
		b64, size, err := e.DownloadArtifact(in.Path, true)
		if err != nil {
			return nil, nil, err
		}
		return nil, &downloadOut{Path: in.Path, Size: size, ContentBase64: b64}, nil
	})

	type listArtIn struct{}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_artifacts",
		Description: "List files in the sandbox artifacts store with sizes.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in listArtIn) (*mcp.CallToolResult, map[string]any, error) {
		arts, err := e.ListArtifacts()
		if err != nil {
			return nil, nil, err
		}
		if arts == nil {
			arts = []sandbox.ArtifactInfo{}
		}
		return nil, map[string]any{"artifacts": arts, "count": len(arts)}, nil
	})
}

// ---------- System ----------

func registerSystem(s *mcp.Server, e *sandbox.Engine) {
	type sysIn struct{}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_system_info",
		Description: "Static system information: OS, kernel, CPU, memory, hostname, sandbox directories.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in sysIn) (*mcp.CallToolResult, *sandbox.SystemInfo, error) {
		info, err := e.SystemInfo()
		if err != nil {
			return nil, nil, err
		}
		return nil, info, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_resource_usage",
		Description: "Current resource usage of the sandbox: memory (cgroup-aware), CPU time, process count, disk usage of /workspace.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in sysIn) (*mcp.CallToolResult, *sandbox.ResourceUsage, error) {
		u, err := e.ResourceUsage()
		if err != nil {
			return nil, nil, err
		}
		return nil, u, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_sandbox_status",
		Description: "Lifecycle status of the sandbox server: uptime, active terminal sessions, running jobs/processes, policy rule count.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in sysIn) (*mcp.CallToolResult, *sandbox.SandboxStatus, error) {
		st, err := e.Status()
		if err != nil {
			return nil, nil, err
		}
		return nil, st, nil
	})
}
