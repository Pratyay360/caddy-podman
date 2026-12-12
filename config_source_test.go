package caddypodman

import (
	"io/fs"
	"testing"
)

func TestDetectStartupConfigFromArgs(t *testing.T) {
	noStat := func(string) (fs.FileInfo, error) { return nil, fs.ErrNotExist }
	hasCaddyfile := func(p string) (fs.FileInfo, error) {
		if p == "Caddyfile" {
			return nil, nil
		}
		return nil, fs.ErrNotExist
	}

	tests := []struct {
		name        string
		args        []string
		statFn      func(string) (fs.FileInfo, error)
		wantFile    string
		wantAdapter string
	}{
		{
			name:     "test binary args ignored",
			args:     []string{"/tmp/pkg.test", "-test.v=true"},
			statFn:   hasCaddyfile,
			wantFile: "",
		},
		{
			name:     "caddy run --config Caddyfile",
			args:     []string{"caddy", "run", "--config", "/etc/caddy/Caddyfile"},
			statFn:   noStat,
			wantFile: "/etc/caddy/Caddyfile",
		},
		{
			name:     "caddy start -c caddy.json",
			args:     []string{"caddy", "start", "-c", "/etc/caddy/caddy.json"},
			statFn:   noStat,
			wantFile: "/etc/caddy/caddy.json",
		},
		{
			name:        "caddy run --config=custom --adapter=caddyfile",
			args:        []string{"caddy", "run", "--config=/etc/caddy/custom.conf", "--adapter=caddyfile"},
			statFn:      noStat,
			wantFile:    "/etc/caddy/custom.conf",
			wantAdapter: "caddyfile",
		},
		{
			name:        "caddy run adjacent Caddyfile",
			args:        []string{"caddy", "run"},
			statFn:      hasCaddyfile,
			wantFile:    "Caddyfile",
			wantAdapter: "caddyfile",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotFile, gotAdapter := detectStartupConfigFromArgs(tc.args, tc.statFn)
			if gotFile != tc.wantFile || gotAdapter != tc.wantAdapter {
				t.Fatalf("got (%q, %q), want (%q, %q)", gotFile, gotAdapter, tc.wantFile, tc.wantAdapter)
			}
		})
	}
}
