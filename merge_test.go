package caddypodman

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pratyay360/caddy-podman/querry"
	"github.com/caddyserver/caddy/v2"
)

func TestBuildConfigJSON_PreservesCaddyfile(t *testing.T) {
	dir := t.TempDir()
	caddyfilePath := filepath.Join(dir, "Caddyfile")
	baseCaddyfile := `{
	admin off
	email ops@example.com
	acme_ca https://acme.zerossl.com/v2/DV90
	podman {
		socket unix:///tmp/podman.sock
	}
}

static.example.com {
	respond "static"
}
`
	if err := os.WriteFile(caddyfilePath, []byte(baseCaddyfile), 0o600); err != nil {
		t.Fatalf("write Caddyfile: %v", err)
	}

	p := &Podman{
		Socket:      "unix:///tmp/podman.sock",
		startupArgs: []string{"caddy", "run", "--config", caddyfilePath},
	}

	labelsCaddyfile, err := GenerateCaddyfile([]querry.CaddyContainer{
		{
			ID: "c1",
			Labels: map[string]string{
				"caddy":               "app.example.com",
				"caddy.reverse_proxy": "{{upstreams 8080}}",
			},
			DefaultIP: "10.88.0.10",
		},
	}, GeneratorOptions{})
	if err != nil {
		t.Fatalf("GenerateCaddyfile: %v", err)
	}

	cfgJSON, err := p.buildConfigJSON(labelsCaddyfile)
	if err != nil {
		t.Fatalf("buildConfigJSON: %v", err)
	}

	var cfg caddy.Config
	if err := json.Unmarshal(cfgJSON, &cfg); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}
	if cfg.Admin == nil || !cfg.Admin.Disabled {
		t.Fatalf("expected admin off preserved, got %+v", cfg.Admin)
	}
	if _, ok := cfg.AppsRaw["podman"]; !ok {
		t.Fatal("expected apps.podman preserved")
	}

	httpJSON := string(cfg.AppsRaw["http"])
	if !strings.Contains(httpJSON, "static.example.com") || !strings.Contains(httpJSON, "app.example.com") {
		t.Fatalf("expected both static and container hosts in apps.http, got %s", httpJSON)
	}

	tlsJSON := string(cfg.AppsRaw["tls"])
	if !strings.Contains(tlsJSON, "https://acme.zerossl.com/v2/DV90") || !strings.Contains(tlsJSON, "ops@example.com") {
		t.Fatalf("expected ZeroSSL acme_ca and email preserved in apps.tls, got %s", tlsJSON)
	}
}

