package caddypodman

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/Pratyay360/caddy-podman/querry"
	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig"
	"github.com/caddyserver/caddy/v2/caddyconfig/caddyfile"
	"github.com/caddyserver/caddy/v2/caddyconfig/httpcaddyfile"
	"go.uber.org/zap"
)

func (p *Podman) adaptCaddyfileToConfig(caddyfileText, filename string) (*caddy.Config, error) {
	var cfg caddy.Config
	if strings.TrimSpace(caddyfileText) == "" {
		return &cfg, nil
	}

	adapter := caddyconfig.GetAdapter("caddyfile")
	if adapter == nil {
		return nil, fmt.Errorf("caddyfile config adapter not registered")
	}

	var opts map[string]any
	if filename != "" {
		opts = map[string]any{"filename": filename}
	}

	adapted, warnings, err := adapter.Adapt([]byte(caddyfileText), opts)
	if err != nil {
		return nil, fmt.Errorf("adapting Caddyfile: %w", err)
	}
	p.logAdapterWarnings(warnings)

	if err := json.Unmarshal(adapted, &cfg); err != nil {
		return nil, fmt.Errorf("unmarshaling adapted Caddy config: %w", err)
	}
	return &cfg, nil
}

func (p *Podman) logAdapterWarnings(warnings []caddyconfig.Warning) {
	if p.logger == nil {
		return
	}
	for _, w := range warnings {
		p.logger.Warn("caddyfile adapter warning",
			zap.String("directive", w.Directive),
			zap.String("message", w.Message),
		)
	}
}

// UnmarshalCaddyfile implements caddyfile.Unmarshaler. Syntax:
//
//	podman [<socket>]
//
// or:
//
//	podman {
//	    socket <socket>
//	    network <name>
//	    prefer_host_ports
//	    label_prefix <prefix>
//	    config_file <path>
//	    config_adapter <adapter>
//	}
func (p *Podman) UnmarshalCaddyfile(d *caddyfile.Dispenser) error {
	d.Next() // consume option name

	if d.NextArg() {
		p.Socket = d.Val()
		if d.NextArg() {
			return d.ArgErr()
		}
		if d.NextBlock(0) {
			return d.Err("cannot specify both an inline socket argument and a block")
		}
		return nil
	}

	for d.NextBlock(0) {
		switch d.Val() {
		case "socket":
			if err := parseSingleStringArg(d, &p.Socket); err != nil {
				return err
			}
		case "network":
			if err := parseSingleStringArg(d, &p.Network); err != nil {
				return err
			}
		case "prefer_host_ports":
			if d.NextArg() {
				return d.ArgErr()
			}
			p.PreferHostPorts = true
		case "label_prefix":
			if err := parseSingleStringArg(d, &p.LabelPrefix); err != nil {
				return err
			}
		case "config_file":
			if err := parseSingleStringArg(d, &p.ConfigFile); err != nil {
				return err
			}
		case "caddyfile":
			if err := parseSingleStringArg(d, &p.ConfigFile); err != nil {
				return err
			}
			if p.ConfigAdapter == "" {
				p.ConfigAdapter = "caddyfile"
			}
		case "config_adapter":
			if err := parseSingleStringArg(d, &p.ConfigAdapter); err != nil {
				return err
			}
		default:
			return d.Errf("unrecognized podman option %q", d.Val())
		}
	}

	return nil
}

func parseSingleStringArg(d *caddyfile.Dispenser, dst *string) error {
	if !d.Args(dst) || d.NextArg() {
		return d.ArgErr()
	}
	return nil
}

func parsePodmanApp(d *caddyfile.Dispenser, _ any) (any, error) {
	p := new(Podman)
	if err := p.UnmarshalCaddyfile(d); err != nil {
		return nil, err
	}
	return httpcaddyfile.App{
		Name:  "podman",
		Value: caddyconfig.JSON(p, nil),
	}, nil
}

// PodmanHandler scans Podman for containers with Caddy labels.
func PodmanHandler(c *caddy.Context) error {
	ctx := context.Background()
	if c != nil && c.Context != nil {
		ctx = c.Context
	}

	return querry.PrintCaddyContainers(ctx, querry.DefaultPodmanSocket(), os.Stdout)
}
