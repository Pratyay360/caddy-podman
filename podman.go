package caddypodman

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Pratyay360/caddy-podman/querry"
	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig"
	"github.com/caddyserver/caddy/v2/caddyconfig/caddyfile"
	"github.com/caddyserver/caddy/v2/caddyconfig/httpcaddyfile"
	"go.uber.org/zap"
)

const (
	defaultDebounceDelay   = 100 * time.Millisecond
	defaultReconnectDelay  = 2 * time.Second
)

var (
	lastLoadedMu   sync.Mutex
	lastLoadedJSON []byte
	loadExecMu     sync.Mutex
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

	ctx    caddy.Context
	logger *zap.Logger

	cancel  context.CancelFunc
	runtime *podmanRuntime

	// Optional hooks for testing.
	discoverFn     func(context.Context, string, string) ([]querry.CaddyContainer, error)
	watchFn        func(context.Context, string, func()) error
	loadFn         func([]byte, bool) error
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

	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		p.run(runCtx)
	}()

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

func (p *Podman) run(ctx context.Context) {
	if err := p.syncOnce(ctx); err != nil && ctx.Err() == nil && p.logger != nil {
		p.logger.Warn("initial podman sync failed", zap.Error(err))
	}

	triggerCh := make(chan struct{}, 1)
	trigger := func() {
		select {
		case triggerCh <- struct{}{}:
		default:
		}
	}

	watch := p.watchFn
	if watch == nil {
		watch = querry.WatchContainerEvents
	}

	reconnectDelay := p.reconnectDelay
	if reconnectDelay <= 0 {
		reconnectDelay = defaultReconnectDelay
	}

	rt := p.ensureRuntime()
	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		for {
			if ctx.Err() != nil {
				return
			}
			err := watch(ctx, p.effectiveSocket(), trigger)
			if ctx.Err() != nil {
				return
			}
			if err != nil && p.logger != nil {
				p.logger.Warn("podman event stream disconnected, reconnecting", zap.Error(err))
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(reconnectDelay):
				// Re-sync after reconnect in case events were missed while disconnected.
				trigger()
			}
		}
	}()

	debounce := p.debounceDelay
	if debounce <= 0 {
		debounce = defaultDebounceDelay
	}

	var timer *time.Timer
	var timerCh <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return
		case <-triggerCh:
			if timer == nil {
				timer = time.NewTimer(debounce)
			} else {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(debounce)
			}
			timerCh = timer.C
		case <-timerCh:
			timerCh = nil
			if err := p.syncOnce(ctx); err != nil && ctx.Err() == nil && p.logger != nil {
				p.logger.Warn("podman sync failed", zap.Error(err))
			}
		}
	}
}

func (p *Podman) syncOnce(ctx context.Context) error {
	discover := p.discoverFn
	if discover == nil {
		discover = querry.DiscoverCaddyContainers
	}

	containers, err := discover(ctx, p.effectiveSocket(), p.effectiveLabelPrefix())
	if err != nil {
		return err
	}

	caddyfileText, err := GenerateCaddyfile(containers, GeneratorOptions{
		LabelPrefix:     p.effectiveLabelPrefix(),
		Network:         p.Network,
		PreferHostPorts: p.PreferHostPorts,
	})
	if err != nil {
		return err
	}

	cfgJSON, err := p.buildConfigJSON(caddyfileText)
	if err != nil {
		return err
	}

	return p.applyConfig(cfgJSON, caddyfileText, len(containers))
}

func (p *Podman) buildConfigJSON(caddyfileText string) ([]byte, error) {
	var cfg caddy.Config

	if strings.TrimSpace(caddyfileText) != "" {
		adapter := caddyconfig.GetAdapter("caddyfile")
		if adapter == nil {
			return nil, fmt.Errorf("caddyfile config adapter not registered")
		}

		adapted, warnings, err := adapter.Adapt([]byte(caddyfileText), nil)
		if err != nil {
			return nil, fmt.Errorf("adapting generated Caddyfile: %w", err)
		}
		for _, w := range warnings {
			if p.logger != nil {
				p.logger.Warn("caddyfile adapter warning",
					zap.String("directive", w.Directive),
					zap.String("message", w.Message),
				)
			}
		}

		if err := json.Unmarshal(adapted, &cfg); err != nil {
			return nil, fmt.Errorf("unmarshaling adapted Caddy config: %w", err)
		}
	}

	if cfg.AppsRaw == nil {
		cfg.AppsRaw = make(caddy.ModuleMap)
	}
	cfg.AppsRaw["podman"] = caddyconfig.JSON(p, nil)

	cfgJSON, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("marshaling Caddy config: %w", err)
	}
	return cfgJSON, nil
}

func (p *Podman) applyConfig(cfgJSON []byte, caddyfileText string, containerCount int) error {
	load := p.loadFn
	useGlobalTracker := load == nil
	if load == nil {
		load = caddy.Load
	}

	rt := p.ensureRuntime()
	mu := &rt.instanceLastMu
	lastPtr := &rt.instanceLastJSON
	if useGlobalTracker {
		mu = &lastLoadedMu
		lastPtr = &lastLoadedJSON
	}

	mu.Lock()
	prev := *lastPtr
	if bytes.Equal(prev, cfgJSON) {
		mu.Unlock()
		return nil
	}
	// On initial startup with zero labeled containers, skip reloading an empty
	// config so any initial admin/logging settings remain untouched.
	if prev == nil && strings.TrimSpace(caddyfileText) == "" {
		*lastPtr = append([]byte(nil), cfgJSON...)
		mu.Unlock()
		return nil
	}
	*lastPtr = append([]byte(nil), cfgJSON...)
	mu.Unlock()

	if p.logger != nil {
		p.logger.Info("loading Caddy config from Podman labels",
			zap.Int("containers", containerCount),
			zap.String("caddyfile", caddyfileText),
		)
	}

	// Run load asynchronously outside the wg-tracked run goroutine: caddy.Load
	// synchronously calls Stop() on the previous Podman app (which waits on wg),
	// so invoking caddy.Load directly inside run() would self-deadlock.
	go func() {
		loadExecMu.Lock()
		defer loadExecMu.Unlock()

		if err := load(cfgJSON, false); err != nil {
			mu.Lock()
			if bytes.Equal(*lastPtr, cfgJSON) {
				*lastPtr = prev
			}
			mu.Unlock()
			if p.logger != nil {
				p.logger.Error("reloading Caddy config failed", zap.Error(err))
			}
		}
	}()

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
			if !d.Args(&p.Socket) || d.NextArg() {
				return d.ArgErr()
			}
		case "network":
			if !d.Args(&p.Network) || d.NextArg() {
				return d.ArgErr()
			}
		case "prefer_host_ports":
			if d.NextArg() {
				return d.ArgErr()
			}
			p.PreferHostPorts = true
		case "label_prefix":
			if !d.Args(&p.LabelPrefix) || d.NextArg() {
				return d.ArgErr()
			}
		default:
			return d.Errf("unrecognized podman option %q", d.Val())
		}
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

// Interface guards.
var (
	_ caddy.Module          = (*Podman)(nil)
	_ caddy.Provisioner     = (*Podman)(nil)
	_ caddy.App             = (*Podman)(nil)
	_ caddyfile.Unmarshaler = (*Podman)(nil)
)
