package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/imranbru99/multica-alternative-source-code/evener"
	"github.com/imranbru99/multica-alternative-source-code/internal/platform"
	"github.com/imranbru99/multica-alternative-source-code/web"
)

type bench struct {
	*testing.T
	dir                                       string
	a                                         *platform.App
	s                                         *service
	web                                       *httptest.Server
	ws, owner, manager, editor, viewer, other int64
	open_, private                            int64 // projects
	task, note                                int64 // kinds
}

// open starts the board on a folder; called again on the same folder it is a restart.
func (b *bench) open() {
	b.Helper()
	a, err := platform.New(platform.Config{DataDir: b.dir, Secret: strings.Repeat("s", 32), BaseURL: "http://x"}, Brand, web.FS)
	b.must(err)
	s, err := start(a)
	b.must(err)
	b.a, b.s, b.web = a, s, httptest.NewServer(a.Handler())
	w, d := b.web, a.DB
	b.Cleanup(func() { w.Close(); _ = d.Close() })
}

func (b *bench) restart() {
	b.Helper()
	b.s.saveClock()
	b.web.Close()
	_ = b.a.DB.Close()
	b.open()
}

func (b *bench) must(err error) {
	b.Helper()
	if err != nil {
		b.Fatal(err)
	}
}

func (b *bench) refused(err error, part string) {
	b.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		b.Fatalf("expected a refusal with %q, got %v", part, err)
	}
}

func (b *bench) change(f func(*store) error) error { return b.s.change(f) }

func newBench(t *testing.T) *bench {
	b := &bench{T: t, dir: t.TempDir()}
	b.open()
	user := func(n string) int64 {
		id, err := b.a.CreateUser(n, strings.ToLower(n)+"@x.test", "a-long-password-1", "user")
		b.must(err)
		return id
	}
	b.owner, b.manager, b.editor, b.viewer, b.other = user("Olivia"), user("Mahin"), user("Elena"), user("Victor"), user("Oskar")
	ws, err := b.a.CreateWorkspace("House", b.owner)
	b.must(err)
	b.ws = ws
	b.must(b.a.AddMember(ws, b.manager, "manager"))
	b.must(b.a.AddMember(ws, b.editor, "editor"))
	b.must(b.a.AddMember(ws, b.viewer, "viewer"))
	_, err = b.a.CreateWorkspace("Another", b.other)
	b.must(err)
	_, err = b.a.DB.Exec("UPDATE workspaces SET plan='large',plan_until=strftime('%s','now')+9999999")
	b.must(err)
	b.must(b.change(func(t *store) error {
		b.open_ = t.int("SELECT id FROM projects WHERE workspace_id=?", ws)
		b.private = t.insert("projects", Row{"workspace_id": ws, "key": "PRIV", "name": "Secret plans", "private": 1, "lead_id": b.manager, "created_at": 1})
		t.insert("project_people", Row{"project_id": b.private, "user_id": b.manager, "may": "write"})
		b.task = t.int("SELECT id FROM kinds WHERE workspace_id=? AND name='Task'", ws)
		b.note = t.int("SELECT id FROM kinds WHERE workspace_id=? AND name='Note'", ws)
		return nil
	}))
	return b
}

func (b *bench) agent(name string, keeper int64, more func(*profile), projects ...int64) (int64, string) {
	b.Helper()
	var id int64
	key := ""
	b.must(b.change(func(t *store) error {
		p := profile{Name: name, Keeper: keeper, AtOnce: 5, Pick: true, Hand: true, Kinds: []int64{b.task, b.note}}
		if more != nil {
			more(&p)
		}
		var err error
		if id, err = b.s.saveAgent(t, b.ws, 0, p, keeper); err != nil {
			return err
		}
		if len(projects) == 0 {
			projects = []int64{b.open_}
		}
		for _, x := range projects {
			t.insert("agent_projects", Row{"agent_id": id, "project_id": x})
		}
		key, err = t.newKey(id, "test", keeper)
		return err
	}))
	return id, key
}

func (b *bench) client(key string) *evener.Client {
	c, err := evener.New(b.web.URL, key)
	b.must(err)
	c.Patience = 0
	return c
}

func (b *bench) issue(title string, more func(*draft)) Row {
	b.Helper()
	var i Row
	b.must(b.change(func(t *store) (err error) {
		d := draft{Project: b.open_, Kind: b.task, Title: title, State: "ready", Priority: 3}
		if more != nil {
			more(&d)
		}
		w := b.editor
		if d.Project == b.private {
			w = b.manager
		}
		i, err = b.s.create(t, b.ws, d, who{user: w})
		return err
	}))
	return i
}

func (b *bench) state(i Row) string { return b.s.read().issue(i.I("id")).S("state") }

func (b *bench) clear() { // the starter wrote an issue that would be taken first
	_, err := b.a.DB.Exec("DELETE FROM issues")
	b.must(err)
}

func (b *bench) say(c *evener.Client, step string, s evener.Step) error {
	return c.Do(context.Background(), step, s, nil)
}

func (b *bench) take(c *evener.Client, s evener.Step) *evener.Turn {
	b.Helper()
	t, err := c.Take(context.Background(), s)
	b.must(err)
	return t
}

func TestOnlyOneGetsAnIssue(t *testing.T) {
	b := newBench(t)
	b.clear()
	const agents, issues = 12, 25
	cs := []*evener.Client{}
	for n := range agents {
		_, k := b.agent(fmt.Sprintf("Agent %d", n), b.editor, func(p *profile) { p.AtOnce = 50 })
		cs = append(cs, b.client(k))
	}
	for n := range issues {
		b.issue(fmt.Sprint("Job ", n), nil)
	}
	var mu sync.Mutex
	got := map[string]int{}
	var wg sync.WaitGroup
	for _, c := range cs {
		for range 3 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					x, err := c.Take(context.Background(), evener.Step{})
					if err != nil {
						t.Error(err)
						return
					}
					if x.Issue == nil {
						return
					}
					mu.Lock()
					got[x.Issue.Key]++
					mu.Unlock()
				}
			}()
		}
	}
	wg.Wait()
	if len(got) != issues {
		t.Fatalf("%d issues were given out", len(got))
	}
	for k, n := range got {
		if n != 1 {
			t.Fatalf("%s was given to %d agents", k, n)
		}
	}
}

