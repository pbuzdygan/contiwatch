package server

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

var (
	errAgentSelfUpdating = errors.New("agent self-update in progress; retry Compose after the agent is available")
	errAgentComposeBusy  = errors.New("Compose operations are running; retry agent update after they finish")
)

type agentComposeGate struct {
	mu       sync.Mutex
	active   int
	updating bool
}

func (g *agentComposeGate) reserveCompose() (func(), error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.updating {
		return nil, errAgentSelfUpdating
	}
	g.active++
	return func() {
		g.mu.Lock()
		g.active--
		g.mu.Unlock()
	}, nil
}

func (g *agentComposeGate) reserveUpdate() (func(), error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.updating {
		return nil, errAgentSelfUpdating
	}
	if g.active != 0 {
		return nil, errAgentComposeBusy
	}
	g.updating = true
	return func() {
		g.mu.Lock()
		g.updating = false
		g.mu.Unlock()
	}, nil
}

func (s *Server) scheduleAgentSelfUpdate(ctx context.Context, containerID string) error {
	release, err := s.agentCompose.reserveUpdate()
	if err != nil {
		return err
	}
	helperID, err := s.watcher.StartSelfUpdateHelper(ctx, containerID, func(level, message string) {
		s.addLog(level, fmt.Sprintf("self-update helper: %s", message))
	})
	if helperID == "" {
		release()
	} else {
		// The helper can stop the agent after the scheduling request has returned.
		go func() {
			defer release()
			s.watcher.WaitForSelfUpdateHelper(helperID, err != nil)
		}()
	}
	return err
}

func isAgentSelfUpdateConflict(err error) bool {
	return errors.Is(err, errAgentComposeBusy) || errors.Is(err, errAgentSelfUpdating)
}
