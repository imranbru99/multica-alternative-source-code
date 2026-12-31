// Package hitch takes work from a board and gives it to commands of this computer. Which
// commands exist is written in a file on this computer and nowhere else. The board can only
// choose between them by the kind of an issue. It never sends a command, an argument or a path.
package hitch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/imranbru99/multica-alternative-source-code/evener"
)

// Job is one command that this computer offers.
type Job struct {
	Kind    string   `json:"kind"` // name of a kind of issue, or * for every other one
	Job     string   `json:"job"`  // "work" or "check"
	Command []string `json:"command"`
	Folder  string   `json:"folder"`
	Minutes int      `json:"minutes"`
	Env     []string `json:"env"` // names of variables that the command may see
}

// File is the local file.
type File struct {
	Board  string `json:"board"`
	Key    string `json:"key"` // name of a file with the key; empty means the variable EVENER_KEY
	State  string `json:"state"`
	AtOnce int    `json:"at_once"`
	Jobs   []Job  `json:"jobs"`
}

const example = `{
  "board": "https://board.example.com",
  "key": "hitch.key",
  "state": "hitch-state",
  "at_once": 1,
  "jobs": [
    {"kind": "Bug", "job": "work", "command": ["/home/me/agents/fix.sh"], "folder": "/home/me/project", "minutes": 30, "env": ["HOME"]},
    {"kind": "*", "job": "check", "command": ["/home/me/agents/check.sh"], "minutes": 10}
  ]
}
`

const usage = `hitch connects the commands of this computer with a board.

  hitch -file hitch.json run      take work and start the commands of the file
  hitch -file hitch.json show     say who the key belongs to and what would be started
  hitch example                   print an example of the file

A command reads one JSON object from its standard input: turn, job and issue. It prints one JSON
object at the end of its output:

  {"do":"deliver","text":"what is done","evidence":["how point 1 is met","how point 2 is met"]}
  {"do":"ask","text":"a question for a person"}
  {"do":"block","text":"why it cannot go on"}
  {"do":"hand_over","to":"name of a colleague","text":"why"}
  {"do":"put_back","text":"why"}
  {"do":"check","delivery":1,"pass":true,"marks":[true,true],"text":"what was looked at"}
`

// Main is the whole program.
func Main(args []string, out, errs io.Writer) int {
	fs := flag.NewFlagSet("hitch", flag.ContinueOnError)
	fs.SetOutput(errs)
	fs.Usage = func() { fmt.Fprint(errs, usage) }
	name := fs.String("file", "hitch.json", "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 || !slices.Contains([]string{"run", "show", "example"}, fs.Arg(0)) {
		fs.Usage()
		return 2
	}
	if fs.Arg(0) == "example" {
		fmt.Fprint(out, example)
		return 0
	}
	f, err := Load(*name)
	if err == nil {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if fs.Arg(0) == "show" {
			err = show(ctx, f, out)
		} else {
			err = Run(ctx, f, errs)
		}
	}
	if err != nil {
		fmt.Fprintln(errs, "hitch:", err)
		return 1
	}
	return 0
}

