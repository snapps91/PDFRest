// Copyright 2026 - Giacomo Failla <failla.giacomo@gmail.com>
// MIT License. See LICENSE file for details.

package main

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Only idle browser connections are cached. Each document gets its own profile.
type sessionPool struct {
	mu         sync.Mutex
	size       int
	idle       []*cdpClient
	endpoint   string
	generation uint64
}

func newSessionPool(size int) *sessionPool { return &sessionPool{size: size} }

type cdpSession struct {
	client               *cdpClient
	sessionID, contextID string
	generation           uint64
}

func (p *sessionPool) acquire(ctx context.Context, endpoint string, cfg config) (*cdpSession, error) {
	if !browserEndpoint(endpoint) {
		return nil, errors.New("browser websocket required")
	}
	p.mu.Lock()
	var stale []*cdpClient
	if p.endpoint != endpoint {
		stale, p.idle = p.idle, nil
		p.endpoint = endpoint
		p.generation++
	}
	s := &cdpSession{generation: p.generation}
	if n := len(p.idle); n > 0 {
		s.client = p.idle[n-1]
		p.idle[n-1] = nil
		p.idle = p.idle[:n-1]
	}
	p.mu.Unlock()
	closeClients(stale)
	if s.client == nil {
		client, err := newCDPClient(ctx, endpoint)
		if err != nil {
			return nil, err
		}
		s.client = client
	}
	params := map[string]any{"disposeOnDetach": true}
	if !cfg.AllowNetwork {
		// Route even loopback through a non-resolving proxy, including child targets.
		params["proxyServer"] = "http://offline.invalid:80"
		params["proxyBypassList"] = "<-loopback>"
	}
	var result struct {
		ID string `json:"browserContextId"`
	}
	if err := s.client.Call(ctx, "", "Target.createBrowserContext", params, &result); err != nil || result.ID == "" {
		_ = s.client.Close()
		if err == nil {
			err = errors.New("missing browser context")
		}
		return nil, err
	}
	s.contextID = result.ID
	id, err := openTargetSession(ctx, s.client, s.contextID)
	if err != nil {
		p.release(s, false)
		return nil, err
	}
	s.sessionID = id
	return s, nil
}

// Disposing the context also closes its targets, including partially attached ones.
// A broken connection triggers Chrome's disposeOnDetach fallback.
func (p *sessionPool) release(s *cdpSession, reuse bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.client.Call(ctx, "", "Target.disposeBrowserContext", map[string]any{"browserContextId": s.contextID}, nil); err != nil {
		Warnf("could not dispose browser context, dropping connection")
		reuse = false
	}
	if reuse {
		p.mu.Lock()
		if s.generation == p.generation && len(p.idle) < p.size {
			p.idle = append(p.idle, s.client)
			p.mu.Unlock()
			return
		}
		p.mu.Unlock()
	}
	_ = s.client.Close()
}

func closeClients(clients []*cdpClient) {
	for _, client := range clients {
		_ = client.Close()
	}
}

func (p *sessionPool) close() {
	p.mu.Lock()
	stale := p.idle
	p.idle = nil
	p.generation++
	p.mu.Unlock()
	closeClients(stale)
}