// The same request twice, at the same time or after a restart, has the first answer.
func TestRepeatedAndLateMessages(t *testing.T) {
	b := newBench(t)
	b.clear()
	b.issue("One", nil)
	b.issue("Two", nil)
	id, key := b.agent("Ada", b.editor, nil)
	c := b.client(key)
	ref := evener.NewRef()
	turns := make([]int64, 8)
	var wg sync.WaitGroup
	for n := range turns {
		wg.Add(1)
		go func() { defer wg.Done(); turns[n] = b.take(c, evener.Step{Ref: ref}).Turn }()
	}
	wg.Wait()
	b.restart()
	c = b.client(key)
	turns = append(turns, b.take(c, evener.Step{Ref: ref}).Turn)
	if slices.Max(turns) != slices.Min(turns) || turns[0] == 0 {
		t.Fatalf("one ref gave several turns: %v", turns)
	}
	if n := b.s.read().int("SELECT COUNT(*) FROM stints WHERE agent_id=?", id); n != 1 {
		t.Fatalf("%d stints", n)
	}
	d := evener.Step{Ref: evener.NewRef(), Turn: turns[0], Text: "Done", Evidence: []string{"seen"}}
	b.must(b.say(c, "deliver", d))
	b.restart()
	c = b.client(key)
	b.must(b.say(c, "deliver", d))
	if n := b.s.read().int("SELECT COUNT(*) FROM deliveries"); n != 1 {
		t.Fatalf("%d deliveries", n)
	}
	d.Text = "Something else"
	b.refused(b.say(c, "deliver", d), "another request")
	// what arrives after the end of the turn changes nothing
	for _, step := range []string{"beat", "ask", "put_back", "block", "deliver", "hand_over"} {
		err := b.say(c, step, evener.Step{Turn: turns[0], Text: "late", To: "Mahin", Evidence: []string{"x"}})
		if !evener.Over(err) {
			t.Fatalf("%s after the end: %v", step, err)
		}
	}
	// what was spent is booked even then
	b.refused(b.say(c, "cost", evener.Step{Turn: turns[0], Amount: "1", Text: "late"}), "over")
	b.must(b.say(c, "cost", evener.Step{Turn: turns[0], Amount: "1", Text: "late", Already: true}))
}

func (b *bench) later(secs int64) { b.s.clock.base += secs; b.s.tick() }

func TestLostConnection(t *testing.T) {
	b := newBench(t)
	b.clear()
	i := b.issue("One", nil)
	_, key := b.agent("Ada", b.editor, nil)
	c := b.client(key)
	x := b.take(c, evener.Step{})
	b.later(60)
	b.must(b.say(c, "beat", evener.Step{Turn: x.Turn}))
	b.later(60)
	if b.state(i) != "doing" {
		t.Fatal("a beat did not keep the turn")
	}
	b.restart() // the time the server is down does not count
	b.s.tick()
	if b.state(i) != "doing" {
		t.Fatal("a restart took the work away")
	}
	b.later(95)
	if b.state(i) != "ready" {
		t.Fatal("silence did not free the issue")
	}
	c = b.client(key)
	if err := b.say(c, "deliver", evener.Step{Turn: x.Turn, Text: "late", Evidence: []string{"x"}}); !evener.Over(err) {
		t.Fatal(err)
	}
	for range 2 {
		if b.take(c, evener.Step{}).Issue == nil {
			t.Fatal("the issue cannot be taken again")
		}
		b.later(95)
	}
	if b.state(i) != "waiting" {
		t.Fatal("after three losses no person was asked")
	}
	if b.s.read().int("SELECT COUNT(*) FROM asks WHERE to_user=? AND answered_at=0", b.editor) != 1 {
		t.Fatal("the question did not reach the person who answers for the agent")
	}
}

func TestClockOfTheComputer(t *testing.T) {
	b := newBench(t)
	b.clear()
	i := b.issue("One", nil)
	_, key := b.agent("Ada", b.editor, nil)
	x := b.take(b.client(key), evener.Step{})
	// the clock was an hour ahead when the work began and has been corrected since
	_, err := b.a.DB.Exec("UPDATE stints SET started_at=started_at+3600, tick=tick-40")
	b.must(err)
	b.s.tick()
	if b.state(i) != "doing" {
		t.Fatal("a corrected clock took the work away")
	}
	b.must(b.say(b.client(key), "deliver", evener.Step{Turn: x.Turn, Text: "Done", Evidence: []string{"x"}}))
	g := b.s.read().one("SELECT * FROM stints")
	if g.I("secs") < 40 || g.I("secs") > 60 || g.I("ended_at") < g.I("started_at") {
		t.Fatalf("a nonsense duration: %v", g)
	}
}

func TestNobodyChecksTheirOwnWork(t *testing.T) {
	b := newBench(t)
	b.clear()
	i := b.issue("One", nil)
	check := func(p *profile) { p.Check = true }
	ada, k1 := b.agent("Ada", b.editor, check)
	_, sister := b.agent("Sister", b.editor, check)
	_, proof := b.agent("Proof", b.manager, check)
	k2 := ""
	b.must(b.change(func(t *store) (err error) { k2, err = t.newKey(ada, "second", b.editor); return }))
	x := b.take(b.client(k1), evener.Step{})
	b.refused(b.say(b.client(k1), "deliver", evener.Step{Turn: x.Turn, Text: "Done"}), "Done means")
	if err := b.say(b.client(sister), "deliver", evener.Step{Turn: x.Turn, Text: "Done", Evidence: []string{"x"}}); err == nil {
		t.Fatal("a stranger used the turn of another agent")
	}
	b.must(b.say(b.client(k2), "deliver", evener.Step{Turn: x.Turn, Text: "Done", Evidence: []string{"seen"}})) // two keys are one agent
	for n, k := range []string{k1, k2, sister} {
		if y := b.take(b.client(k), evener.Step{}); y.Issue != nil {
			t.Fatalf("key %d may check work of the same side", n)
		}
	}
	as := func(u int64, v verdict) error {
		return b.change(func(t *store) error { return b.s.check(t, t.issue(i.I("id")), who{user: u}, 1, v) })
	}
	b.refused(as(b.manager, verdict{Pass: true}), "Every point")
	b.refused(as(b.manager, verdict{Correction: "  "}), "missing")
	y := b.take(b.client(proof), evener.Step{})
	if y.Job != "check" {
		t.Fatal("the independent agent got no check")
	}
	b.refused(b.say(b.client(proof), "check", evener.Step{Turn: y.Turn, Delivery: 1, Pass: true, Marks: []bool{false}}), "Every point")
	b.refused(b.say(b.client(proof), "check", evener.Step{Turn: y.Turn, Delivery: 7, Pass: true, Marks: []bool{true}}), "newer")
	b.must(b.say(b.client(proof), "check", evener.Step{Turn: y.Turn, Delivery: 1, Pass: true, Marks: []bool{true}}))
	if b.state(i) != "done" {
		t.Fatal(b.state(i))
	}
	// a person who has worked on it cannot check it either, and an agent cannot check its keeper
	j := b.issue("Two", nil)
	b.must(b.change(func(t *store) error { return b.s.start(t, j, who{user: b.editor}) }))
	b.must(b.change(func(t *store) error {
		return b.s.deliver(t, t.issue(j.I("id")), who{user: b.editor}, "Done", []string{"seen"}, nil)
	}))
	b.refused(b.change(func(t *store) error {
		return b.s.check(t, t.issue(j.I("id")), who{user: b.editor}, 1, verdict{Pass: true, Marks: []bool{true}})
	}), "yourself")
	if y := b.take(b.client(sister), evener.Step{}); y.Issue != nil {
		t.Fatal("an agent checks the person who answers for it")
	}
	// giving the agent to somebody else afterwards does not help
	_, err := b.a.DB.Exec("UPDATE agents SET keeper_id=? WHERE name='Ada'", b.manager)
	b.must(err)
}

