package main

import "sync"

// vlcGate remembers which playback session currently owns the libvlc player so
// a delayed seek from a track the user already skipped cannot move the next one.
type vlcGate struct {
	mu      sync.Mutex
	cur     string
	loadGen uint64
}

func (g *vlcGate) set(id string) {
	g.mu.Lock()
	g.cur = id
	g.loadGen++
	g.mu.Unlock()
}

func (g *vlcGate) clear() { g.set("") }

func (g *vlcGate) beginLoad() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.loadGen++
	return g.loadGen
}

func (g *vlcGate) load(gen uint64, id string, attach func() error) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.loadGen != gen {
		return false, nil
	}
	if err := attach(); err != nil {
		return true, err
	}
	g.cur = id
	return true, nil
}

func (g *vlcGate) stop(stop func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cur = ""
	g.loadGen++
	if stop != nil {
		stop()
	}
}

// owns reports whether id may drive the player. An empty id is rejected: every
// caller of /vlc/seek supplies the session it was started for.
func (g *vlcGate) owns(id string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return id != "" && id == g.cur
}
