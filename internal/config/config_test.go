package config_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muchblack/lite-linear/internal/config"
)

func TestConfig(t *testing.T) {
	dir := t.TempDir()
	load := func(data string) (config.Config, error) {
		t.Helper()
		path := filepath.Join(dir, "config.json")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return config.Load(path)
	}
	c, err := load(`{}`)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "127.0.0.1:8080" || c.DatabasePath != "/var/lib/lite-linear/data.db" || c.BackupDir != "/var/backups/lite-linear" {
		t.Fatalf("defaults missing: %+v", c)
	}
	for _, data := range []string{`{"unknown":"secret"}`, `{} {}`, `null`, `{"password_hash":123}`, `{"api_tokens":[{"name":"a","digest":"secret","extra":1}]}`} {
		if _, err := load(data); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("unsafe/accepted JSON: %s: %v", data, err)
		}
	}
	valid := config.Config{Listen: "127.0.0.1:8080", PublicOrigin: "https://example.test:443", DatabasePath: filepath.Join(dir, "data.db"), BackupDir: dir, PasswordHash: "$2b$" + strings.Repeat("x", 56), APITokens: []config.Token{{Name: "agent_1", Digest: strings.Repeat("a", 64)}}}
	if err := valid.Validate(true); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*config.Config)
	}{
		{"public_origin", func(c *config.Config) { c.PublicOrigin = "" }},
		{"public_origin", func(c *config.Config) { c.PublicOrigin = "http://example.test" }},
		{"public_origin", func(c *config.Config) { c.PublicOrigin = "https://example.test/path" }},
		{"public_origin", func(c *config.Config) { c.PublicOrigin = "https://example.test?x=1" }},
		{"public_origin", func(c *config.Config) { c.PublicOrigin = "https://user@example.test" }},
		{"password_hash", func(c *config.Config) { c.PasswordHash = "" }},
		{"password_hash", func(c *config.Config) { c.PasswordHash = "sensitive-hash" }},
		{"api_tokens", func(c *config.Config) { c.APITokens = []config.Token{{Name: "bad name", Digest: "sensitive-digest"}} }},
		{"api_tokens", func(c *config.Config) { c.APITokens = append(c.APITokens, c.APITokens[0]) }},
		{"database_path", func(c *config.Config) { c.DatabasePath = filepath.Join(dir, "missing", "data.db") }},
		{"backup_dir", func(c *config.Config) { c.BackupDir = filepath.Join(dir, "missing") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := valid
			tc.change(&c)
			err := c.Validate(true)
			if err == nil || !strings.Contains(err.Error(), tc.name) {
				t.Fatalf("expected %s error, got %v", tc.name, err)
			}
			if strings.Contains(err.Error(), "sensitive-") || strings.Contains(err.Error(), valid.PasswordHash) || strings.Contains(err.Error(), valid.APITokens[0].Digest) {
				t.Fatalf("secret leaked: %v", err)
			}
		})
	}
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0700) })
	for _, field := range []string{"database_path", "backup_dir"} {
		c := valid
		if field == "database_path" {
			c.DatabasePath = filepath.Join(locked, "data.db")
		} else {
			c.BackupDir = locked
		}
		if err := c.Validate(true); err == nil || !strings.Contains(err.Error(), field) {
			t.Fatalf("non-writable %s accepted: %v", field, err)
		}
	}
	c = config.Config{DatabasePath: valid.DatabasePath, PasswordHash: "invalid", PublicOrigin: "invalid", BackupDir: "missing", APITokens: []config.Token{{}}}
	if err := c.Validate(false); err != nil {
		t.Fatalf("workspace must only validate database_path: %v", err)
	}
	data, _ := json.Marshal(valid)
	if _, err := load(string(data)); err != nil {
		t.Fatal(err)
	}
}
