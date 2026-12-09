package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommandReturnsSanitizedGitStderr(t *testing.T) {
	bin := t.TempDir()
	script := `#!/bin/sh
printf '%s\n' 'fatal: Authentication failed for https://oauth2:raw-secret@example.com/repo.git' >&2
printf '%s\n' 'remote: token=another-secret' >&2
exit 128
`
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	_, err := NewRepository().Command(context.Background(), t.TempDir(), "push", "origin", "sprint/default")
	if err == nil {
		t.Fatal("expected git command to fail")
	}
	message := err.Error()
	if !strings.Contains(message, "Git push 失败") || !strings.Contains(message, "Authentication failed") {
		t.Fatalf("missing git stderr: %q", message)
	}
	if strings.Contains(message, "raw-secret") || strings.Contains(message, "another-secret") {
		t.Fatalf("git credentials were not redacted: %q", message)
	}
}

func TestCommandFindsOperationAfterGitConfig(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf '%s\\n' 'commit rejected' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	_, err := NewRepository().Command(context.Background(), t.TempDir(),
		"-c", "user.name=Tester", "-c", "user.email=test@example.com", "commit", "-m", "Deploy")
	if err == nil || !strings.Contains(err.Error(), "Git commit 失败：commit rejected") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSanitizeGitErrorLimitsLengthAndRemovesANSI(t *testing.T) {
	detail := sanitizeGitError("\x1b[31mfatal:\x1b[0m " + strings.Repeat("错", maxGitErrorRunes+50))
	if strings.Contains(detail, "\x1b") {
		t.Fatalf("ANSI code was preserved: %q", detail)
	}
	if len([]rune(detail)) != maxGitErrorRunes+1 || !strings.HasSuffix(detail, "…") {
		t.Fatalf("unexpected truncated detail length: %d", len([]rune(detail)))
	}
}
