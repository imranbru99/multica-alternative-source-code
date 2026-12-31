// Package app is the board: people and agents take, do and check issues side by side.
package app

import (
	"context"
	"sync"
	"time"

	"github.com/imranbru99/multica-alternative-source-code/internal/platform"
)

type ctx = platform.Ctx

type service struct {
	a     *platform.App
	mu    sync.Mutex // one change at a time
	clock *boardClock
	saved int64
	bells *bells
}

var errNotFound = platform.ErrNotFound

func fail(s string) error { return platform.UserError(s) }

// Setup connects the modules with the platform.
func Setup(ctx context.Context, a *platform.App) error {
	s, err := start(a)
	if err != nil {
		return err
	}
	a.Every(ctx, time.Second, func(context.Context) { s.tick() })
	a.Every(ctx, 5*time.Second, func(context.Context) { s.saveClock() })
	a.Every(ctx, 10*time.Minute, func(context.Context) { s.tidy() })
	if a.Cfg.Demo {
		go s.playDemo(ctx)
	}
	return nil
}

// start opens the tables and adds pages and interfaces.
func start(a *platform.App) (*service, error) {
	s, err := open(a)
	if err != nil {
		return nil, err
	}
	for _, rs := range s.resources() {
		if err := a.AddResource(rs); err != nil {
			return nil, err
		}
	}
	if _, err := a.DB.Exec(triggers); err != nil {
		return nil, err
	}
	a.Dashboard, a.Starter = s.dashboard, s.starter
	s.agentAPI()
	s.pages()
	return s, nil
}

func open(a *platform.App) (*service, error) {
	if _, err := a.DB.Exec(tables); err != nil {
		return nil, err
	}
	s := &service{a: a, bells: &bells{m: map[int64]chan struct{}{}}}
	return s, s.openClock()
}

// starter gives a new workspace something to begin with.
func (s *service) starter(ws, owner int64) error {
	return s.change(func(t *store) error {
		now := platform.Now()
		t.insert("boards", Row{"workspace_id": ws})
		base := func(r Row) Row {
			r["workspace_id"], r["created_by"], r["created_at"] = ws, owner, now
			return r
		}
		task := t.insert("kinds", base(Row{"name": "Task", "done_when": "The result is described so that others can use it", "checked": 1}))
		t.insert("kinds", base(Row{"name": "Note", "done_when": "", "checked": 0}))
		p := t.insert("projects", Row{"workspace_id": ws, "key": "TEAM", "name": "Team", "about": "The first project. Everybody in the workspace sees it.", "lead_id": owner, "created_at": now})
		_, err := s.create(t, ws, draft{Project: p, Kind: task, Title: "Invite somebody who checks the work", Body: "Whoever has done an issue cannot check it. So a team needs at least two: two people, or one person and one agent.", State: "ready", Priority: 3}, who{user: owner})
		return err
	})
}

// tidy removes what nobody needs any more.
func (s *service) tidy() {
	_ = s.change(func(t *store) error {
		t.run("DELETE FROM replies WHERE created_at<?", platform.Now()-30*86400)
		t.run("DELETE FROM imports WHERE created_at<?", platform.Now()-30*86400)
		t.run("DELETE FROM inbox WHERE done_at>0 AND done_at<?", platform.Now()-60*86400)
		return nil
	})
}

// bells wake waiting requests of an agent.
type bells struct {
	mu sync.Mutex
	m  map[int64]chan struct{}
	n  map[int64]int
}

func (b *bells) of(agent int64) <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.m[agent] == nil {
		b.m[agent] = make(chan struct{})
	}
	return b.m[agent]
}

func (b *bells) ring(ids map[int64]bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id := range ids {
		if c := b.m[id]; c != nil {
			close(c)
			delete(b.m, id)
		}
	}
}

// enter counts waiting requests and refuses more than ten for one agent.
func (b *bells) enter(agent int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.n == nil {
		b.n = map[int64]int{}
	}
	if b.n[agent] >= 10 {
		return false
	}
	b.n[agent]++
	return true
}

func (b *bells) leave(agent int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.n[agent]--; b.n[agent] <= 0 {
		delete(b.n, agent)
	}
}
