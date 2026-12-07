package caddypodman

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Pratyay360/caddy-podman/querry"
	"github.com/caddyserver/caddy/v2/caddyconfig"
	_ "github.com/caddyserver/caddy/v2/modules/standard"
	netTypes "go.podman.io/common/libnetwork/types"
)

func TestGenerateCaddyfile_ReverseProxyAndAdapt(t *testing.T) {
	containers := []querry.CaddyContainer{
		{
			ID: "c1",
			Labels: map[string]string{
				"caddy":                         "http://app.localhost",
				"caddy.reverse_proxy":           "{{upstreams 8080}}",
				"caddy.reverse_proxy.header_up": "X-Forwarded-Proto {scheme}",
				"caddy.encode":                  "gzip",
			},
			IPAddresses: map[string]string{
				"podman": "10.88.0.10",
			},
			DefaultIP: "10.88.0.10",
		},
	}

	got, err := GenerateCaddyfile(containers, GeneratorOptions{})
	if err != nil {
		t.Fatalf("GenerateCaddyfile returned error: %v", err)
	}

	for _, want := range []string{
		"http://app.localhost {",
		"encode gzip",
		"reverse_proxy 10.88.0.10:8080 {",
		"header_up X-Forwarded-Proto {scheme}",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("generated Caddyfile missing %q:\n%s", want, got)
		}
	}

	adapter := caddyconfig.GetAdapter("caddyfile")
	if adapter == nil {
		t.Fatal("caddyfile adapter not registered")
	}

	adapted, _, err := adapter.Adapt([]byte(got), nil)
	if err != nil {
		t.Fatalf("Caddyfile failed to adapt: %v\n%s", err, got)
	}

	var parsed map[string]any
	if err := json.Unmarshal(adapted, &parsed); err != nil {
		t.Fatalf("failed to unmarshal adapted JSON: %v", err)
	}
	apps, _ := parsed["apps"].(map[string]any)
	if _, ok := apps["http"]; !ok {
		t.Fatalf("expected apps.http in adapted config, got %v", parsed)
	}
}

func TestGenerateCaddyfile_HostPortsFallbackAndPrefer(t *testing.T) {
	containers := []querry.CaddyContainer{
		{
			ID: "rootless-pasta",
			Labels: map[string]string{
				"caddy":               ":80",
				"caddy.reverse_proxy": "{{upstreams 3000}}",
			},
			Ports: []netTypes.PortMapping{
				{HostIP: "0.0.0.0", HostPort: 13000, ContainerPort: 3000, Protocol: "tcp"},
			},
		},
		{
			ID: "bridge-prefer-host",
			Labels: map[string]string{
				"caddy":               "http://hostport.localhost",
				"caddy.reverse_proxy": "{{upstreams 80}}",
			},
			DefaultIP: "10.88.0.20",
			Ports: []netTypes.PortMapping{
				{HostIP: "127.0.0.1", HostPort: 18080, ContainerPort: 80, Protocol: "tcp"},
			},
		},
	}

	got, err := GenerateCaddyfile(containers, GeneratorOptions{PreferHostPorts: true})
	if err != nil {
		t.Fatalf("GenerateCaddyfile returned error: %v", err)
	}

	if !strings.Contains(got, "reverse_proxy 127.0.0.1:13000") {
		t.Fatalf("expected pasta fallback to 127.0.0.1:13000, got:\n%s", got)
	}
	if !strings.Contains(got, "reverse_proxy 127.0.0.1:18080") {
		t.Fatalf("expected prefer_host_ports 127.0.0.1:18080, got:\n%s", got)
	}
}

func TestGenerateCaddyfile_NetworksSchemeMultiSiteAndMerge(t *testing.T) {
	containers := []querry.CaddyContainer{
		{
			ID: "c-multi",
			Labels: map[string]string{
				"caddy":                         "http://shared.localhost",
				"caddy.0_handle":                "/api/*",
				"caddy.0_handle.reverse_proxy":  "{{upstreams https 8443}}",
				"caddy.network":                 "backend",
				"caddy_1":                       "http://second.localhost",
				"caddy_1.respond":               `"hello"`,
			},
			DefaultIP: "10.88.0.2",
			IPAddresses: map[string]string{
				"podman":  "10.88.0.2",
				"backend": "10.99.0.5",
			},
		},
		{
			ID: "c-merge",
			Labels: map[string]string{
				"caddy":                        "http://shared.localhost",
				"caddy.1_handle":               "/web/*",
				"caddy.1_handle.reverse_proxy": "{{upstreams}}",
			},
			DefaultIP:    "10.88.0.3",
			ExposedPorts: []uint16{8081},
		},
		{
			ID: "c-global",
			Labels: map[string]string{
				"caddy":       "",
				"caddy.email": "ops@example.com",
			},
		},
	}

	got, err := GenerateCaddyfile(containers, GeneratorOptions{})
	if err != nil {
		t.Fatalf("GenerateCaddyfile returned error: %v", err)
	}

	for _, want := range []string{
		"{\n\temail ops@example.com\n}",
		"http://shared.localhost {",
		"reverse_proxy https://10.99.0.5:8443",
		"reverse_proxy 10.88.0.3:8081",
		"http://second.localhost {\n\trespond \"hello\"\n}",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("generated Caddyfile missing %q:\n%s", want, got)
		}
	}

	if strings.Contains(got, "\tnetwork ") {
		t.Fatalf("network metadata label should not be emitted as directive:\n%s", got)
	}

	adapter := caddyconfig.GetAdapter("caddyfile")
	if _, _, err := adapter.Adapt([]byte(got), nil); err != nil {
		t.Fatalf("merged Caddyfile failed to adapt: %v\n%s", err, got)
	}
}

func TestGenerateCaddyfile_HostModeAndErrors(t *testing.T) {
	containers := []querry.CaddyContainer{
		{
			ID:       "host-net",
			HostMode: true,
			Labels: map[string]string{
				"caddy":               "http://host.localhost",
				"caddy.reverse_proxy": "{{upstreams 9090}}",
			},
		},
	}

	got, err := GenerateCaddyfile(containers, GeneratorOptions{})
	if err != nil {
		t.Fatalf("GenerateCaddyfile returned error: %v", err)
	}
	if !strings.Contains(got, "reverse_proxy 127.0.0.1:9090") {
		t.Fatalf("expected 127.0.0.1:9090, got:\n%s", got)
	}

	_, err = GenerateCaddyfile([]querry.CaddyContainer{
		{
			ID: "no-addr",
			Labels: map[string]string{
				"caddy":               "http://broken.localhost",
				"caddy.reverse_proxy": "{{upstreams 8080}}",
			},
		},
	}, GeneratorOptions{})
	if err == nil {
		t.Fatal("expected error when upstream address cannot be resolved")
	}
}
