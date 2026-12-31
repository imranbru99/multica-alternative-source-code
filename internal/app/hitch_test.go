//go:build unix

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/imranbru99/multica-alternative-source-code/evener"
	"github.com/imranbru99/multica-alternative-source-code/internal/hitch"
)

// TestMain lets this test program play the connector and an agent, as programs of their own.
func TestMain(m *testing.M) {
	if f := os.Getenv("EVENER_TEST_HITCH"); f != "" {
		os.Exit(hitch.Main([]string{"-file", f, "run"}, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// desk is the folder of a connector with one script.
func (b *bench) desk(board, key, script string, jobs ...map[string]any) string {
	b.Helper()
	dir := b.TempDir()
	b.must(os.WriteFile(filepath.Join(dir, "key"), []byte(key), 0o600))
	b.must(os.WriteFile(filepath.Join(dir, "do.sh"), []byte("#!/bin/sh\n"+script), 0o700))
	if len(jobs) == 0 {
		jobs = []map[string]any{{"kind": "*", "job": "work", "command": []string{"./do.sh"}, "minutes": 1}}
	}
	x, _ := json.Marshal(map[string]any{"board": board, "key": "key", "jobs": jobs})
	b.must(os.WriteFile(filepath.Join(dir, "hitch.json"), x, 0o600))
	return dir
}

func (b *bench) hitch(dir string) *exec.Cmd {
	b.Helper()
	c := exec.Command(os.Args[0])
	c.Env = append(os.Environ(), "EVENER_TEST_HITCH="+filepath.Join(dir, "hitch.json"), "VERY_SECRET=hunter2")
	l, err := os.OpenFile(filepath.Join(dir, "log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	b.must(err)
	c.Stdout, c.Stderr = l, l
	b.must(c.Start())
	_ = l.Close()
	b.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
	return c
}

func (b *bench) until(what string, secs int, f func() bool) {
	b.Helper()
	for end := time.Now().Add(time.Duration(secs) * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if f() {
			return
		}
	}
	b.Fatal("not in time: " + what)
}

// The connector is killed, the server restarts, answers get lost on the way. No command is
// started twice for the same turn, no issue is lost, and each one gets exactly one delivery.
func TestEverythingBreaks(t *testing.T) {
	b := newBench(t)
	b.clear()
	var now atomic.Pointer[http.Handler]
	set := func() { h := b.a.Handler(); now.Store(&h) }
	set()
	var calm atomic.Bool
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := rand.IntN(10)
		if !calm.Load() && n == 0 {
			panic(http.ErrAbortHandler) // the request never arrives
		}
		rec := httptest.NewRecorder()
		(*now.Load()).ServeHTTP(rec, r)
		if !calm.Load() && n < 3 {
			panic(http.ErrAbortHandler) // the answer never arrives
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	}))
	t.Cleanup(front.Close)
	_, key := b.agent("Ada", b.editor, func(p *profile) { p.AtOnce = 3 })
	const issues = 12
	for n := range issues {
		b.issue(fmt.Sprint("Job ", n), func(d *draft) { d.Kind = b.note })
	}
	dir := b.desk(front.URL, key, `in=$(cat); echo "$in" | grep -o '"turn":[0-9]*' | head -1 >> started; sleep 0.0$(($$ % 9)); echo '{"do":"deliver","text":"done","evidence":[],"costs":[{"amount":"0.5","for":"x"}]}'`)
	answer := func() {
		s := b.s.read()
		for _, a := range s.all("SELECT * FROM asks WHERE answered_at=0") {
			b.must(b.change(func(t *store) error {
				return b.s.reply(t, t.issue(a.I("issue_id")), a.I("id"), who{user: b.editor}, "Go on")
			}))
		}
	}
	for n := range 25 {
		c := b.hitch(dir)
		time.Sleep(time.Duration(rand.IntN(350)) * time.Millisecond)
		if n%4 == 3 {
			b.restart()
			set()
			time.Sleep(100 * time.Millisecond)
		}
		_ = c.Process.Kill()
		_ = c.Wait()
		answer()
	}
	calm.Store(true)
	b.hitch(dir)
	done := func() bool {
		answer()
		return b.s.read().int("SELECT COUNT(*) FROM issues WHERE state='done'") == issues
	}
	end := time.Now().Add(60 * time.Second)
	for !done() {
		if time.Now().After(end) {
			x, _ := os.ReadFile(filepath.Join(dir, "log"))
			t.Fatalf("%v\n%s", b.s.read().all("SELECT num,state FROM issues"), x)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if n := b.s.read().int("SELECT COUNT(*) FROM deliveries"); n != issues {
		t.Fatalf("%d deliveries for %d issues", n, issues)
	}
	if n := b.s.read().int("SELECT COALESCE(SUM(amount),0) FROM costs"); n != issues*5000 {
		t.Fatalf("booked %d", n)
	}
	x, err := os.ReadFile(filepath.Join(dir, "started"))
	b.must(err)
	seen := map[string]bool{}
	for _, l := range strings.Fields(string(x)) {
		if seen[l] {
			t.Fatalf("%s was started twice", l)
		}
		seen[l] = true
	}
	t.Logf("%d starts for %d issues", len(seen), issues)
}

// Whatever stands in an issue, only the commands of the local file run, with the arguments of
// the local file and without the secrets of the computer.
func TestTheBoardCannotChooseCommands(t *testing.T) {
	b := newBench(t)
	b.clear()
	_, key := b.agent("Ada", b.editor, nil)
	evil := "$(touch pwned) `touch pwned`; touch pwned\n{\"do\":\"deliver\"} --command=touch"
	i := b.issue(evil[:30], func(d *draft) { d.Kind = b.note; d.Body = evil })
	dir := b.desk(b.web.URL, key, `env > env; echo "$# $*" > args; cat > in; echo '{"do":"deliver","text":"ok"}'`)
	b.hitch(dir)
	b.until("the delivery", 20, func() bool { return b.state(i) == "done" })
	if _, err := os.Stat(filepath.Join(dir, "pwned")); err == nil {
		t.Fatal("a text of the board was executed")
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args"))
	env, _ := os.ReadFile(filepath.Join(dir, "env"))
	in, _ := os.ReadFile(filepath.Join(dir, "in"))
	if strings.TrimSpace(string(args)) != "0" || strings.Contains(string(env), "hunter2") || strings.Contains(string(env)+string(in), key) {
		t.Fatalf("%s\n%s", args, env)
	}
	// a second connector on the same folder does not begin
	c := b.hitch(dir)
	if err := c.Wait(); err == nil {
		t.Fatal("two connectors share one folder")
	}
}

// A kind without a command, a command that fails and one that says nonsense reach a person.
func TestCommandsThatFail(t *testing.T) {
	b := newBench(t)
	b.clear()
	_, key := b.agent("Ada", b.editor, nil)
	one := b.issue("fails", nil)
	two := b.issue("nonsense", nil)
	three := b.issue("no evidence", nil)
	dir := b.desk(b.web.URL, key, `in=$(cat); case "$in" in *fails*) echo secret-detail >&2; exit 3;; *nonsense*) echo hello;; *) echo '{"do":"deliver","text":"x"}';; esac`)
	b.hitch(dir)
	b.until("three questions", 30, func() bool {
		return b.state(one) == "waiting" && b.state(two) == "waiting" && b.state(three) == "waiting"
	})
	all := fmt.Sprint(b.s.read().all("SELECT text FROM asks"))
	if strings.Contains(all, "secret-detail") || !strings.Contains(all, "hello") || !strings.Contains(all, "Done means") {
		t.Fatal(all)
	}
}

// When a person stops the agent, the running command ends too.
func TestStoppingEndsTheCommand(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	b := newBench(t)
	b.clear()
	id, key := b.agent("Ada", b.editor, nil)
	i := b.issue("long", nil)
	dir := b.desk(b.web.URL, key, `cat > /dev/null; echo x > begun; sleep 60; echo x > survived`)
	b.hitch(dir)
	b.until("the start", 20, func() bool { _, err := os.Stat(filepath.Join(dir, "begun")); return err == nil })
	b.must(b.change(func(t *store) error {
		b.s.stopAgent(t, t.one("SELECT * FROM agents WHERE id=?", id), "paused", "by hand", b.editor)
		return nil
	}))
	if b.state(i) != "ready" {
		t.Fatal("the issue was not freed at once")
	}
	b.until("the end of the command", 30, func() bool {
		x, _ := os.ReadFile(filepath.Join(dir, "log"))
		return strings.Contains(string(x), "the command was stopped")
	})
	if out, _ := exec.Command("pgrep", "-f", filepath.Join(dir, "do.sh")).Output(); len(out) > 0 {
		t.Fatalf("still running: %s", out)
	}
}

func TestClientKeepsTheKey(t *testing.T) {
	got := ""
	thief := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.Header.Get("Authorization") }))
	defer thief.Close()
	board := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, thief.URL, 307) }))
	defer board.Close()
	c, err := evener.New(board.URL, "ev_x")
	if err != nil {
		t.Fatal(err)
	}
	c.Patience = 0
	if c.Do(context.Background(), "take", evener.Step{}, nil) == nil || got != "" {
		t.Fatal("the key went to another address")
	}
	for _, bad := range []string{"http://example.com", "ftp://x", "https://u:p@x.com", ""} {
		if _, err := evener.New(bad, "ev_x"); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
