package caddypodman

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/Pratyay360/caddy-podman/querry"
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
		name        string
		input       string
		wantSocket  string
		wantNetwork string
		wantHost    bool
		wantPrefix  string
		wantErr     bool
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
			}`,
			wantSocket:  "unix:///tmp/block.sock",
			wantNetwork: "webnet",
			wantHost:    true,
			wantPrefix:  "custom_caddy",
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

func TestPodmanStartStopDynamicReload(t *testing.T) {
	var stateMu sync.Mutex
	currentContainers := []querry.CaddyContainer{
		{
			ID: "c1",
			Labels: map[string]string{
				"caddy":               "http://one.localhost",
				"caddy.reverse_proxy": "{{upstreams 8080}}",
			},
			DefaultIP: "10.88.0.11",
		},
	}

	var loadedConfigs [][]byte
	loadedCh := make(chan []byte, 4)
	eventTriggerCh := make(chan func(), 1)

	p := &Podman{
		Socket:         "unix:///tmp/test.sock",
		debounceDelay:  10 * time.Millisecond,
		reconnectDelay: 20 * time.Millisecond,
		discoverFn: func(context.Context, string, string) ([]querry.CaddyContainer, error) {
			stateMu.Lock()
			defer stateMu.Unlock()
			out := make([]querry.CaddyContainer, len(currentContainers))
			copy(out, currentContainers)
			return out, nil
		},
		watchFn: func(ctx context.Context, _ string, onEvent func()) error {
			select {
			case eventTriggerCh <- onEvent:
			default:
			}
			<-ctx.Done()
			return ctx.Err()
		},
		loadFn: func(cfgJSON []byte, _ bool) error {
			stateMu.Lock()
			loadedConfigs = append(loadedConfigs, append([]byte(nil), cfgJSON...))
			stateMu.Unlock()
			loadedCh <- cfgJSON
			return nil
		},
	}

	if err := p.Start(); err != nil {
		t.Fatalf("Start returned error: %v", err)
	}
	defer func() {
		if err := p.Stop(); err != nil {
			t.Fatalf("Stop returned error: %v", err)
		}
	}()

	var firstCfg []byte
	select {
	case firstCfg = <-loadedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial config load")
	}

	var parsed caddy.Config
	if err := json.Unmarshal(firstCfg, &parsed); err != nil {
		t.Fatalf("unmarshal loaded config: %v", err)
	}
	if _, ok := parsed.AppsRaw["http"]; !ok {
		t.Fatalf("expected apps.http in loaded config: %s", firstCfg)
	}
	if _, ok := parsed.AppsRaw["podman"]; !ok {
		t.Fatalf("expected apps.podman preserved in loaded config: %s", firstCfg)
	}

	var trigger func()
	select {
	case trigger = <-eventTriggerCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for watcher registration")
	}

	// Triggering without label changes must not cause a duplicate reload.
	trigger()
	select {
	case unexpected := <-loadedCh:
		t.Fatalf("unexpected reload when containers unchanged: %s", unexpected)
	case <-time.After(80 * time.Millisecond):
	}

	// Now remove all containers and trigger an event; http routes should be cleared.
	stateMu.Lock()
	currentContainers = nil
	stateMu.Unlock()
	trigger()

	var clearedCfg []byte
	select {
	case clearedCfg = <-loadedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for cleared config reload")
	}

	var clearedParsed caddy.Config
	if err := json.Unmarshal(clearedCfg, &clearedParsed); err != nil {
		t.Fatalf("unmarshal cleared config: %v", err)
	}
	if _, ok := clearedParsed.AppsRaw["http"]; ok {
		t.Fatalf("expected apps.http removed after container stopped: %s", clearedCfg)
	}
	if _, ok := clearedParsed.AppsRaw["podman"]; !ok {
		t.Fatalf("expected apps.podman preserved after container stopped: %s", clearedCfg)
	}

	stateMu.Lock()
	totalLoads := len(loadedConfigs)
	stateMu.Unlock()
	if totalLoads != 2 {
		t.Fatalf("expected 2 config loads total, got %d", totalLoads)
	}
}

func TestPodmanReloadDoesNotDeadlock(t *testing.T) {
	stopped := make(chan struct{})
	var p *Podman
	p = &Podman{
		Socket:         "unix:///tmp/test.sock",
		debounceDelay:  10 * time.Millisecond,
		reconnectDelay: 20 * time.Millisecond,
		discoverFn: func(context.Context, string, string) ([]querry.CaddyContainer, error) {
			return []querry.CaddyContainer{
				{
					ID: "c1",
					Labels: map[string]string{
						"caddy":               "http://one.localhost",
						"caddy.reverse_proxy": "{{upstreams 8080}}",
					},
					DefaultIP: "10.88.0.11",
				},
			}, nil
		},
		watchFn: func(ctx context.Context, _ string, _ func()) error {
			<-ctx.Done()
			return ctx.Err()
		},
		loadFn: func([]byte, bool) error {
			// caddy.Load synchronously calls Stop() on the previous Podman instance.
			if err := p.Stop(); err != nil {
				return err
			}
			close(stopped)
			return nil
		},
	}

	if err := p.Start(); err != nil {
		t.Fatalf("Start returned error: %v", err)
	}

	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop() deadlocked inside loadFn")
	}
}

