package ops

import (
	"context"
	"sync"
)

// PauseGate lets running operations block at safe checkpoints while paused.
type PauseGate struct {
	mu     sync.Mutex
	paused bool
	resume chan struct{}
}

// NewPauseGate returns an unpaused gate.
func NewPauseGate() *PauseGate {
	return &PauseGate{resume: make(chan struct{})}
}

// SetPaused pauses or resumes the gate.
func (g *PauseGate) SetPaused(paused bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.paused == paused {
		return
	}
	g.paused = paused
	if !paused {
		close(g.resume)
		g.resume = make(chan struct{})
	}
}

// Paused reports whether the gate is currently paused.
func (g *PauseGate) Paused() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.paused
}

// Wait blocks while the gate is paused; it returns ctx.Err() if canceled while waiting.
func (g *PauseGate) Wait(ctx context.Context) error {
	for {
		g.mu.Lock()
		if !g.paused {
			g.mu.Unlock()
			return nil
		}
		ch := g.resume
		g.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