// There is no way to “done” without a passed check, whatever order the steps come in.
func TestNoWayAroundTheCheck(t *testing.T) {
	b := newBench(t)
	b.clear()
	_, k := b.agent("Ada", b.editor, func(p *profile) { p.Check = true })
	c := b.client(k)
	for n := range 300 {
		i := b.issue(fmt.Sprint("Issue ", n), nil)
		id := i.I("id")
		var turn int64
		for range 9 {
			w := who{user: []int64{b.editor, b.manager, b.owner}[rand.IntN(3)], role: "manager"}
			_ = b.change(func(t *store) error {
				i := t.issue(id)
				switch rand.IntN(10) {
				case 0:
					return b.s.start(t, i, w)
				case 1:
					return b.s.deliver(t, i, w, "x", []string{"e"}, nil)
				case 2:
					return b.s.check(t, i, w, 1, verdict{Pass: true, Marks: []bool{true}})
				case 3:
					return b.s.drag(t, i, states[rand.IntN(7)], 0, w)
				case 4:
					return b.s.assign(t, i, w.user, 0, "", w)
				case 5:
					return b.s.ready(t, i, w)
				case 6:
					return b.s.putBack(t, i, w, "x")
				case 7:
					return b.s.handOver(t, i, w, "Ada", "x")
				case 8:
					return b.s.edit(t, i, draft{Kind: b.note, Title: "x", Priority: 3}, i.I("version"), who{user: b.editor, role: "editor"})
				}
				return b.s.check(t, i, w, 1, verdict{Correction: "again"})
			})
			if rand.IntN(3) == 0 {
				if x, err := c.Take(context.Background(), evener.Step{Issue: i.S("key")}); err == nil && x.Issue != nil {
					turn = x.Turn
				}
			} else if turn > 0 {
				_ = b.say(c, []string{"deliver", "check"}[rand.IntN(2)], evener.Step{Turn: turn, Text: "x", Evidence: []string{"e"}, Delivery: 1, Pass: true, Marks: []bool{true}})
			}
		}
		x := b.s.read().issue(id)
		if x.S("state") != "done" || !x.B("checked") {
			continue
		}
		d := b.s.read().one("SELECT * FROM deliveries WHERE issue_id=? ORDER BY n DESC LIMIT 1", id)
		if d.S("state") != "passed" || d.I("checker_user") == 0 && d.I("checker_agent") == 0 {
			t.Fatalf("closed without a check: %v", d)
		}
		if b.s.read().int("SELECT COUNT(*) FROM stints WHERE issue_id=? AND job='work' AND (user_id>0 AND user_id=? OR agent_id>0 AND agent_id=?)", id, d.I("checker_user"), d.I("checker_agent")) > 0 {
			t.Fatal("somebody has checked their own work")
		}
	}
	if n := b.s.read().int("SELECT COUNT(*) FROM issues WHERE state='done'"); n == 0 {
		t.Fatal("the test never closed anything")
	}
}

func TestQuestionsGoBackAndForth(t *testing.T) {
	b := newBench(t)
	b.clear()
	i := b.issue("One", nil)
	id, k := b.agent("Ada", b.editor, func(p *profile) { p.AtOnce = 1 })
	c := b.client(k)
	x := b.take(c, evener.Step{})
	b.must(b.say(c, "ask", evener.Step{Turn: x.Turn, Text: "Which colour?"}))
	a := b.s.read().one("SELECT * FROM asks")
	if a.I("to_user") != b.editor || b.state(i) != "waiting" {
		t.Fatal(a)
	}
	b.issue("Two", nil)
	y := b.take(c, evener.Step{})
	if y.Issue == nil || y.Issue.Title != "Two" {
		t.Fatal("a waiting question blocks the agent")
	}
	b.must(b.say(c, "put_back", evener.Step{Turn: y.Turn, Text: "no"}))
	if y := b.take(c, evener.Step{}); y.Issue != nil {
		t.Fatal("what was put back came again at once")
	}
	answer := func() error {
		return b.change(func(t *store) error {
			return b.s.reply(t, t.issue(i.I("id")), a.I("id"), who{user: b.manager}, "Green")
		})
	}
	b.must(answer())
	b.refused(answer(), "already")
	y = b.take(c, evener.Step{})
	if y.Issue == nil || y.Issue.Title != "One" || y.Issue.Questions[0].Answer != "Green" {
		t.Fatalf("%+v", y.Issue)
	}
	if b.s.read().issue(i.I("id")).I("agent_id") != id {
		t.Fatal("the issue changed hands")
	}
	// the person who answers for it leaves: the question finds somebody else, the agent stops
	b.must(b.say(c, "block", evener.Step{Turn: y.Turn, Text: "No paper"}))
	_, err := b.a.DB.Exec("DELETE FROM members WHERE user_id=?", b.editor)
	b.must(err)
	b.s.tick()
	a = b.s.read().one("SELECT * FROM asks WHERE answered_at=0")
	if a.I("to_user") != b.manager && a.I("to_user") != b.owner {
		t.Fatal("the question stayed with somebody who has left")
	}
	if y := b.take(c, evener.Step{}); y.Issue != nil || !strings.Contains(y.Why, "paused") {
		t.Fatal(y.Why)
	}
}

