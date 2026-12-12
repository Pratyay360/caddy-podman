package caddypodman

import (
	"encoding/json"
	"testing"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig"
	"github.com/caddyserver/caddy/v2/caddyconfig/caddyfile"
	_ "github.com/caddyserver/caddy/v2/caddyconfig/httpcaddyfile"
	_ "github.com/caddyserver/caddy/v2/modules/standard"
)

func TestCaddyModuleInfo(t *testing.T) {
	info := (Podman{}).CaddyModule()
	if info.ID != "podman" {
		t.Fatalf("CaddyModule().ID = %q, want %q", info.ID, "podman")
	}
	mod := info.New()
	if _, ok := mod.(*Podman); !ok {
		t.Fatalf("CaddyModule().New() returned %T, want *Podman", mod)
	}
}

func TestProvisionAndEffectiveDefaults(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/tmp/podman-test")

	var p Podman
	if err := p.Provision(caddy.Context{}); err != nil {
		t.Fatalf("Provision returned error: %v", err)
	}
	if p.Socket != "" {
		t.Fatalf("Provision should leave Socket unset, got %q", p.Socket)
	}
	want := "unix:///tmp/podman-test/podman/podman.sock"
	if got := p.effectiveSocket(); got != want {
		t.Fatalf("effectiveSocket() = %q, want %q", got, want)
	}

	explicit := Podman{Socket: "unix:///custom/podman.sock"}
	if err := explicit.Provision(caddy.Context{}); err != nil {
		t.Fatalf("Provision with explicit socket returned error: %v", err)
	}
	if got := explicit.effectiveSocket(); got != "unix:///custom/podman.sock" {
		t.Fatalf("effectiveSocket() = %q, want %q", got, "unix:///custom/podman.sock")
	}
}

func TestUnmarshalCaddyfile(t *testing.T) {
	tests := []struct {
		name              string
		input             string
		wantSocket        string
		wantNetwork       string
		wantHost          bool
		wantPrefix        string
		wantConfigFile    string
		wantConfigAdapter string
		wantErr           bool
	}{
		{
			name:  "bare option",
			input: "podman",
		},
		{
			name:       "inline socket",
			input:      "podman unix:///tmp/podman.sock",
			wantSocket: "unix:///tmp/podman.sock",
		},
		{
			name: "block options",
			input: `podman {
				socket unix:///tmp/block.sock
				network webnet
				prefer_host_ports
				label_prefix custom_caddy
				config_file /etc/caddy/caddy.json
				config_adapter json
			}`,
			wantSocket:        "unix:///tmp/block.sock",
			wantNetwork:       "webnet",
			wantHost:          true,
			wantPrefix:        "custom_caddy",
			wantConfigFile:    "/etc/caddy/caddy.json",
			wantConfigAdapter: "json",
		},
		{
			name: "caddyfile alias",
			input: `podman {
				caddyfile /etc/caddy/custom.conf
			}`,
			wantConfigFile:    "/etc/caddy/custom.conf",
			wantConfigAdapter: "caddyfile",
		},
		{
			name:    "too many inline args",
			input:   "podman unix:///tmp/a.sock extra",
			wantErr: true,
		},
		{
			name: "inline arg and block",
			input: `podman unix:///tmp/a.sock {
				socket unix:///tmp/b.sock
			}`,
			wantErr: true,
		},
		{
			name: "unknown subdirective",
			input: `podman {
				unknown value
			}`,
			wantErr: true,
		},
		{
			name: "missing socket value",
			input: `podman {
				socket
			}`,
			wantErr: true,
		},
		{
			name: "prefer_host_ports unexpected arg",
			input: `podman {
				prefer_host_ports yes
			}`,
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := caddyfile.NewTestDispenser(tc.input)
			var p Podman
			err := p.UnmarshalCaddyfile(d)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if p.Socket != tc.wantSocket {
				t.Fatalf("Socket = %q, want %q", p.Socket, tc.wantSocket)
			}
			if p.Network != tc.wantNetwork {
				t.Fatalf("Network = %q, want %q", p.Network, tc.wantNetwork)
			}
			if p.PreferHostPorts != tc.wantHost {
				t.Fatalf("PreferHostPorts = %v, want %v", p.PreferHostPorts, tc.wantHost)
			}
			if p.LabelPrefix != tc.wantPrefix {
				t.Fatalf("LabelPrefix = %q, want %q", p.LabelPrefix, tc.wantPrefix)
			}
			if p.ConfigFile != tc.wantConfigFile {
				t.Fatalf("ConfigFile = %q, want %q", p.ConfigFile, tc.wantConfigFile)
			}
			if p.ConfigAdapter != tc.wantConfigAdapter {
				t.Fatalf("ConfigAdapter = %q, want %q", p.ConfigAdapter, tc.wantConfigAdapter)
			}
		})
	}
}

func TestCaddyfileAdapt(t *testing.T) {
	adapter := caddyconfig.GetAdapter("caddyfile")
	if adapter == nil {
		t.Fatal("caddyfile adapter not registered")
	}

	input := []byte("{\n\tpodman unix:///tmp/podman.sock\n}\n")
	adapted, warnings, err := adapter.Adapt(input, nil)
	if err != nil {
		t.Fatalf("Adapt returned error: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}

	var cfg struct {
		Apps struct {
			Podman struct {
				Socket string `json:"socket"`
			} `json:"podman"`
		} `json:"apps"`
	}
	if err := json.Unmarshal(adapted, &cfg); err != nil {
		t.Fatalf("failed to unmarshal adapted JSON: %v", err)
	}
	if cfg.Apps.Podman.Socket != "unix:///tmp/podman.sock" {
		t.Fatalf("adapted apps.podman.socket = %q, want %q", cfg.Apps.Podman.Socket, "unix:///tmp/podman.sock")
	}
}
