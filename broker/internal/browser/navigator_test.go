// broker/internal/browser/navigator_test.go
package browser

import (
	"strings"
	"testing"
)

func TestValidateTarget_AcceptsHTTPAndHTTPS(t *testing.T) {
	cases := []string{
		"http://example.com",
		"https://example.com/",
		"https://example.com/path?q=1&x=2",
	}
	for _, target := range cases {
		if err := validateTarget(target); err != nil {
			t.Errorf("validateTarget(%q) error = %v, want nil", target, err)
		}
	}
}

func TestValidateTarget_RejectsDisallowedSchemes(t *testing.T) {
	cases := []string{
		"file:///etc/passwd",
		"chrome://settings",
		"javascript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"",
		"not-a-url",
		"ftp://example.com",
		"about:blank",
	}
	for _, target := range cases {
		if err := validateTarget(target); err == nil {
			t.Errorf("validateTarget(%q) error = nil, want error", target)
		}
	}
}

func TestBuildNavigateCommand_ReturnsCurlArgvWithEscapedTarget(t *testing.T) {
	cmd := buildNavigateCommand(9223, "https://example.com/")

	want := []string{
		"curl", "-sS", "-fS", "-X", "PUT",
		"http://127.0.0.1:9223/json/new?" + "https%3A%2F%2Fexample.com%2F",
	}
	if len(cmd) != len(want) {
		t.Fatalf("buildNavigateCommand() = %v, want %v", cmd, want)
	}
	for i := range want {
		if cmd[i] != want[i] {
			t.Errorf("buildNavigateCommand()[%d] = %q, want %q", i, cmd[i], want[i])
		}
	}
}

func TestBuildNavigateCommand_NoShellMetacharactersUnescaped(t *testing.T) {
	// A target containing its own query string must be safely encoded into
	// a single query value, not raw-appended (which would break/allow
	// injection of extra query params into the /json/new call).
	cmd := buildNavigateCommand(9223, "https://example.com/?a=1&b=2")
	last := cmd[len(cmd)-1]
	if !strings.HasPrefix(last, "http://127.0.0.1:9223/json/new?") {
		t.Fatalf("buildNavigateCommand() url = %q, want prefix", last)
	}
	if strings.Contains(last, "&b=2") {
		t.Errorf("buildNavigateCommand() url = %q, target's own query string leaked as raw query params (not escaped)", last)
	}
}

func TestBuildNavigateCommand_NoShellInvocation(t *testing.T) {
	cmd := buildNavigateCommand(9223, "https://example.com/")
	if cmd[0] == "sh" || cmd[0] == "/bin/sh" || cmd[0] == "bash" {
		t.Errorf("buildNavigateCommand() must not invoke a shell, got argv[0] = %q", cmd[0])
	}
}