func TestBuildConfigJSON_PreservesCaddyJSON(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "caddy.json")
	baseJSON := `{
  "admin": {
    "listen": "127.0.0.1:2999"
  },
  "apps": {
    "podman": {
      "socket": "unix:///tmp/podman.sock"
    },
    "tls": {
      "automation": {
        "policies": [
          {
            "issuers": [
              {
                "module": "acme",
                "ca": "https://acme.zerossl.com/v2/DV90",
                "email": "ops@example.com"
              }
            ]
          }
        ]
      }
    },
    "http": {
      "servers": {
        "srv0": {
          "listen": [":443"],
          "routes": [
            {
              "match": [{"host": ["static.example.com"]}],
              "handle": [{"handler": "static_response", "body": "ok"}]
            }
          ]
        }
      }
    }
  }
}`
	if err := os.WriteFile(jsonPath, []byte(baseJSON), 0o600); err != nil {
		t.Fatalf("write caddy.json: %v", err)
	}

	p := &Podman{
		Socket:      "unix:///tmp/podman.sock",
		startupArgs: []string{"caddy", "run", "--config", jsonPath},
	}

	labelsCaddyfile, err := GenerateCaddyfile([]querry.CaddyContainer{
		{
			ID: "c1",
			Labels: map[string]string{
				"caddy":               "app.example.com",
				"caddy.reverse_proxy": "{{upstreams 8080}}",
				"caddy.tls":           "internal",
			},
			DefaultIP: "10.88.0.11",
		},
	}, GeneratorOptions{})
	if err != nil {
		t.Fatalf("GenerateCaddyfile: %v", err)
	}

	cfgJSON, err := p.buildConfigJSON(labelsCaddyfile)
	if err != nil {
		t.Fatalf("buildConfigJSON: %v", err)
	}

	var cfg caddy.Config
	if err := json.Unmarshal(cfgJSON, &cfg); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}
	if cfg.Admin == nil || cfg.Admin.Listen != "127.0.0.1:2999" {
		t.Fatalf("expected admin listen preserved, got %+v", cfg.Admin)
	}

	var httpApp struct {
		Servers map[string]struct {
			Listen []string          `json:"listen"`
			Routes []json.RawMessage `json:"routes"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(cfg.AppsRaw["http"], &httpApp); err != nil {
		t.Fatalf("unmarshal apps.http: %v", err)
	}
	srv0, ok := httpApp.Servers["srv0"]
	if !ok {
		t.Fatalf("expected merged srv0, got servers %+v", httpApp.Servers)
	}
	if len(httpApp.Servers) != 1 {
		t.Fatalf("expected :443 servers merged into single server without listener conflict, got %d servers", len(httpApp.Servers))
	}
	if len(srv0.Routes) < 2 {
		t.Fatalf("expected both static and container routes in srv0, got %d", len(srv0.Routes))
	}

	var tlsApp struct {
		Automation struct {
			Policies []struct {
				Subjects []string `json:"subjects"`
			} `json:"policies"`
		} `json:"automation"`
	}
	if err := json.Unmarshal(cfg.AppsRaw["tls"], &tlsApp); err != nil {
		t.Fatalf("unmarshal apps.tls: %v", err)
	}
	if len(tlsApp.Automation.Policies) != 2 {
		t.Fatalf("expected 2 automation policies (override + ZeroSSL base), got %d", len(tlsApp.Automation.Policies))
	}
	if len(tlsApp.Automation.Policies[0].Subjects) != 1 || tlsApp.Automation.Policies[0].Subjects[0] != "app.example.com" {
		t.Fatalf("expected subject-specific policy first, got %+v", tlsApp.Automation.Policies)
	}
	if len(tlsApp.Automation.Policies[1].Subjects) != 0 {
		t.Fatalf("expected catch-all ZeroSSL base policy second, got %+v", tlsApp.Automation.Policies)
	}
}

func TestBuildConfigJSON_MergesCaddyfileGlobalsAndMissingExplicitFile(t *testing.T) {
	dir := t.TempDir()
	caddyfilePath := filepath.Join(dir, "Caddyfile")
	baseCaddyfile := `{
	email base@example.com
	acme_ca https://acme.zerossl.com/v2/DV90
	podman {
		socket unix:///tmp/podman.sock
	}
}
`
	if err := os.WriteFile(caddyfilePath, []byte(baseCaddyfile), 0o600); err != nil {
		t.Fatalf("write Caddyfile: %v", err)
	}

	p := &Podman{
		Socket:     "unix:///tmp/podman.sock",
		ConfigFile: caddyfilePath,
	}

	labelsCaddyfile, err := GenerateCaddyfile([]querry.CaddyContainer{
		{
			ID: "c-global",
			Labels: map[string]string{
				"caddy":       "",
				"caddy.email": "override@example.com",
			},
		},
		{
			ID: "c-site",
			Labels: map[string]string{
				"caddy":               "svc.example.com",
				"caddy.reverse_proxy": "{{upstreams 8080}}",
			},
			DefaultIP: "10.88.0.12",
		},
	}, GeneratorOptions{})
	if err != nil {
		t.Fatalf("GenerateCaddyfile: %v", err)
	}

	cfgJSON, err := p.buildConfigJSON(labelsCaddyfile)
	if err != nil {
		t.Fatalf("buildConfigJSON: %v", err)
	}

	var cfg caddy.Config
	if err := json.Unmarshal(cfgJSON, &cfg); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}
	tlsJSON := string(cfg.AppsRaw["tls"])
	if !strings.Contains(tlsJSON, "https://acme.zerossl.com/v2/DV90") || !strings.Contains(tlsJSON, "override@example.com") {
		t.Fatalf("expected merged ZeroSSL acme_ca and label-overridden email in apps.tls, got %s", tlsJSON)
	}
	if strings.Contains(tlsJSON, "base@example.com") {
		t.Fatalf("expected label email to override base email, got %s", tlsJSON)
	}

	missing := &Podman{ConfigFile: filepath.Join(dir, "does-not-exist")}
	if _, err := missing.buildConfigJSON(""); err == nil {
		t.Fatal("expected error when explicit ConfigFile does not exist")
	}
}