func TestCircles(t *testing.T) {
	b := newBench(t)
	b.clear()
	is := []Row{}
	for n := range 12 {
		is = append(is, b.issue(fmt.Sprint(n), nil))
	}
	w := who{user: b.editor}
	for range 600 {
		x, y := is[rand.IntN(12)], is[rand.IntN(12)]
		_ = b.change(func(t *store) error {
			if rand.IntN(3) == 0 {
				return b.s.setParent(t, t.issue(x.I("id")), y.I("id"), w)
			}
			return b.s.wait(t, x, y, w)
		})
	}
	s := b.s.read()
	for _, x := range is {
		id := x.I("id")
		if s.int(`WITH RECURSIVE w(id) AS (SELECT for_id FROM waits WHERE issue_id=?1 UNION SELECT id FROM issues WHERE parent_id=?1 UNION SELECT x.for_id FROM w JOIN waits x ON x.issue_id=w.id UNION SELECT c.id FROM w JOIN issues c ON c.parent_id=w.id) SELECT COUNT(*) FROM w WHERE id=?1`, id) > 0 {
			t.Fatal("an issue waits for itself")
		}
	}
	b.refused(b.change(func(t *store) error { return b.s.wait(t, is[0], is[0], w) }), "circle")
}

func TestHandingOverEnds(t *testing.T) {
	b := newBench(t)
	b.clear()
	i := b.issue("Hot potato", nil)
	names, cs := []string{"Ada", "Bob", "Cid"}, map[string]*evener.Client{}
	for _, n := range names {
		_, k := b.agent(n, b.editor, nil)
		cs[n] = b.client(k)
	}
	hand := func(from, to string) error {
		x := b.take(cs[from], evener.Step{Issue: i.S("key")})
		if x.Issue == nil {
			return errors.New(x.Why)
		}
		return b.say(cs[from], "hand_over", evener.Step{Turn: x.Turn, To: to, Text: "not mine"})
	}
	b.must(hand("Ada", "Bob"))
	b.must(hand("Bob", "Cid"))
	b.refused(hand("Cid", "Ada"), "has had this issue")
	me := b.s.read().stint(i.I("id")).I("id")
	b.refused(b.say(cs["Cid"], "hand_over", evener.Step{Turn: me, To: "Victor", Text: "x"}), "may not write")
	b.refused(b.say(cs["Cid"], "hand_over", evener.Step{Turn: me, To: "Nobody", Text: "x"}), "no colleague")
	b.must(b.say(cs["Cid"], "hand_over", evener.Step{Turn: me, To: "Mahin", Text: "a person has to look"}))
	b.must(b.change(func(t *store) error {
		_, a, _ := t.colleague(b.ws, "Ada")
		return b.s.assign(t, t.issue(i.I("id")), 0, a, "", who{user: b.manager})
	}))
	b.must(hand("Ada", "Bob")) // a person has looked, so it may go round once more
}

func TestBudget(t *testing.T) {
	b := newBench(t)
	b.clear()
	b.issue("One", nil)
	id, k := b.agent("Ada", b.editor, func(p *profile) { p.Budget = "1.05" })
	c := b.client(k)
	x := b.take(c, evener.Step{})
	var ok atomic.Int64
	var wg sync.WaitGroup
	for range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if b.say(c, "cost", evener.Step{Turn: x.Turn, Amount: "0.1", Text: "one step"}) == nil {
				ok.Add(1)
			}
		}()
	}
	wg.Wait()
	s := b.s.read()
	if ok.Load() != 10 || s.spent(id, s.monthOf(b.ws)) != 10000 {
		t.Fatalf("%d were allowed, %d spent", ok.Load(), s.spent(id, s.monthOf(b.ws)))
	}
	for _, bad := range []string{"", "-1", "0", "1e3", "0.00001", "99999999999", "٣"} {
		if b.say(c, "cost", evener.Step{Turn: x.Turn, Amount: bad, Text: "x"}) == nil {
			t.Fatalf("%q was taken as an amount", bad)
		}
	}
	b.must(b.say(c, "cost", evener.Step{Turn: x.Turn, Amount: "3", Text: "was more than thought", Already: true}))
	b.must(b.say(c, "put_back", evener.Step{Turn: x.Turn, Text: "x"}))
	b.issue("Two", nil)
	if y := b.take(c, evener.Step{}); y.Issue != nil || !strings.Contains(y.Why, "budget") {
		t.Fatal(y.Why)
	}
}

