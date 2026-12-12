package caddypodman

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Pratyay360/caddy-podman/querry"
	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig"
	"go.uber.org/zap"
)

var (
	lastLoadedMu   sync.Mutex
	lastLoadedJSON []byte
	loadExecMu     sync.Mutex
)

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

	p.startEventWatcher(ctx, trigger)
	p.runDebounceLoop(ctx, triggerCh)
}

func (p *Podman) startEventWatcher(ctx context.Context, trigger func()) {
	watch := p.watchFn
	if watch == nil {
		watch = querry.WatchContainerEvents
	}

	reconnectDelay := p.reconnectDelay
	if reconnectDelay <= 0 {
		reconnectDelay = defaultReconnectDelay
	}

	rt := p.ensureRuntime()
	rt.wg.Go(func() {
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
	})
}

func (p *Podman) runDebounceLoop(ctx context.Context, triggerCh <-chan struct{}) {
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
	base, err := p.loadBaseConfigSource()
	if err != nil {
		return nil, err
	}

	var cfg *caddy.Config

	switch {
	case base != nil && base.isCaddyfile:
		combined := mergeCaddyfiles(string(base.raw), caddyfileText)
		cfg, err = p.adaptCaddyfileToConfig(combined, base.filename)
		if err != nil {
			return nil, err
		}
	case base != nil && base.cfg != nil:
		labelsCfg, err := p.adaptCaddyfileToConfig(caddyfileText, "")
		if err != nil {
			return nil, err
		}
		cfg, err = mergeCaddyConfigs(base.cfg, labelsCfg)
		if err != nil {
			return nil, err
		}
	default:
		cfg, err = p.adaptCaddyfileToConfig(caddyfileText, "")
		if err != nil {
			return nil, err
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
	// On initial startup with zero labeled containers, skip reloading so
	// Caddy's just-loaded initial config remains untouched.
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
