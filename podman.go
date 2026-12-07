package caddypodman

import (
	"context"
	"os"

	"github.com/Pratyay360/caddy-podman/querry"
	"github.com/caddyserver/caddy/v2"
)

func init() {
	caddy.RegisterModule(Podman{})
}

// Podman discovers Podman containers exposing Caddy configuration labels.
type Podman struct {
	// Socket is the Podman API socket URI. If empty, the rootless
	// Podman socket for the current user is used.
	Socket string `json:"socket,omitempty"`

	ctx caddy.Context
}

// CaddyModule returns the Caddy module information.
func (Podman) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{
		ID:  "podman",
		New: func() caddy.Module { return new(Podman) },
	}
}

// Provision implements caddy.Provisioner.
func (p *Podman) Provision(ctx caddy.Context) error {
	p.ctx = ctx
	if p.Socket == "" {
		p.Socket = querry.DefaultPodmanSocket()
	}
	return nil
}

// Start implements caddy.App.
func (p *Podman) Start() error {
	ctx := p.ctx.Context
	if ctx == nil {
		ctx = context.Background()
	}

	socket := p.Socket
	if socket == "" {
		socket = querry.DefaultPodmanSocket()
	}

	return querry.PrintCaddyContainers(ctx, socket, os.Stdout)
}

// Stop implements caddy.App.
func (p *Podman) Stop() error {
	return nil
}

// PodmanHandler scans Podman for containers with Caddy labels.
func PodmanHandler(c *caddy.Context) error {
	ctx := context.Background()
	if c != nil && c.Context != nil {
		ctx = c.Context
	}

	return querry.PrintCaddyContainers(ctx, querry.DefaultPodmanSocket(), os.Stdout)
}

// Interface guards.
var (
	_ caddy.Module      = (*Podman)(nil)
	_ caddy.Provisioner = (*Podman)(nil)
	_ caddy.App         = (*Podman)(nil)
)