func TestPrivateProjects(t *testing.T) {
	b := newBench(t)
	secret := b.issue("Zanzibar merger", func(d *draft) { d.Project = b.private; d.Body = "quokka @Elena @Mahin" })
	open := b.issue("Open one", nil)
	b.must(b.change(func(t *store) error {
		if err := b.s.wait(t, open, secret, who{user: b.manager}); err != nil {
			return err
		}
		if err := b.s.setParent(t, t.issue(secret.I("id")), open.I("id"), who{user: b.manager}); err != nil {
			return err
		}
		_, err := b.s.comment(t, secret, who{user: b.manager}, "", "The wombat file, @Elena")
		return err
	}))
	if b.s.read().int("SELECT COUNT(*) FROM inbox WHERE user_id=?", b.editor) != 0 {
		t.Fatal("somebody without access was told")
	}
	_, k := b.agent("Ada", b.manager, nil)
	for who, id := range map[string]string{"olivia": "owner", "elena": "editor", "victor": "viewer"} {
		h := b.login(who)
		for _, p := range []string{"/app", "/app/board", "/app/list", "/app/list?q=zanzibar", "/app/list?q=wombat", "/app/list?q=PRIV-1", "/app/list/export.csv", "/app/inbox", "/app/crew", "/app/plan", "/app/report", "/app/report/export.csv", "/app/projects", "/app/issue/" + open.S("key"), "/app/skills", "/app/rules", "/app/agent/1", "/app/plan?project=PRIV"} {
			_, body := h.get(p)
			low := strings.ToLower(body)
			if p == "/app/plan?project=PRIV" || p == "/app/list?q=PRIV-1" || p == "/app/list?q=zanzibar" || p == "/app/list?q=wombat" {
				if strings.Contains(low, "merger") || strings.Contains(low, "secret plans") {
					t.Fatalf("%s sees the secret on %s", id, p)
				}
				continue
			}
			for _, w := range []string{"zanzibar", "quokka", "wombat", "secret plans", "priv-1"} {
				if strings.Contains(low, w) {
					t.Fatalf("%s reads %q on %s", id, w, p)
				}
			}
		}
		for _, p := range []string{"/app/issue/PRIV-1", "/app/project/PRIV"} {
			if code, _ := h.get(p); code != 404 {
				t.Fatalf("%s opens %s: %d", id, p, code)
			}
		}
		if code := h.post("/app/issue/PRIV-1/comment", url.Values{"text": {"x"}}); code != 404 && code != 403 {
			t.Fatal(code)
		}
	}
	if err := b.client(k).Get(context.Background(), "issues/PRIV-1", nil); err == nil {
		t.Fatal("an agent without a seat reads a private issue")
	}
	// a request with a guessed key and one with a private key are answered alike
	b.refused(b.say(b.client(k), "comment", evener.Step{Issue: "PRIV-1", Text: "x"}), "nothing here")
	b.refused(b.say(b.client(k), "comment", evener.Step{Issue: "PRIV-99", Text: "x"}), "nothing here")
}

type browser struct {
	b *bench
	c *http.Client
}

func (b *bench) login(name string) *browser {
	b.Helper()
	jar, _ := cookiejar.New(nil)
	h := &browser{b, &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if c := h.post("/login", url.Values{"email": {name + "@x.test"}, "password": {"a-long-password-1"}}); c != 303 {
		b.Fatalf("no login: %d", c)
	}
	return h
}

func (h *browser) get(p string) (int, string) {
	r, err := h.c.Get(h.b.web.URL + p)
	h.b.must(err)
	defer r.Body.Close()
	x, err := io.ReadAll(r.Body)
	h.b.must(err)
	return r.StatusCode, string(x)
}

func (h *browser) post(p string, v url.Values) int {
	r, err := h.c.PostForm(h.b.web.URL+p, v)
	h.b.must(err)
	defer r.Body.Close()
	_, _ = io.Copy(io.Discard, r.Body)
	return r.StatusCode
}

func TestMovingBetweenProjects(t *testing.T) {
	b := newBench(t)
	b.clear()
	_, k := b.agent("Ada", b.manager, nil)
	c := b.client(k)
	i := b.issue("Moves", nil)
	x := b.take(c, evener.Step{})
	mv := func(to int64, u int64, reveal bool) error {
		return b.change(func(t *store) error {
			return b.s.move(t, t.issue(i.I("id")), to, reveal, who{user: u})
		})
	}
	b.refused(mv(b.private, b.editor, false), "Choose a project")
	b.must(mv(b.private, b.manager, false))
	if err := b.say(c, "deliver", evener.Step{Turn: x.Turn, Text: "x", Evidence: []string{"x"}}); !evener.Over(err) {
		t.Fatalf("an agent delivers into a project without a seat: %v", err)
	}
	n := b.s.read().issue(i.I("id"))
	if n.S("key") != "PRIV-1" || n.S("state") != "ready" || n.I("agent_id") != 0 {
		t.Fatal(n)
	}
	if code, _ := b.login("elena").get("/app/issue/" + i.S("key")); code != 404 {
		t.Fatal("the old key leads somebody into a private project")
	}
	if code, _ := b.login("mahin").get("/app/issue/" + i.S("key")); code != 303 {
		t.Fatal("the old key does not lead to the new place")
	}
	b.refused(mv(b.open_, b.manager, false), "Tick the box")
	b.must(mv(b.open_, b.manager, true))
}

func TestPeopleWhoLeave(t *testing.T) {
	b := newBench(t)
	b.clear()
	i := b.issue("One", nil)
	b.must(b.change(func(t *store) error { return b.s.start(t, i, who{user: b.editor}) }))
	_, err := b.a.DB.Exec("UPDATE members SET role='viewer' WHERE user_id=?", b.editor)
	b.must(err)
	x := b.s.read().issue(i.I("id"))
	if x.S("state") != "ready" || x.I("user_id") != 0 || b.s.read().stint(i.I("id")) != nil {
		t.Fatal("work stays with somebody who may only read", x)
	}
	h := b.login("elena")
	if c := h.post("/app/issue/"+i.S("key")+"/start", nil); c != 403 {
		t.Fatal(c)
	}
	_, err = b.a.DB.Exec("DELETE FROM members WHERE user_id=?", b.editor)
	b.must(err)
	if code, body := h.get("/app/list"); code == 200 && strings.Contains(body, "One") {
		t.Fatal("somebody who has left still reads")
	}
}

func TestTwoEditOneIssue(t *testing.T) {
	b := newBench(t)
	i := b.issue("Text", nil)
	d := func(title string) draft { return draft{Title: title, Kind: b.task, Priority: 3} }
	var ok, clash atomic.Int64
	var wg sync.WaitGroup
	for n := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := b.change(func(t *store) error {
				return b.s.edit(t, t.issue(i.I("id")), d(fmt.Sprint("Version ", n)), i.I("version"), who{user: b.editor})
			})
			var c conflict
			if errors.As(err, &c) {
				clash.Add(1)
			} else if err == nil {
				ok.Add(1)
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 1 || clash.Load() != 19 {
		t.Fatal(ok.Load(), clash.Load())
	}
	h := b.login("elena")
	r, err := h.c.PostForm(b.web.URL+"/app/issue/"+i.S("key")+"/edit", url.Values{"title": {"My careful words"}, "kind": {fmt.Sprint(b.task)}, "version": {fmt.Sprint(i.I("version"))}, "priority": {"3"}})
	b.must(err)
	defer r.Body.Close()
	x, _ := io.ReadAll(r.Body)
	if !strings.Contains(string(x), "Somebody was faster") || !strings.Contains(string(x), "My careful words") || !strings.Contains(string(x), "Version ") {
		t.Fatal("the page of a clash does not show both texts")
	}
}

func TestOrderOfCards(t *testing.T) {
	b := newBench(t)
	b.clear()
	is := []Row{}
	for n := range 30 {
		is = append(is, b.issue(fmt.Sprint(n), nil))
	}
	w := who{user: b.editor}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 60 {
				x, y := is[rand.IntN(30)], is[rand.IntN(30)]
				_ = b.change(func(t *store) error { return b.s.drag(t, t.issue(x.I("id")), "ready", y.I("id"), w) })
			}
		}()
	}
	wg.Wait()
	// many moves into the same gap use up the numbers between two cards
	for n := range 200 {
		x := is[2+n%2]
		b.must(b.change(func(t *store) error { return b.s.drag(t, t.issue(x.I("id")), "ready", is[0].I("id"), w) }))
		rows := b.s.read().all("SELECT id,rank FROM issues ORDER BY rank,id")
		at := slices.IndexFunc(rows, func(r Row) bool { return r.I("id") == is[0].I("id") })
		if rows[at+1].I("id") != x.I("id") {
			t.Fatalf("move %d: the card is not where it was put", n)
		}
	}
	if n := b.s.read().int("SELECT COUNT(DISTINCT rank) FROM issues"); n != 30 {
		t.Fatalf("%d places for 30 cards", n)
	}
}

