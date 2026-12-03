package sandbox

import (
	"regexp"
	"testing"
)

func TestCheckPolicyDefaultBlocklist(t *testing.T) {
	e, _ := newTestEngine(t)
	// The production default patterns (config.go Load()).
	pats := []string{`\b(shutdown|reboot|halt|poweroff)\b`, `\brm\s+(-[a-zA-Z]+\s+)*/(\s|$)`}
	for _, p := range pats {
		re, err := regexp.Compile(p)
		if err != nil {
			t.Fatalf("default pattern %q must compile: %v", p, err)
		}
		e.blocked = append(e.blocked, re)
	}

	blocked := []string{
		"shutdown now",
		"sudo reboot",
		"halt",
		"systemctl poweroff",
		"rm -rf /",
		"rm  -rf / ",  // double space: \s+ handles it
		"cd /tmp && rm -fr / ",
	}
	for _, cmd := range blocked {
		if err := e.CheckPolicy(cmd); err == nil {
			t.Errorf("CheckPolicy(%q) should be blocked", cmd)
		}
	}

	allowed := []string{
		"ls -la",
		"rm -rf ./build",          // relative delete
		"rm -rf /workspace/build", // inside the workspace
		"uname -a",
		"grep halt /etc/services", // "halt" in an argument is still blocked by
		// the denylist (documented tradeoff) — keep only clean cases below.
	}
	allowed = allowed[:4]
	for _, cmd := range allowed {
		if err := e.CheckPolicy(cmd); err != nil {
			t.Errorf("CheckPolicy(%q) should be allowed: %v", cmd, err)
		}
	}
}

func TestCheckPolicyNoPatterns(t *testing.T) {
	e, _ := newTestEngine(t) // no patterns configured
	if err := e.CheckPolicy("anything at all"); err != nil {
		t.Errorf("engine without patterns must allow everything, got %v", err)
	}
}
