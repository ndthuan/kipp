package enginepool

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/ndthuan/kipp/internal/engine/docker"
)

var errUnreachable = errors.New("the engine could not be reached")

const probeTimeout = 15 * time.Second

// Run probes every engine that is enabled, runs a container or is yet to
// be swept, once each Probe and at once when Wake asks, until ctx ends. A
// probe of one engine never waits for another's.
func (p *Pool) Run(ctx context.Context) {
	t := time.NewTicker(p.o.Probe)
	defer t.Stop()
	for {
		p.probeAll(ctx)
		select {
		case <-ctx.Done():
			p.closeAll()
			return
		case <-t.C:
		case <-p.wake:
		}
	}
}

func (p *Pool) probeAll(ctx context.Context) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, en := range p.engines {
		switch {
		case !en.e.Enabled && !en.sweep && en.running() == 0:
		case en.probing:
			en.again = true
		default:
			en.probing = true
			go p.probe(ctx, en)
		}
	}
}

func (p *Pool) probe(ctx context.Context, en *engine) {
	defer p.probed(en)
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	client, err := p.client(pctx, en)
	var v docker.Version
	if err == nil {
		v, err = client.Version(pctx)
	}
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		p.unreachable(en, err)
		return
	}
	p.mu.Lock()
	if !en.reachable {
		en.since = p.o.Now()
		p.o.Log.Info("engine reachable", "engine", en.e.Name, "version", v.Version, "arch", v.Arch)
	}
	en.reachable, en.probed, en.failures, en.lastErr = true, true, 0, ""
	en.os, en.arch, en.version = v.Os, v.Arch, v.Version
	p.mu.Unlock()
	if p.reap(pctx, en, client) {
		p.mu.Lock()
		p.retire(en)
		p.mu.Unlock()
	}
}

func (p *Pool) probed(en *engine) {
	p.mu.Lock()
	again := en.again
	en.probing, en.again = false, false
	p.mu.Unlock()
	if again {
		p.Wake()
	}
}

func (p *Pool) unreachable(en *engine, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	en.closeClient()
	if en.reachable || !en.probed {
		en.since = p.o.Now()
		p.o.Log.Warn("engine unreachable", "engine", en.e.Name, "err", err)
	}
	en.reachable, en.probed, en.lastErr = false, true, err.Error()
	if en.failures++; en.failures < Unreachable {
		return
	}
	for k, c := range en.containers {
		delete(en.containers, k)
		go p.o.Hub.Revoke(c.who(), errUnreachable)
	}
	p.retire(en)
}

func (p *Pool) reap(ctx context.Context, en *engine, client *docker.Client) bool {
	list, err := client.List(ctx, LabelServer+"="+p.o.ServerID)
	if err != nil {
		p.o.Log.Warn("listing an engine's containers", "engine", en.e.Name, "err", err)
		return false
	}
	clean := true
	for _, c := range list {
		if p.owned(en, c.Labels[LabelBuild]) {
			continue
		}
		p.o.Log.Info("removing a container no build runs", "engine", en.e.Name, "container", c.ID, "build", c.Labels[LabelBuild])
		clean = p.remove(en, client, &container{id: c.ID}) && clean
	}
	return clean
}

func (p *Pool) owned(en *engine, build string) bool {
	id, err := strconv.ParseInt(build, 10, 64)
	if err != nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pending[id] > 0 {
		return true
	}
	for k := range en.containers {
		if k.build == id {
			return true
		}
	}
	return false
}

func (p *Pool) closeAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, en := range p.engines {
		en.closeClient()
	}
}
