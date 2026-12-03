package sandbox

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// PackageOutput is the result of install_package / list_packages.
type PackageOutput struct {
	Manager  string `json:"manager"`
	Output   string `json:"output"`
	ExitCode int    `json:"exit_code"`
}

// detectManager picks a package manager for install_package.
func (e *Engine) detectManager(cwd, requested string) (string, error) {
	managers := map[string]string{
		"apt": "apt-get",
		"apk": "apk",
		"pip": "pip3",
		"npm": "npm",
		"go":  "go",
		"cargo": "cargo",
	}
	if requested != "" && requested != "auto" {
		bin, ok := managers[requested]
		if !ok {
			return "", fmt.Errorf("unsupported manager %q (use apt, apk, pip, npm, go or cargo)", requested)
		}
		if _, err := exec.LookPath(bin); err != nil {
			return "", fmt.Errorf("manager %q is not available in this sandbox", requested)
		}
		return requested, nil
	}
	// Auto: infer from the project files in cwd.
	if cwd == "" {
		cwd = e.cfg.WorkspaceDir
	}
	exists := func(name string) bool {
		_, err := os.Stat(filepath.Join(cwd, name))
		return err == nil
	}
	switch {
	case exists("package.json"):
		if _, err := exec.LookPath("npm"); err == nil {
			return "npm", nil
		}
	case exists("requirements.txt") || exists("pyproject.toml") || exists("Pipfile"):
		if _, err := exec.LookPath("pip3"); err == nil {
			return "pip", nil
		}
	case exists("go.mod"):
		if _, err := exec.LookPath("go"); err == nil {
			return "go", nil
		}
	case exists("Cargo.toml"):
		if _, err := exec.LookPath("cargo"); err == nil {
			return "cargo", nil
		}
	}
	for _, m := range []string{"apt", "apk"} {
		if _, err := exec.LookPath(managers[m]); err == nil {
			return m, nil
		}
	}
	return "", fmt.Errorf("no supported package manager available")
}

// InstallPackage implements the install_package tool.
func (e *Engine) InstallPackage(manager string, packages []string, cwd string) (*PackageOutput, error) {
	if len(packages) == 0 {
		return nil, fmt.Errorf("packages must not be empty")
	}
	for i, p := range packages {
		if strings.TrimSpace(p) == "" {
			return nil, fmt.Errorf("package %d is empty", i)
		}
	}
	m, err := e.detectManager(cwd, manager)
	if err != nil {
		return nil, err
	}
	var script string
	switch m {
	case "apt":
		// Self-heal first: a previous install interrupted mid-configure
		// leaves packages half-configured and every later apt command
		// exits 100 until `dpkg --configure -a` runs.
		script = "dpkg --configure -a >/dev/null 2>&1; apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq " + shellJoin(packages)
	case "apk":
		script = "apk add --no-cache " + shellJoin(packages)
	case "pip":
		script = "pip3 install --no-cache-dir --break-system-packages " + shellJoin(packages)
	case "npm":
		script = "npm install " + shellJoin(packages)
	case "go":
		script = "go get " + shellJoin(packages)
	case "cargo":
		script = "cargo add " + shellJoin(packages)
	}
	// The composed command goes through the same policy gate as
	// execute_command, so install_package cannot be used to bypass it.
	if err := e.CheckPolicy(script); err != nil {
		return nil, err
	}
	var cmd *exec.Cmd = exec.Command("bash", "-c", script)
	if cwd == "" {
		cwd = e.cfg.WorkspaceDir
	}
	cmd.Dir = cwd
	e.Audit("install_package", map[string]any{"manager": m, "packages": packages})
	out, err := cmd.CombinedOutput()
	res := &PackageOutput{Manager: m, Output: string(out)}
	if b, t := truncateBytes(out, e.cfg.MaxOutputBytes); t {
		res.Output = string(b)
	}
	if ee, ok := err.(*exec.ExitError); ok {
		res.ExitCode = ee.ExitCode()
		return res, fmt.Errorf("install failed with exit code %d", res.ExitCode)
	}
	if err != nil {
		return res, err
	}
	return res, nil
}

// ListPackages implements the list_packages tool.
func (e *Engine) ListPackages(manager, cwd string) (*PackageOutput, error) {
	type runner struct {
		name string
		cmd  string
	}
	runners := []runner{
		{"apt", "dpkg-query -W -f='${Package}\\t${Version}\\n' 2>/dev/null | head -n 300"},
		{"apk", "apk list --installed 2>/dev/null | head -n 300"},
		{"pip", "pip3 list --format=freeze 2>/dev/null | head -n 300"},
		{"npm", "npm ls --all --depth=0 2>/dev/null | head -n 300"},
		{"go", "go list -m all 2>/dev/null | head -n 300"},
	}
	if cwd == "" {
		cwd = e.cfg.WorkspaceDir
	}
	run := func(r runner) *PackageOutput {
		if _, err := exec.LookPath(strings.Fields(r.cmd)[0]); err != nil {
			return nil
		}
		cmd := exec.Command("bash", "-c", r.cmd)
		cmd.Dir = cwd
		out, _ := cmd.CombinedOutput()
		if b, t := truncateBytes(out, e.cfg.MaxOutputBytes); t {
			out = b
		}
		return &PackageOutput{Manager: r.name, Output: string(out)}
	}
	if manager != "" && manager != "all" {
		for _, r := range runners {
			if r.name == manager {
				res := run(r)
				if res == nil {
					return nil, fmt.Errorf("manager %q is not available in this sandbox", manager)
				}
				return res, nil
			}
		}
		return nil, fmt.Errorf("unsupported manager %q", manager)
	}
	combined := &PackageOutput{Manager: "all"}
	var sb strings.Builder
	for _, r := range runners {
		if res := run(r); res != nil && strings.TrimSpace(res.Output) != "" {
			fmt.Fprintf(&sb, "=== %s ===\n%s\n", res.Manager, res.Output)
		}
	}
	combined.Output = sb.String()
	if b, t := truncateBytes([]byte(combined.Output), e.cfg.MaxOutputBytes); t {
		combined.Output = string(b)
	}
	return combined, nil
}

// shellJoin joins package names into a single shell-safe argument string.
func shellJoin(pkgs []string) string {
	quoted := make([]string, len(pkgs))
	for i, p := range pkgs {
		if safeName(p) {
			quoted[i] = p
		} else {
			quoted[i] = "'" + strings.ReplaceAll(p, "'", "'\\''") + "'"
		}
	}
	return strings.Join(quoted, " ")
}

// safeName reports whether p is a plainly safe package name. Only characters
// that cannot act as shell metacharacters pass; everything else is quoted by
// shellJoin. Deliberately excluded: * = < > ; & | ( ) $ ` ! ~ which bash would
// interpret even inside an unquoted word.
func safeName(p string) bool {
	for _, r := range p {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.' || r == '-' || r == '_' || r == '+' || r == '/' || r == '@' || r == ':':
		default:
			return false
		}
	}
	return len(p) > 0 && !strings.HasPrefix(p, "-")
}