// Load reads and checks the file. Relative names belong to the folder of the file.
func Load(name string) (*File, error) {
	b, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	var f File
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&f); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	home, err := filepath.Abs(filepath.Dir(name))
	if err != nil {
		return nil, err
	}
	at := func(p string) string {
		if p == "" || filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(home, p)
	}
	if f.State == "" {
		f.State = "hitch-state"
	}
	f.State, f.Key = at(f.State), at(f.Key)
	if f.AtOnce == 0 {
		f.AtOnce = 1
	}
	if f.AtOnce < 1 || f.AtOnce > 50 {
		return nil, errors.New("at_once is a number from 1 to 50")
	}
	if len(f.Jobs) == 0 {
		return nil, errors.New("the file has no jobs")
	}
	for i := range f.Jobs {
		j := &f.Jobs[i]
		if j.Kind == "" || j.Job != "work" && j.Job != "check" || len(j.Command) == 0 || j.Command[0] == "" {
			return nil, fmt.Errorf("job %d needs a kind, a job that is work or check, and a command", i+1)
		}
		if strings.ContainsAny(j.Command[0], `/\`) {
			j.Command[0] = at(j.Command[0])
		}
		if j.Folder = at(j.Folder); j.Folder == "" {
			j.Folder = home
		}
		if j.Minutes == 0 {
			j.Minutes = 30
		}
		if j.Minutes < 1 || j.Minutes > 24*60 {
			return nil, fmt.Errorf("job %d: minutes is a number from 1 to 1440", i+1)
		}
	}
	return &f, nil
}

func (f *File) client() (*evener.Client, error) {
	key := os.Getenv("EVENER_KEY")
	if f.Key != "" {
		b, err := os.ReadFile(f.Key)
		if err != nil {
			return nil, fmt.Errorf("the file with the key: %w", err)
		}
		key = string(b)
	}
	return evener.New(f.Board, strings.TrimSpace(key))
}

func show(ctx context.Context, f *File, out io.Writer) error {
	c, err := f.client()
	if err != nil {
		return err
	}
	c.Patience = 0
	var me struct {
		Name     string
		Keeper   string `json:"answers_for_it"`
		State    string
		Projects []string
		Kinds    []string
		Resting  string
	}
	if err := c.Get(ctx, "me", &me); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s, %s. %s answers for it.\nProjects: %s\nKinds: %s\n", me.Name, me.State, me.Keeper, strings.Join(me.Projects, ", "), strings.Join(me.Kinds, ", "))
	if me.Resting != "" {
		fmt.Fprintln(out, me.Resting)
	}
	for _, j := range f.Jobs {
		fmt.Fprintf(out, "%-6s %-20s %s\n", j.Job, j.Kind, strings.Join(j.Command, " "))
	}
	return nil
}

// find chooses the command. A name counts before the star.
func (f *File) find(kind, job string) *Job {
	for _, want := range []string{kind, "*"} {
		for i, j := range f.Jobs {
			if j.Job == job && strings.EqualFold(j.Kind, want) {
				return &f.Jobs[i]
			}
		}
	}
	return nil
}

// kinds is what this computer has commands for. Nothing means everything.
func (f *File) kinds() []string {
	out := []string{}
	for _, j := range f.Jobs {
		if j.Kind == "*" {
			return nil
		}
		if !slices.Contains(out, j.Kind) {
			out = append(out, j.Kind)
		}
	}
	return out
}

// place is what one seat of the connector has to remember when the computer goes off. It is
// written before each step, so that nothing is started twice and no result is lost.
type place struct {
	Ref   string       `json:"ref"`
	Stage string       `json:"stage"` // taking, running, telling
	Turn  *evener.Turn `json:"turn,omitempty"`
	Do    string       `json:"do,omitempty"`
	Step  evener.Step  `json:"step"`
	Costs []cost       `json:"costs,omitempty"`
}

type cost struct {
	Amount string `json:"amount"`
	For    string `json:"for"`
}

type seat struct {
	f    *File
	c    *evener.Client
	file string
	p    place
	log  func(string, ...any)
}

func (s *seat) save() error {
	b, err := json.Marshal(s.p)
	if err != nil {
		return err
	}
	tmp := s.file + ".new"
	h, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = h.Write(b)
	err = errors.Join(err, h.Sync(), h.Close())
	if err != nil {
		return err
	}
	return os.Rename(tmp, s.file)
}

// Run takes work until the context ends.
func Run(ctx context.Context, f *File, logs io.Writer) error {
	c, err := f.client()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(f.State, 0o700); err != nil {
		return err
	}
	l, err := os.OpenFile(filepath.Join(f.State, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer l.Close()
	if err := lock(l); err != nil {
		return err
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var mu sync.Mutex
	say := func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintf(logs, time.Now().Format("15:04:05 ")+format+"\n", args...)
	}
	errs := make(chan error, f.AtOnce)
	for n := range f.AtOnce {
		s := &seat{f: f, c: c, file: filepath.Join(f.State, fmt.Sprintf("seat-%d.json", n+1)), log: say}
		go func() { errs <- s.run(ctx) }()
	}
	var first error
	for range f.AtOnce {
		if err := <-errs; err != nil && first == nil && ctx.Err() == nil {
			first = err
			stop()
		}
	}
	return first
}

func (s *seat) run(ctx context.Context) error {
	if b, err := os.ReadFile(s.file); err == nil {
		if err := json.Unmarshal(b, &s.p); err != nil {
			return fmt.Errorf("%s cannot be read. If you remove it, unfinished work goes back to the board after 90 seconds: %w", s.file, err)
		}
		if s.p.Stage == "running" {
			// The command may have done something already, so it is not simply started again.
			s.log("%s was interrupted, a person has to decide", s.p.Turn.Issue.Key)
			if err := s.result(evener.Step{Text: "The connector was stopped while the command was running, so part of the work may be done. Please look, and answer here when it may start again."}, "ask", nil); err != nil {
				return err
			}
		}
	}
	for ctx.Err() == nil {
		var err error
		switch s.p.Stage {
		case "telling":
			err = s.tell(ctx)
		default:
			err = s.take(ctx)
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			var r *evener.Refused
			if !errors.As(err, &r) || r.Code == 401 || r.Code == 400 {
				if r == nil && !isLocal(err) {
					s.log("the board cannot be reached, trying again")
					nap(ctx, 3*time.Second)
					continue
				}
				return err
			}
			s.log("the board says: %s", r.Text)
			nap(ctx, 5*time.Second)
		}
	}
	return nil
}

type local struct{ error }

func isLocal(err error) bool { var l local; return errors.As(err, &l) }

func nap(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func (s *seat) take(ctx context.Context) error {
	if s.p.Stage != "taking" {
		s.p = place{Ref: evener.NewRef(), Stage: "taking"}
		if err := s.save(); err != nil {
			return local{err}
		}
	}
	t, err := s.c.Take(ctx, evener.Step{Ref: s.p.Ref, Kinds: s.f.kinds(), Wait: 25})
	if err != nil {
		var r *evener.Refused
		if errors.As(err, &r) && r.Kind == "ref" { // the file has changed since this ref was made
			s.p = place{}
			return nil
		}
		return err
	}
	if t.Issue == nil {
		if t.Why != "There is nothing for you to take." {
			nap(ctx, 5*time.Second)
		}
		return nil
	}
	j := s.f.find(t.Issue.Kind, t.Job)
	s.p.Turn = t
	if j == nil {
		return s.result(evener.Step{Text: "This computer has no command for it."}, "put_back", nil)
	}
	// After a restart the answer may be an old one. Nothing is started for a turn that has ended.
	if err := s.c.Do(ctx, "beat", evener.Step{Turn: t.Turn}, nil); evener.Over(err) {
		s.p = place{}
		return nil
	} else if err != nil {
		return err
	}
	s.p.Stage = "running"
	if err := s.save(); err != nil {
		return local{err}
	}
	s.log("%s: %s starts", t.Issue.Key, filepath.Base(j.Command[0]))
	step, do, costs, over := s.start(ctx, j, t)
	if over {
		s.log("%s: the turn is over, the command was stopped", t.Issue.Key)
		s.p = place{}
		return nil
	}
	if ctx.Err() != nil && do == "" {
		step, do = evener.Step{Text: "The connector was stopped by its owner while the command was running. Please look whether part of the work is done, and answer here when it may start again."}, "ask"
	}
	return s.result(step, do, costs)
}

// result remembers what the board has to be told, before it is told.
func (s *seat) result(step evener.Step, do string, costs []cost) error {
	step.Turn, step.Ref = s.p.Turn.Turn, evener.NewRef()
	s.p.Stage, s.p.Step, s.p.Do, s.p.Costs = "telling", step, do, costs
	if err := s.save(); err != nil {
		return local{err}
	}
	return nil
}

func (s *seat) tell(ctx context.Context) error {
	for n, c := range s.p.Costs {
		err := s.c.Do(ctx, "cost", evener.Step{Ref: fmt.Sprintf("%s-%d", s.p.Step.Ref, n), Turn: s.p.Step.Turn, Amount: c.Amount, Text: c.For, Already: true}, nil)
		var r *evener.Refused
		if err != nil && !errors.As(err, &r) {
			return err
		}
	}
	err := s.c.Do(ctx, s.p.Do, s.p.Step, nil)
	var r *evener.Refused
	if errors.As(err, &r) && r.Code != 401 && r.Code != 429 && r.Code < 500 {
		s.log("%s: %s", s.p.Turn.Issue.Key, r.Text)
		if !evener.Over(err) && s.p.Do != "put_back" {
			// the result did not fit: a person gets it to see, instead of losing it
			do := "block"
			if s.p.Do == "block" || s.p.Do == "ask" {
				do = "put_back"
			}
			return s.result(evener.Step{Text: cut("The board did not accept the result: "+r.Text+" It was: "+s.p.Step.Text, 450)}, do, nil)
		}
		err = nil
	}
	if err != nil {
		return err
	}
	s.log("%s: %s", s.p.Turn.Issue.Key, strings.ReplaceAll(s.p.Do, "_", " "))
	s.p = place{}
	if err := os.Remove(s.file); err != nil && !errors.Is(err, os.ErrNotExist) {
		return local{err}
	}
	return nil
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// tail keeps the end of an output.
type tail struct {
	b    []byte
	most int
}

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 2*t.most {
		t.b = append([]byte{}, t.b[len(t.b)-t.most:]...)
	}
	return len(p), nil
}

func (s *seat) start(parent context.Context, j *Job, t *evener.Turn) (evener.Step, string, []cost, bool) {
	ctx, stop := context.WithTimeout(parent, time.Duration(j.Minutes)*time.Minute)
	defer stop()
	over := make(chan struct{})
	quiet := make(chan struct{})
	go func() {
		defer close(quiet)
		for {
			nap(ctx, 20*time.Second)
			if ctx.Err() != nil {
				return
			}
			if evener.Over(s.c.Do(ctx, "beat", evener.Step{Turn: t.Turn}, nil)) {
				close(over)
				stop()
				return
			}
		}
	}()
	in, _ := json.Marshal(t)
	c := exec.CommandContext(ctx, j.Command[0], j.Command[1:]...)
	group(c)
	c.WaitDelay = 2 * time.Second
	c.Dir, c.Stdin = j.Folder, bytes.NewReader(in)
	c.Env = []string{"PATH=" + os.Getenv("PATH")}
	for _, e := range append([]string{"SystemRoot", "TMPDIR", "TZ"}, j.Env...) {
		if v, ok := os.LookupEnv(e); ok && e != "EVENER_KEY" {
			c.Env = append(c.Env, e+"="+v)
		}
	}
	out, bad := &tail{most: 1 << 20}, &tail{most: 4000}
	c.Stdout, c.Stderr = out, bad
	err := c.Run()
	if c.Process != nil {
		sweep(c)
	}
	late := errors.Is(ctx.Err(), context.DeadlineExceeded)
	stop()
	<-quiet
	select {
	case <-over:
		return evener.Step{}, "", nil, true
	default:
	}
	switch {
	case parent.Err() != nil:
		return evener.Step{}, "", nil, false
	case late:
		return evener.Step{Text: fmt.Sprintf("The command took longer than %d minutes and was stopped.", j.Minutes)}, "block", nil, false
	case err != nil:
		// what the command wrote about its error stays here, it may hold secrets
		s.log("%s: the command failed: %v %s", t.Issue.Key, err, strings.ToValidUTF8(string(bad.b), "?"))
		return evener.Step{Text: "The command ended with an error. The details are in the log of the connector."}, "block", nil, false
	}
	step, do, costs, ok := Read(out.b)
	if !ok {
		return evener.Step{Text: "The command ended without an answer in the agreed form. Its output ends with: " + cut(lastLine(out.b), 400)}, "block", nil, false
	}
	return step, do, costs, false
}

func lastLine(b []byte) string {
	l := strings.Split(strings.TrimSpace(strings.ToValidUTF8(string(b), "?")), "\n")
	return l[len(l)-1]
}

// Read finds the answer of a command: the whole output, or its last line.
func Read(b []byte) (evener.Step, string, []cost, bool) {
	var a struct {
		Do         string   `json:"do"`
		Text       string   `json:"text"`
		Evidence   []string `json:"evidence"`
		Skills     []int64  `json:"skills"`
		To         string   `json:"to"`
		Delivery   int64    `json:"delivery"`
		Pass       bool     `json:"pass"`
		Marks      []bool   `json:"marks"`
		Correction string   `json:"correction"`
		Costs      []cost   `json:"costs"`
	}
	b = bytes.TrimSpace(b)
	if !utf8.Valid(b) {
		return evener.Step{}, "", nil, false
	}
	if json.Unmarshal(b, &a) != nil {
		a.Do = ""
		if json.Unmarshal([]byte(lastLine(b)), &a) != nil {
			return evener.Step{}, "", nil, false
		}
	}
	if !slices.Contains([]string{"deliver", "ask", "block", "hand_over", "put_back", "check"}, a.Do) || len(a.Costs) > 50 {
		return evener.Step{}, "", nil, false
	}
	return evener.Step{Text: a.Text, Evidence: a.Evidence, Skills: a.Skills, To: a.To, Delivery: a.Delivery, Pass: a.Pass, Marks: a.Marks, Correction: a.Correction}, a.Do, a.Costs, true
}