func TestRules(t *testing.T) {
	b := newBench(t)
	b.clear()
	b.agent("Ada", b.editor, func(p *profile) { p.AtOnce = 1; p.Pick = false })
	b.agent("Bob", b.editor, nil)
	h := b.login("mahin")
	add := func(v url.Values) int { return h.post("/app/rules", v) }
	before := b.s.read().int("SELECT COUNT(*) FROM rules")
	add(url.Values{"name": {"Private"}, "project": {"PRIV"}, "give_to": {"Ada"}, "active": {"1"}, "position": {"1"}})
	add(url.Values{"name": {"Ghost"}, "give_to": {"Somebody"}, "active": {"1"}, "position": {"1"}})
	if b.s.read().int("SELECT COUNT(*) FROM rules") != before {
		t.Fatal("a rule names a private project or gives work to nobody")
	}
	if c := add(url.Values{"name": {"Tasks"}, "kind": {fmt.Sprint(b.task)}, "give_to": {"ada\nBob"}, "active": {"1"}, "position": {"1"}}); c != 303 {
		t.Fatal(c)
	}
	got := []string{}
	for n := range 3 {
		i := b.s.read().issue(b.issue(fmt.Sprint(n), nil).I("id"))
		got = append(got, i.S("agent"))
		if !strings.Contains(i.S("why"), "“Tasks”") || !strings.Contains(i.S("why"), "the kind is Task") {
			t.Fatal(i.S("why"))
		}
	}
	if strings.Join(got, " ") != "Ada Bob Bob" {
		t.Fatal(got)
	}
	if c := b.login("elena").post("/app/rules", url.Values{"name": {"x"}, "give_to": {"Ada"}}); c != 403 {
		t.Fatal("an editor writes a rule")
	}
}

func TestSameCorrectionTwice(t *testing.T) {
	b := newBench(t)
	b.clear()
	_, k := b.agent("Ada", b.editor, nil)
	c := b.client(k)
	round := func(title, correction string) {
		i := b.issue(title, nil)
		x := b.take(c, evener.Step{Issue: i.S("key")})
		b.must(b.say(c, "deliver", evener.Step{Turn: x.Turn, Text: "x", Evidence: []string{"x"}}))
		b.must(b.change(func(t *store) error {
			return b.s.check(t, t.issue(i.I("id")), who{user: b.manager}, 1, verdict{Correction: correction})
		}))
	}
	round("One", "Name the source")
	if b.s.read().int("SELECT COUNT(*) FROM skills") != 0 {
		t.Fatal("once is not a pattern")
	}
	round("Two", "  name the  SOURCE ")
	round("Three", "Name the source")
	s := b.s.read()
	if s.int("SELECT COUNT(*) FROM skills") != 1 || s.int("SELECT COUNT(*) FROM skill_issues WHERE what='origin'") != 3 {
		t.Fatal("no proposal, or more than one")
	}
	i := b.issue("Four", nil)
	if n := len(s.skillsOn(i)); n != 0 {
		t.Fatal("a proposal counts before it is approved")
	}
	h := b.login("elena")
	id := s.int("SELECT id FROM skills")
	if h.post(fmt.Sprintf("/app/skill/%d/judge", id), url.Values{"n": {"1"}, "verdict": {"yes"}}) != 403 {
		t.Fatal("an editor approves a skill")
	}
	m := b.login("mahin")
	if m.post(fmt.Sprintf("/app/skill/%d/judge", id), url.Values{"n": {"1"}, "verdict": {"yes"}}) != 303 || len(b.s.read().skillsOn(i)) != 1 {
		t.Fatal("not approved")
	}
	// the author does not approve the own version while there is another manager
	m.post(fmt.Sprintf("/app/skill/%d/propose", id), url.Values{"text": {"better"}})
	live := func() int64 { return b.s.read().int("SELECT live FROM skills WHERE id=?", id) }
	m.post(fmt.Sprintf("/app/skill/%d/judge", id), url.Values{"n": {"2"}, "verdict": {"yes"}})
	if live() != 1 {
		t.Fatal("the author approved it")
	}
	b.login("olivia").post(fmt.Sprintf("/app/skill/%d/judge", id), url.Values{"n": {"2"}, "verdict": {"yes"}})
	if live() != 2 {
		t.Fatal("another manager cannot approve it")
	}
}

