// Package caddypodman provides a Caddy v2 app module that discovers Podman
// containers with Caddy labels and dynamically updates Caddy's configuration.
package caddypodman

import (
	"context"
	"sync"
	"time"

	"github.com/Pratyay360/caddy-podman/querry"
	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig/caddyfile"
	"github.com/caddyserver/caddy/v2/caddyconfig/httpcaddyfile"
	"go.uber.org/zap"
)

const (
	defaultDebounceDelay  = 100 * time.Millisecond
	defaultReconnectDelay = 2 * time.Second
)

func init() {
	caddy.RegisterModule(Podman{})
	httpcaddyfile.RegisterGlobalOption("podman", parsePodmanApp)
}

type podmanRuntime struct {
	wg               sync.WaitGroup
	instanceLastMu   sync.Mutex
	instanceLastJSON []byte
}

// Podman discovers Podman containers exposing Caddy labels and dynamically
// generates and reloads Caddy configuration from those labels.
type Podman struct {
	// Socket is the Podman API socket URI. If empty, the rootless
	// Podman socket for the current user is used.
	Socket string `json:"socket,omitempty"`

	// Network selects the Podman network name when resolving container IPs.
	// Can be overridden per container via the "<label_prefix>.network" label.
	Network string `json:"network,omitempty"`

	// PreferHostPorts resolves upstreams to published host ports (HostIP:HostPort)
	// before container bridge IPs.
	PreferHostPorts bool `json:"prefer_host_ports,omitempty"`

	// LabelPrefix sets the label prefix to inspect (defaults to "caddy").
	LabelPrefix string `json:"label_prefix,omitempty"`

	// ConfigFile optionally sets the path to a base Caddyfile or caddy.json
	// whose global options, TLS settings, and static routes are preserved and
	// merged with container-generated configuration. When empty, caddy-podman
	// checks the startup --config file (or adjacent Caddyfile) if present.
	ConfigFile string `json:"config_file,omitempty"`

	// ConfigAdapter optionally specifies the Caddy config adapter name for
	// ConfigFile (such as "caddyfile").
	ConfigAdapter string `json:"config_adapter,omitempty"`

	ctx    caddy.Context
	logger *zap.Logger

	cancel  context.CancelFunc
	runtime *podmanRuntime

	// Optional hooks for testing.
	discoverFn     func(context.Context, string, string) ([]querry.CaddyContainer, error)
	watchFn        func(context.Context, string, func()) error
	loadFn         func([]byte, bool) error
	startupArgs    []string
	debounceDelay  time.Duration
	reconnectDelay time.Duration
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
	p.logger = ctx.Logger()
	return nil
}

func (p *Podman) ensureRuntime() *podmanRuntime {
	if p.runtime == nil {
		p.runtime = &podmanRuntime{}
	}
	return p.runtime
}

// Start implements caddy.App.
func (p *Podman) Start() error {
	rt := p.ensureRuntime()
	parentCtx := context.Background()
	if p.ctx.Context != nil {
		parentCtx = p.ctx.Context
	}

	runCtx, cancel := context.WithCancel(parentCtx)
	p.cancel = cancel

	rt.wg.Go(func() {
		p.run(runCtx)
	})

	return nil
}

// Stop implements caddy.App.
func (p *Podman) Stop() error {
	if p.cancel != nil {
		p.cancel()
	}
	if p.runtime != nil {
		p.runtime.wg.Wait()
	}
	return nil
}

func (p *Podman) effectiveSocket() string {
	if p.Socket != "" {
		return p.Socket
	}
	return querry.DefaultPodmanSocket()
}

func (p *Podman) effectiveLabelPrefix() string {
	if p.LabelPrefix != "" {
		return p.LabelPrefix
	}
	return querry.CaddyLabel
}

// Interface guards.
var (
	_ caddy.Module          = (*Podman)(nil)
	_ caddy.Provisioner     = (*Podman)(nil)
	_ caddy.App             = (*Podman)(nil)
	_ caddyfile.Unmarshaler = (*Podman)(nil)
)
