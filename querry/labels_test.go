package querry

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestFilterCaddyContainers(t *testing.T) {
	containers := []ListContainer{
		{
			ID:     "1",
			Names:  []string{"ignored-no-labels"},
			Labels: nil,
		},
		{
			ID:     "2",
			Names:  []string{"ignored-other-labels"},
			Labels: map[string]string{"app": "postgres", "notcaddy_unrelated": "nope"},
		},
		{
			ID:    "3",
			Names: []string{"web"},
			Labels: map[string]string{
				CaddyLabel:             "example.com",
				CaddyReverseProxyLabel: "{{upstreams 8080}}",
				"unrelated":            "value",
			},
			ExposedPorts: map[uint16][]string{8080: {"tcp"}},
			Ports: []PortMapping{
				{HostIP: "0.0.0.0", HostPort: 18080, ContainerPort: 8080, Protocol: "tcp"},
			},
		},
		{
			ID:    "4",
			Names: []string{"caddy-only"},
			Labels: map[string]string{
				CaddyLabel: "static.example.com",
			},
		},
		{
			ID:    "5",
			Names: []string{"proxy-only"},
			Labels: map[string]string{
				CaddyReverseProxyLabel: "{{upstreams 9000}}",
			},
		},
		{
			ID:    "6",
			Names: []string{"grouped"},
			Labels: map[string]string{
				"caddy_0":         "one.example.com",
				"caddy_0.respond": "ok",
			},
		},
	}

	got := FilterCaddyContainers(containers)
	if len(got) != 4 {
		t.Fatalf("expected 4 containers, got %d", len(got))
	}

	if got[0].Caddy == nil || *got[0].Caddy != "example.com" {
		t.Fatalf("container 0 Caddy = %v, want example.com", got[0].Caddy)
	}
	if got[0].CaddyReverseProxy == nil || *got[0].CaddyReverseProxy != "{{upstreams 8080}}" {
		t.Fatalf("container 0 CaddyReverseProxy = %v, want {{upstreams 8080}}", got[0].CaddyReverseProxy)
	}
	if _, hasUnrelated := got[0].Labels["unrelated"]; hasUnrelated {
		t.Fatalf("unexpected unrelated label kept in %v", got[0].Labels)
	}
	if len(got[0].ExposedPorts) != 1 || got[0].ExposedPorts[0] != 8080 {
		t.Fatalf("ExposedPorts = %v, want [8080]", got[0].ExposedPorts)
	}
	if len(got[0].Ports) != 1 || got[0].Ports[0].HostPort != 18080 {
		t.Fatalf("Ports = %+v, want HostPort 18080", got[0].Ports)
	}

	if got[1].Caddy == nil || *got[1].Caddy != "static.example.com" {
		t.Fatalf("container 1 Caddy = %v, want static.example.com", got[1].Caddy)
	}
	if got[1].CaddyReverseProxy != nil {
		t.Fatalf("container 1 CaddyReverseProxy = %v, want nil", got[1].CaddyReverseProxy)
	}

	if got[2].Caddy != nil {
		t.Fatalf("container 2 Caddy = %v, want nil", got[2].Caddy)
	}
	if got[2].CaddyReverseProxy == nil || *got[2].CaddyReverseProxy != "{{upstreams 9000}}" {
		t.Fatalf("container 2 CaddyReverseProxy = %v, want {{upstreams 9000}}", got[2].CaddyReverseProxy)
	}

	if got[3].Labels["caddy_0"] != "one.example.com" {
		t.Fatalf("container 3 grouped label = %v, want one.example.com", got[3].Labels)
	}
}

func TestWriteCaddyContainers(t *testing.T) {
	items := []CaddyContainer{
		{
			Caddy:             new("app.example.com"),
			CaddyReverseProxy: new("{{upstreams 8080}}"),
		},
		{
			Caddy: new("only-caddy.example.com"),
		},
	}

	var buf bytes.Buffer
	if err := WriteCaddyContainers(items, &buf); err != nil {
		t.Fatalf("WriteCaddyContainers returned error: %v", err)
	}

	dec := json.NewDecoder(&buf)
	var decoded []map[string]*string
	for dec.More() {
		var entry map[string]*string
		if err := dec.Decode(&entry); err != nil {
			t.Fatalf("failed to decode JSON output: %v", err)
		}
		decoded = append(decoded, entry)
	}

	if len(decoded) != 2 {
		t.Fatalf("expected 2 JSON objects, got %d", len(decoded))
	}
	if len(decoded[0]) != 2 {
		t.Fatalf("expected only label keys in output, got %v", decoded[0])
	}
	if got := decoded[0][CaddyLabel]; got == nil || *got != "app.example.com" {
		t.Fatalf("entry 0 caddy = %v, want app.example.com", got)
	}
	if got := decoded[0][CaddyReverseProxyLabel]; got == nil || *got != "{{upstreams 8080}}" {
		t.Fatalf("entry 0 caddy.reverse_proxy = %v, want {{upstreams 8080}}", got)
	}
	if got := decoded[1][CaddyReverseProxyLabel]; got != nil {
		t.Fatalf("entry 1 caddy.reverse_proxy = %v, want nil", got)
	}

	if err := WriteCaddyContainers(items, nil); err != nil {
		t.Fatalf("WriteCaddyContainers with nil writer returned error: %v", err)
	}
}
