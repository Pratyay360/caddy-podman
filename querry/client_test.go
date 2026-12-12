package querry

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestApplyInspectData(t *testing.T) {
	var c CaddyContainer
	applyInspectData(&c, &InspectContainerData{
		HostConfig: &InspectContainerHostConfig{
			NetworkMode: "host",
		},
		NetworkSettings: &InspectNetworkSettings{
			Networks: map[string]*InspectAdditionalNetwork{
				"app-net": {
					IPAddress: "10.89.0.5",
				},
			},
		},
	})

	if !c.HostMode {
		t.Fatal("expected HostMode = true")
	}
	if c.DefaultIP != "10.89.0.5" {
		t.Fatalf("DefaultIP = %q, want 10.89.0.5", c.DefaultIP)
	}
	if c.IPAddresses["app-net"] != "10.89.0.5" {
		t.Fatalf("IPAddresses[app-net] = %q, want 10.89.0.5", c.IPAddresses["app-net"])
	}
}

func TestNormalizeSocketURI(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{
			name:  "bare path",
			input: "/run/user/1000/podman/podman.sock",
			want:  "unix:///run/user/1000/podman/podman.sock",
		},
		{
			name:  "unix scheme with whitespace",
			input: "  unix:///tmp/podman.sock  ",
			want:  "unix:///tmp/podman.sock",
		},
		{
			name:    "empty",
			input:   "   ",
			wantErr: true,
		},
		{
			name:    "empty unix path",
			input:   "unix://",
			wantErr: true,
		},
		{
			name:    "unsupported scheme",
			input:   "tcp://127.0.0.1:8080",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeSocketURI(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got nil (result %q)", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("normalizeSocketURI(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestDefaultPodmanSocket(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/tmp/runtime-1000")
	got := DefaultPodmanSocket()
	want := "unix:///tmp/runtime-1000/podman/podman.sock"
	if got != want {
		t.Fatalf("DefaultPodmanSocket() = %q, want %q", got, want)
	}

	t.Setenv("XDG_RUNTIME_DIR", "")
	gotFallback := DefaultPodmanSocket()
	if !strings.HasPrefix(gotFallback, "unix:///run/user/") || !strings.HasSuffix(gotFallback, "/podman/podman.sock") {
		t.Fatalf("DefaultPodmanSocket() fallback = %q, unexpected format", gotFallback)
	}
}

func TestDiscoverAndWatchOverUnixSocket(t *testing.T) {
	sockPath := filepath.Join(t.TempDir(), "podman.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix socket: %v", err)
	}
	defer func() { _ = ln.Close() }()

	mux := http.NewServeMux()
	mux.HandleFunc("/v5.0.0/libpod/containers/json", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]ListContainer{
			{
				ID: "c1",
				Labels: map[string]string{
					CaddyLabel:             "app.example.com",
					CaddyReverseProxyLabel: "{{upstreams 8080}}",
				},
				ExposedPorts: map[uint16][]string{8080: {"tcp"}},
			},
			{
				ID:     "c2",
				Labels: map[string]string{"other": "ignored"},
			},
		})
	})
	mux.HandleFunc("/v5.0.0/libpod/containers/c1/json", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(InspectContainerData{
			NetworkSettings: &InspectNetworkSettings{
				Networks: map[string]*InspectAdditionalNetwork{
					"server": {IPAddress: "10.88.0.25"},
				},
			},
		})
	})
	mux.HandleFunc("/v5.0.0/libpod/events", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("stream") != "true" {
			http.Error(w, "missing stream=true", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte(`{"Action":"start"}` + "\n"))
		if flusher != nil {
			flusher.Flush()
		}
		<-r.Context().Done()
	})

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	got, err := DiscoverCaddyContainers(ctx, "unix://"+sockPath, CaddyLabel)
	if err != nil {
		t.Fatalf("DiscoverCaddyContainers: %v", err)
	}
	if len(got) != 1 || got[0].ID != "c1" || got[0].IPAddresses["server"] != "10.88.0.25" {
		t.Fatalf("unexpected discovered containers: %+v", got)
	}

	eventSeen := make(chan struct{}, 1)
	watchCtx, watchCancel := context.WithCancel(context.Background())
	watchErrCh := make(chan error, 1)
	go func() {
		watchErrCh <- WatchContainerEvents(watchCtx, sockPath, func() {
			select {
			case eventSeen <- struct{}{}:
			default:
			}
		})
	}()

	select {
	case <-eventSeen:
		watchCancel()
	case <-time.After(2 * time.Second):
		watchCancel()
		t.Fatal("timed out waiting for Podman event")
	}

	if err := <-watchErrCh; err != context.Canceled {
		t.Fatalf("expected context.Canceled on watch stop, got %v", err)
	}
}
