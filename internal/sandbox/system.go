package sandbox

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// SystemInfo is the payload of get_system_info.
type SystemInfo struct {
	Hostname   string `json:"hostname"`
	OS         string `json:"os"`
	Kernel     string `json:"kernel_version"`
	Arch       string `json:"arch"`
	CPUModel   string `json:"cpu_model"`
	CPUCores   int    `json:"cpu_cores"`
	MemoryTotalMB int64 `json:"memory_total_mb"`
	Workspace  string `json:"workspace_dir"`
	Artifacts  string `json:"artifacts_dir"`
	DataDir    string `json:"data_dir"`
	Version    string `json:"sandbox_mcp_version"`
}

// getKernel reads /proc/version, trimmed.
func getKernel() string {
	if b, err := os.ReadFile("/proc/version"); err == nil {
		return strings.TrimSpace(string(b))
	}
	return ""
}

func getCPUModel() string {
	if b, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "model name") {
				if i := strings.Index(line, ":"); i > 0 {
					return strings.TrimSpace(line[i+1:])
				}
			}
		}
	}
	// ARM systems often use "Model" instead.
	if b, err := os.ReadFile("/proc/device-tree/model"); err == nil {
		return strings.TrimRight(string(b), "\x00")
	}
	return ""
}

// SystemInfo gathers static system facts.
func (e *Engine) SystemInfo() (*SystemInfo, error) {
	host, _ := os.Hostname()
	info := &SystemInfo{
		Hostname:     host,
		OS:           runtime.GOOS,
		Kernel:       getKernel(),
		Arch:         runtime.GOARCH,
		CPUModel:     getCPUModel(),
		CPUCores:     runtime.NumCPU(),
		Workspace:    e.cfg.WorkspaceDir,
		Artifacts:    e.cfg.ArtifactsDir,
		DataDir:      e.cfg.DataDir,
		Version:      Version,
	}
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "MemTotal:") {
				fields := strings.Fields(line)
				if len(fields) >= 2 {
					if kb, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
						info.MemoryTotalMB = kb / 1024
					}
				}
			}
		}
	}
	return info, nil
}

// ResourceUsage is the payload of get_resource_usage.
type ResourceUsage struct {
	MemoryUsedMB  int64 `json:"memory_used_mb"`
	MemoryLimitMB int64 `json:"memory_limit_mb"`
	MemoryPercent float64 `json:"memory_percent"`
	CPUUsageSec   float64 `json:"cpu_usage_seconds"`
	CPUPercent    float64 `json:"cpu_percent"`
	PidsCurrent   int    `json:"pids_current"`
	Processes     int    `json:"process_count"`
	WorkspaceUsedMB  int64 `json:"workspace_used_mb"`
	WorkspaceTotalMB int64 `json:"workspace_total_mb"`
}

// cgroupV2Int reads a single integer from a cgroup v2 file.
func cgroupV2Int(path string) (int64, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0, false
	}
	v, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// cgroupV2Field reads a "key value" line from a cgroup v2 file.
func cgroupV2Field(path, key string) (int64, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == key {
			v, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil {
				return 0, false
			}
			return v, true
		}
	}
	return 0, false
}

func diskUsage(path string) (usedMB, totalMB int64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0
	}
	total := int64(st.Blocks) * int64(st.Bsize)
	free := int64(st.Bavail) * int64(st.Bsize)
	return (total - free) / (1024 * 1024), total / (1024 * 1024)
}

// processCount counts entries in /proc.
func processCount() int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err == nil {
			n++
		}
	}
	return n
}

// ResourceUsage samples current resource consumption (cgroup v2 aware).
func (e *Engine) ResourceUsage() (*ResourceUsage, error) {
	u := &ResourceUsage{}
	// Memory
	if v, ok := cgroupV2Int("/sys/fs/cgroup/memory.current"); ok {
		u.MemoryUsedMB = v / (1024 * 1024)
		if max, ok2 := cgroupV2Int("/sys/fs/cgroup/memory.max"); ok2 && max > 0 {
			u.MemoryLimitMB = max / (1024 * 1024)
			u.MemoryPercent = float64(v) / float64(max) * 100
		}
	} else if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		var total, available int64
		for _, line := range strings.Split(string(b), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			kb, _ := strconv.ParseInt(fields[1], 10, 64)
			if strings.HasPrefix(line, "MemTotal:") {
				total = kb
			}
			if strings.HasPrefix(line, "MemAvailable:") {
				available = kb
			}
		}
		u.MemoryUsedMB = (total - available) / 1024
		u.MemoryLimitMB = total / 1024
		if total > 0 {
			u.MemoryPercent = float64(total-available) / float64(total) * 100
		}
	}
	// CPU (usage_usec in cgroup v2 cpu.stat)
	if v, ok := cgroupV2Field("/sys/fs/cgroup/cpu.stat", "usage_usec"); ok {
		u.CPUUsageSec = float64(v) / 1e6
	}
	if pids, ok := cgroupV2Int("/sys/fs/cgroup/pids.current"); ok {
		u.PidsCurrent = int(pids)
	}
	u.Processes = processCount()
	u.WorkspaceUsedMB, u.WorkspaceTotalMB = diskUsage(e.cfg.WorkspaceDir)
	return u, nil
}

// SandboxStatus is the payload of get_sandbox_status.
type SandboxStatus struct {
	Version         string         `json:"version"`
	UptimeSeconds   int64          `json:"uptime_seconds"`
	WorkspaceDir    string         `json:"workspace_dir"`
	ArtifactsDir    string         `json:"artifacts_dir"`
	Sessions        []SessionInfo  `json:"sessions"`
	RunningTasks    []TaskInfo     `json:"running_tasks"`
	FinishedTasksN  int            `json:"finished_tasks"`
	PolicyRules     int            `json:"policy_rules"`
}

// Status reports the sandbox lifecycle state.
func (e *Engine) Status() (*SandboxStatus, error) {
	tasks := e.ListTasks("")
	running := make([]TaskInfo, 0)
	finished := 0
	for _, t := range tasks {
		if t.Status == StatusRunning {
			running = append(running, t)
		} else {
			finished++
		}
	}
	return &SandboxStatus{
		Version:        Version,
		UptimeSeconds:  int64(e.Uptime().Seconds()),
		WorkspaceDir:   e.cfg.WorkspaceDir,
		ArtifactsDir:   e.cfg.ArtifactsDir,
		Sessions:       e.ListSessions(),
		RunningTasks:   running,
		FinishedTasksN: finished,
		PolicyRules:    len(e.blocked),
	}, nil
}

var _ = fmt.Sprintf
var _ = time.Now
