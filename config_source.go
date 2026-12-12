package caddypodman

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig"
)

type baseConfigSource struct {
	isCaddyfile bool
	filename    string
	raw         []byte
	cfg         *caddy.Config
}

func (p *Podman) loadBaseConfigSource() (*baseConfigSource, error) {
	file := strings.TrimSpace(p.ConfigFile)
	adapter := strings.TrimSpace(p.ConfigAdapter)
	explicit := file != ""

	if !explicit {
		args := p.startupArgs
		if args == nil {
			args = os.Args
		}
		file, adapter = detectStartupConfigFromArgs(args, os.Stat)
		if file == "" {
			return nil, nil
		}
	}

	raw, err := os.ReadFile(file)
	if err != nil {
		if !explicit && errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading base config %q: %w", file, err)
	}

	if isCaddyfileSource(file, adapter) {
		return &baseConfigSource{
			isCaddyfile: true,
			filename:    file,
			raw:         raw,
		}, nil
	}

	if adapter != "" {
		cfgAdapter := caddyconfig.GetAdapter(adapter)
		if cfgAdapter == nil {
			return nil, fmt.Errorf("unrecognized config adapter %q", adapter)
		}
		adapted, warnings, err := cfgAdapter.Adapt(raw, map[string]any{"filename": file})
		if err != nil {
			return nil, fmt.Errorf("adapting base config %q with %s: %w", file, adapter, err)
		}
		p.logAdapterWarnings(warnings)
		raw = adapted
	}

	var cfg caddy.Config
	stripped := caddy.RemoveMetaFields(raw)
	if len(bytes.TrimSpace(stripped)) > 0 {
		if err := json.Unmarshal(stripped, &cfg); err != nil {
			return nil, fmt.Errorf("unmarshaling base JSON config %q: %w", file, err)
		}
	}

	return &baseConfigSource{
		filename: file,
		cfg:      &cfg,
	}, nil
}

func detectStartupConfigFromArgs(args []string, statFn func(string) (fs.FileInfo, error)) (string, string) {
	if len(args) < 2 {
		return "", ""
	}

	subcmdIdx := -1
	for i := 1; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "-") {
			subcmdIdx = i
			break
		}
	}
	if subcmdIdx < 0 {
		return "", ""
	}
	subcmd := args[subcmdIdx]
	if subcmd != "run" && subcmd != "start" {
		return "", ""
	}

	var configFile string
	var adapter string
	var resumed bool

	for i := subcmdIdx + 1; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if val, nextIdx, ok := parseFlagValue(args, i, "--config", "-config", "-c"); ok {
			configFile = val
			i = nextIdx
			continue
		}
		if val, nextIdx, ok := parseFlagValue(args, i, "--adapter", "-adapter", "-a"); ok {
			adapter = val
			i = nextIdx
			continue
		}
		if arg == "--resume" || arg == "-resume" || arg == "-r" {
			resumed = true
		}
	}

	if configFile == "-" {
		return "", ""
	}
	if resumed && caddy.ConfigAutosavePath != "" {
		if _, err := statFn(caddy.ConfigAutosavePath); err == nil {
			return caddy.ConfigAutosavePath, ""
		}
	}
	if configFile != "" {
		return configFile, adapter
	}
	if adapter == "" {
		if _, err := statFn("Caddyfile"); err == nil {
			return "Caddyfile", "caddyfile"
		}
	}
	return "", ""
}

func parseFlagValue(args []string, idx int, names ...string) (string, int, bool) {
	arg := args[idx]
	for _, name := range names {
		if arg == name {
			if idx+1 < len(args) {
				return args[idx+1], idx + 1, true
			}
			return "", idx, true
		}
		if val, ok := strings.CutPrefix(arg, name+"="); ok {
			return val, idx, true
		}
	}
	return "", idx, false
}

func isCaddyfileSource(configFile, adapterName string) bool {
	if adapterName == "caddyfile" {
		return true
	}
	if adapterName != "" {
		return false
	}
	baseConfig := strings.ToLower(filepath.Base(configFile))
	if filepath.Ext(baseConfig) == ".json" {
		return false
	}
	return strings.HasPrefix(baseConfig, "caddyfile") || strings.HasSuffix(baseConfig, ".caddyfile")
}
