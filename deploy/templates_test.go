package deploy

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestTemplates(t *testing.T) {
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var active []string
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(strings.SplitN(line, "#", 2)[0])
			if line != "" {
				active = append(active, line)
			}
		}
		return strings.Join(active, "\n")
	}
	require := func(text string, directives ...string) {
		t.Helper()
		for _, directive := range directives {
			if !strings.Contains("\n"+text+"\n", "\n"+directive+"\n") {
				t.Errorf("missing directive %q", directive)
			}
		}
	}
	unit := read("lite-linear.service")
	require(unit,
		"User=lite-linear", "Group=lite-linear",
		"ExecStart=/usr/local/bin/lite-linear serve --config /etc/lite-linear/config.json",
		"StateDirectory=lite-linear", "StateDirectoryMode=0700", "UMask=0077",
		"Restart=on-failure", "RestartSec=3", "KillSignal=SIGTERM", "TimeoutStopSec=30",
		"ProtectSystem=strict", "ReadWritePaths=/var/backups/lite-linear",
		"ProtectHome=yes", "PrivateTmp=yes", "NoNewPrivileges=yes", "CapabilityBoundingSet=", "MemoryMax=256M")
	for _, line := range strings.Split(unit, "\n") {
		if strings.HasPrefix(line, "ReadWritePaths=") && line != "ReadWritePaths=/var/backups/lite-linear" {
			t.Errorf("unexpected writable path: %s", line)
		}
	}
	for _, pattern := range []string{`(?m)^User\s*=\s*root\b`, `(?m)^DynamicUser\s*=`} {
		if regexp.MustCompile(pattern).MatchString(unit) {
			t.Errorf("forbidden unit directive: %s", pattern)
		}
	}
	nginx := read("nginx-lite-linear.conf")
	require(nginx, "listen 443 ssl;", "server_name lite-linear.example.com;",
		"ssl_certificate /etc/ssl/lite-linear.example.com/fullchain.pem;",
		"ssl_certificate_key /etc/ssl/lite-linear.example.com/privkey.pem;")
	if regexp.MustCompile(`\bauth_basic\b|\$proxy_add_x_forwarded_for\b`).MatchString(nginx) {
		t.Error("forbidden proxy authentication or forwarded chain")
	}
	locations := regexp.MustCompile(`location\s+(?:(=)\s+)?(/\w*)\s*\{([^}]*)\}`).FindAllStringSubmatch(nginx, -1)
	seen := map[string]bool{}
	for _, location := range locations {
		body := location[3]
		seen[location[2]] = true
		require(strings.TrimSpace(body), "proxy_pass http://127.0.0.1:8080;",
			"proxy_set_header Host $host;", "proxy_set_header X-Forwarded-Proto $scheme;",
			"proxy_set_header X-Forwarded-For $remote_addr;")
		if location[2] == "/mcp" {
			if location[1] != "=" {
				t.Error("/mcp must use exact location match: location = /mcp")
			}
			require(strings.TrimSpace(body), "proxy_buffering off;", "proxy_http_version 1.1;",
				`proxy_set_header Connection "";`, "proxy_read_timeout 300s;")
		}
	}
	if !seen["/"] || !seen["/mcp"] {
		t.Fatal("missing proxy locations")
	}
}