func TestMentions(t *testing.T) {
	names := map[string]int64{"Elena": 1, "Elena Editor": 2, "İpek": 3, "שרה כהן": 4, "Straße": 5, "Al": 6}
	for text, want := range map[string][]int64{
		"@Elena Editor, look": {2}, "@elena look": {1}, "mail elena@Elena.test": {}, "@İpek": {3}, "x @שרה כהן!": {4},
		"@STRAßE": {5}, "@Albert": {}, "@al.": {6}, "@@Elena": {1}, "@": {}, strings.Repeat("İ", 40) + " @Elena": {1},
		"@Elena @elena @ELENA EDITOR": {1, 2},
	} {
		if got := mentioned(text, names); !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
}

func TestHours(t *testing.T) {
	z, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	at := func(s string) time.Time { x, _ := time.ParseInLocation("2006-01-02 15:04", s, z); return x }
	for _, c := range []struct {
		hours, at string
		on        bool
	}{
		{"", "2027-01-03 03:00", true}, {"Mon-Fri 08:00-18:00", "2027-01-04 08:00", true}, {"Mon-Fri 08:00-18:00", "2027-01-04 18:00", false},
		{"Mon-Fri 08:00-18:00", "2027-01-03 12:00", false}, {"Fri 22:00-05:00", "2027-01-02 04:59", true}, {"Fri 22:00-05:00", "2027-01-01 04:59", false},
		{"Sat-Mon 00:00-24:00", "2027-01-03 23:59", true}, {"Sat-Mon 00:00-24:00", "2027-01-05 00:00", false},
		{"Sun 01:00-03:30", "2027-03-28 03:10", true}, // the hour after two is missing on this day
	} {
		x, err := parseHours(c.hours)
		if err != nil || onDuty(x, at(c.at)) != c.on {
			t.Errorf("%q at %s: %v %v", c.hours, c.at, !c.on, err)
		}
	}
	for _, bad := range []string{"always", "Mon 8-18", "Mon 08:00-08:00", "Xyz 08:00-09:00", "Mon 25:00-26:00", "Mon-Fri"} {
		if _, err := parseHours(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

// A day has 23, 24 or 25 hours, and everything that happens belongs to exactly one day.
func TestReportDays(t *testing.T) {
	b := newBench(t)
	b.clear()
	_, err := b.a.DB.Exec("UPDATE boards SET tz='Europe/Berlin' WHERE workspace_id=?", b.ws)
	b.must(err)
	i := b.issue("One", nil)
	z, _ := time.LoadLocation("Europe/Berlin")
	begin := time.Date(2026, 10, 24, 23, 0, 0, 0, z)
	s := b.s.read()
	s.insert("stints", Row{"workspace_id": b.ws, "issue_id": i.I("id"), "user_id": b.editor, "job": "work", "started_at": begin.Unix(), "tick": 0, "open": 0, "ended_at": begin.Add(27 * time.Hour).Unix(), "secs": 27 * 3600})
	b.must(s.err)
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, z)
	sees := s.sees(b.ws, b.editor)
	total := int64(0)
	for day, hours := range map[string]int{"2026-10-24": 24, "2026-10-25": 25, "2026-10-26": 24, "2026-03-29": 23} {
		r, err := s.report(b.ws, sees, day, now)
		b.must(err)
		if r.Hours != hours {
			t.Errorf("%s has %d hours", day, r.Hours)
		}
		for _, h := range r.Hands {
			total += h.I("secs")
		}
	}
	if total != 27*3600 {
		t.Fatalf("%d seconds of 27 hours", total)
	}
	if _, err := s.report(b.ws, sees, "2026-13-01", now); err == nil {
		t.Fatal("a day that does not exist")
	}
}

func TestPlanIsHonest(t *testing.T) {
	b := newBench(t)
	b.clear()
	s := b.s.read()
	now := time.Date(2027, 1, 13, 12, 0, 0, 0, time.UTC)
	add := func(days, secs int64) {
		i := b.issue("x", nil)
		end := now.Unix() - days*86400
		_, err := b.a.DB.Exec("UPDATE issues SET state='done',started_at=?,closed_at=? WHERE id=?", end-secs, end, i.I("id"))
		b.must(err)
	}
	sees := s.sees(b.ws, b.editor)
	for n := range int64(4) {
		add(7+n*7, 3600*(n+1))
	}
	if s.usually(b.ws, b.open_, b.task, sees).Known() {
		t.Fatal("a range from four issues")
	}
	add(7, -500) // the clock was set back in between
	if s.usually(b.ws, b.open_, b.task, sees).Known() {
		t.Fatal("a negative duration was counted")
	}
	add(14, 3600*100)
	u := s.usually(b.ws, b.open_, b.task, sees)
	if !u.Known() || u.From != "2 hours" || u.To != "4 hours" {
		t.Fatalf("%+v", u)
	}
	p := s.pace(b.ws, sees, sees, 10, now)
	if !p.Known || p.Latest != "" || !strings.Contains(p.Sentence, "no honest latest date") {
		t.Fatalf("%+v", p)
	}
	if p = s.pace(b.ws, sees, sees, 10, now.AddDate(1, 0, 0)); p.Known {
		t.Fatal("a forecast from nothing")
	}
}

func TestCSV(t *testing.T) {
	b := newBench(t)
	b.clear()
	b.issue("=HYPERLINK(\"http://x\")", func(d *draft) { d.Body = "-1+2, \"quoted\"\nsecond line" })
	b.issue("'quoted from the start", nil)
	h := b.login("elena")
	_, out := h.get("/app/list/export.csv")
	if !strings.Contains(out, `'=HYPERLINK`) || !strings.Contains(out, `'-1+2`) {
		t.Fatal(out)
	}
	s := b.s.read()
	ds, bad := s.readIssues(b.ws, b.open_, []byte("\ufeff"+out))
	if len(bad) > 0 || len(ds) != 2 || ds[1].Title != "=HYPERLINK(\"http://x\")" || ds[1].Body != "-1+2, \"quoted\"\nsecond line" || ds[0].Title != "'quoted from the start" {
		t.Fatalf("%v %+v", bad, ds)
	}
	ds, bad = s.readIssues(b.ws, b.open_, []byte("Title;Kind;Priority\nA;task;high\nB;;\n"))
	if len(bad) > 0 || len(ds) != 2 || ds[0].Priority != 2 {
		t.Fatal(bad, ds)
	}
	for in, part := range map[string]string{"": "empty", "name\nx": "title", "title,kind\nx,Dragon": "Line 2", "title\n\"open": "cannot be read", "title\n\xff\xfe": "UTF-8", "title,priority\nok,\nx,9": "Line 3", "title\n": "no issues"} {
		if _, bad := s.readIssues(b.ws, b.open_, []byte(in)); len(bad) == 0 || !strings.Contains(bad[0], part) {
			t.Errorf("%q: %v", in, bad)
		}
	}
	v := url.Values{"csv": {"title\nimported"}, "project": {fmt.Sprint(b.open_)}, "ref": {"import-ref-1"}, "go": {"1"}}
	h.post("/app/import", v)
	h.post("/app/import", v)
	if n := s.int("SELECT COUNT(*) FROM issues WHERE title='imported'"); n != 1 {
		t.Fatalf("a second click wrote %d", n)
	}
}

func TestUsedKindStays(t *testing.T) {
	b := newBench(t)
	b.issue("Uses it", nil)
	h := b.login("mahin")
	for id, left := range map[int64]int64{b.task: 1, b.note: 0} {
		if c := h.post(fmt.Sprintf("/app/kinds/%d/delete", id), nil); c != 303 {
			t.Fatalf("the answer is %d and not a message", c)
		}
		if b.s.read().int("SELECT COUNT(*) FROM kinds WHERE id=?", id) != left {
			t.Fatal("a used kind went, or an unused one stayed")
		}
	}
}

func TestStrangers(t *testing.T) {
	b := newBench(t)
	i := b.issue("Ours", nil)
	id, key := b.agent("Ada", b.editor, nil)
	h := b.login("oskar")
	for _, p := range []string{"/app/issue/" + i.S("key") + "/comment", fmt.Sprintf("/app/agent/%d/key", id), fmt.Sprintf("/app/agent/%d/state", id), "/app/project/PRIV"} {
		if c := h.post(p, url.Values{"text": {"x"}, "label": {"x"}, "do": {"pause"}, "name": {"x"}}); c != 404 {
			t.Errorf("%s: %d", p, c)
		}
	}
	if c, _ := h.get(fmt.Sprintf("/app/agent/%d", id)); c != 404 {
		t.Error("a stranger sees an agent")
	}
	// every address with a key of an issue goes through this one function
	elsewhere := b.s.read().int("SELECT workspace_id FROM members WHERE user_id=?", b.other)
	for _, ws := range []int64{elsewhere, b.ws} {
		if _, err := b.s.read().find(ws, i.S("key"), who{user: b.other}); err == nil {
			t.Error("a stranger finds an issue by its key")
		}
	}
	// an agent key is no key for people, and the other way round
	for _, x := range [][2]string{{"/api/v1/issues", key}, {"/agent/v1/me", "sk_" + key[3:]}, {"/agent/v1/me", ""}} {
		r, _ := http.NewRequest("GET", b.web.URL+x[0], nil)
		r.Header.Set("Authorization", "Bearer "+x[1])
		res, err := http.DefaultClient.Do(r)
		b.must(err)
		res.Body.Close()
		if res.StatusCode != 401 {
			t.Errorf("%s: %d", x[0], res.StatusCode)
		}
	}
	b.must(b.change(func(t *store) error {
		b.s.stopAgent(t, t.one("SELECT * FROM agents WHERE id=?", id), "removed", "", b.manager)
		return nil
	}))
	if b.client(key).Get(context.Background(), "me", nil) == nil {
		t.Error("the key of a removed agent works")
	}
}

func TestAgentsHaveFewerRights(t *testing.T) {
	b := newBench(t)
	b.clear()
	_, k := b.agent("Ada", b.editor, nil)
	c := b.client(k)
	b.refused(b.say(c, "open", evener.Step{Title: "x", Project: "TEAM", Kind: "Task"}), "may not open")
	for _, p := range []string{"rules", "assign", "judge", "drop", "delete", "edit", "ready"} {
		r, _ := http.NewRequest("POST", b.web.URL+"/agent/v1/"+p, bytes.NewReader([]byte(`{"ref":"12345678"}`)))
		r.Header.Set("Authorization", "Bearer "+k)
		res, err := http.DefaultClient.Do(r)
		b.must(err)
		res.Body.Close()
		if res.StatusCode != 404 && res.StatusCode != 405 {
			t.Errorf("an agent can %s: %d", p, res.StatusCode)
		}
	}
	_, k2 := b.agent("Opener", b.editor, func(p *profile) { p.Open = true })
	b.must(b.say(b.client(k2), "open", evener.Step{Title: "Found something", Project: "TEAM", Kind: "Task"}))
	if i := b.s.read().one("SELECT * FROM issues"); i.S("state") != "backlog" {
		t.Fatal("an issue of an agent is not in the backlog")
	}
	b.must(b.say(b.client(k2), "propose_skill", evener.Step{Title: "How", Text: "So", Project: "TEAM", Kind: "Task"}))
	if b.s.read().int("SELECT COUNT(*) FROM skills WHERE live>0") != 0 {
		t.Fatal("a skill of an agent counts without approval")
	}
}

func TestTwentyThousandIssues(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	b := newBench(t)
	tx, err := b.a.DB.Begin()
	b.must(err)
	for n := range 20000 {
		title := fmt.Sprintf("Issue number %d about paper %d", n, n%97)
		_, err := tx.Exec("INSERT INTO issues(workspace_id,project_id,num,title,body,fold,kind_id,state,priority,rank,created_at,updated_at,by_user) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)", b.ws, b.open_, n+100, title, "text", fold(title+" text"), b.task, states[n%7], 1+n%4, float64(n), n, n, b.editor)
		b.must(err)
	}
	b.must(tx.Commit())
	h := b.login("elena")
	_, key := b.agent("Ada", b.editor, nil)
	slow := 2 * time.Second // generous, because tests share the computer with others
	for _, p := range []string{"/app", "/app/board", "/app/list", "/app/list?q=paper+42", "/app/list?q=nothing+at+all&page=300", "/app/crew", "/app/plan"} {
		at := time.Now()
		if c, _ := h.get(p); c != 200 || time.Since(at) > slow {
			t.Errorf("%s: %d after %v", p, c, time.Since(at))
		} else {
			t.Logf("%s: %v", p, time.Since(at))
		}
	}
	at := time.Now()
	if b.take(b.client(key), evener.Step{}).Issue == nil || time.Since(at) > slow {
		t.Errorf("take: %v", time.Since(at))
	}
}

func TestExamplesOfTheDocumentation(t *testing.T) {
	b := newBench(t)
	r, err := http.Get(b.web.URL + "/docs")
	b.must(err)
	defer r.Body.Close()
	x, _ := io.ReadAll(r.Body)
	for _, w := range []string{"hitch example", "/agent/v1", "propose_skill"} {
		if !strings.Contains(string(x), w) {
			t.Errorf("the documentation does not mention %s", w)
		}
	}
}
