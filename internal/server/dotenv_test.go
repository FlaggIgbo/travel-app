package server

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDotEnv(t *testing.T) {
	tmpDir := t.TempDir()
	envPath := filepath.Join(tmpDir, ".env")
	content := `
# Comment line
TEST_OAUTH_KEY=abc123
export TEST_OAUTH_QUOTED="hello world"
TEST_OAUTH_EXISTING=from_file
`
	if err := os.WriteFile(envPath, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("TEST_OAUTH_EXISTING", "from_env")
	os.Unsetenv("TEST_OAUTH_KEY")
	os.Unsetenv("TEST_OAUTH_QUOTED")
	t.Cleanup(func() {
		os.Unsetenv("TEST_OAUTH_KEY")
		os.Unsetenv("TEST_OAUTH_QUOTED")
	})

	loadDotEnv(envPath)

	if got := os.Getenv("TEST_OAUTH_KEY"); got != "abc123" {
		t.Fatalf("Expected TEST_OAUTH_KEY=abc123, got %q", got)
	}
	if got := os.Getenv("TEST_OAUTH_QUOTED"); got != "hello world" {
		t.Fatalf("Expected TEST_OAUTH_QUOTED='hello world', got %q", got)
	}
	if got := os.Getenv("TEST_OAUTH_EXISTING"); got != "from_env" {
		t.Fatalf("Expected existing env var not to be overridden, got %q", got)
	}
}
