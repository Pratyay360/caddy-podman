package caddypodman

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/Pratyay360/caddy-podman/querry"
	"github.com/caddyserver/caddy/v2"
)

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
