package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const DefaultPath = "/etc/lite-linear/config.json"

type Token struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
}

type Config struct {
	Listen       string  `json:"listen"`
	PublicOrigin string  `json:"public_origin"`
	DatabasePath string  `json:"database_path"`
	PasswordHash string  `json:"password_hash"`
	APITokens    []Token `json:"api_tokens"`
	BackupDir    string  `json:"backup_dir"`
}

func Load(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, errors.New("config: cannot open file")
	}
	defer f.Close()
	c := &Config{Listen: "127.0.0.1:8080", DatabasePath: "/var/lib/lite-linear/data.db", BackupDir: "/var/backups/lite-linear"}
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil || c == nil {
		return Config{}, errors.New("config: invalid JSON or unknown field")
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return Config{}, errors.New("config: expected a single JSON object")
	}
	return *c, nil
}

var tokenName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
var digest = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (c Config) Validate(serve bool) error {
	if strings.TrimSpace(c.DatabasePath) == "" {
		return errors.New("config: database_path: required")
	}
	if err := writableDir(filepath.Dir(c.DatabasePath)); err != nil {
		return fmt.Errorf("config: database_path: %w", err)
	}
	if !serve {
		return nil
	}
	u, err := url.Parse(c.PublicOrigin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(c.PublicOrigin, "#") || u.Opaque != "" {
		return errors.New("config: public_origin: required HTTPS origin without path, query or fragment")
	}
	if len(c.PasswordHash) != 60 || !(strings.HasPrefix(c.PasswordHash, "$2a$") || strings.HasPrefix(c.PasswordHash, "$2b$") || strings.HasPrefix(c.PasswordHash, "$2y$")) {
		return errors.New("config: password_hash: required bcrypt hash format")
	}
	seen := make(map[string]bool)
	for _, token := range c.APITokens {
		if !tokenName.MatchString(token.Name) || !digest.MatchString(token.Digest) || seen[token.Name] {
			return errors.New("config: api_tokens: invalid name, digest or duplicate name")
		}
		seen[token.Name] = true
	}
	if err := c.ValidateBackupDir(); err != nil {
		return err
	}
	host, _, err := net.SplitHostPort(c.Listen)
	if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		return errors.New("config: listen: must be a loopback IP and port")
	}
	return nil
}

func (c Config) ValidateBackupDir() error {
	if err := writableDir(c.BackupDir); err != nil {
		return fmt.Errorf("config: backup_dir: %w", err)
	}
	return nil
}

func writableDir(path string) error {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return errors.New("directory must exist")
	}
	if info.Mode().Perm()&0222 == 0 {
		return errors.New("directory must be writable")
	}
	f, err := os.CreateTemp(path, ".lite-linear-write-*")
	if err != nil {
		return errors.New("directory must be writable")
	}
	name := f.Name()
	closeErr := f.Close()
	removeErr := os.Remove(name)
	if closeErr != nil || removeErr != nil {
		return errors.New("directory write check failed")
	}
	return nil
}
