package app

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/imranbru99/multica-alternative-source-code/internal/platform"
)

// Row is one record.
type Row = platform.Row

type querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// store offers the same small helpers for the database and for a transaction.
// The first error is kept, so that a longer change can check it once at the end.
type store struct {
	q    querier
	err  error
	now  int64          // seconds of the server clock, see boardClock
	wake map[int64]bool // agents
	seen map[int64]bool // people whose pages are out of date
	then []func()       // done after the commit
}

func (t *store) fail(err error) {
	if t.err == nil && err != nil {
		t.err = err
	}
}

func (t *store) all(q string, args ...any) []Row {
	rows, err := t.q.QueryContext(context.Background(), q, args...)
	if err != nil {
		t.fail(err)
		return nil
	}
	defer rows.Close()
	cols, err := rows.Columns()
	t.fail(err)
	out := []Row{}
	for rows.Next() {
		vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.fail(err)
			return nil
		}
		r := Row{}
		for i, c := range cols {
			if b, ok := vals[i].([]byte); ok {
				r[c] = string(b)
			} else {
				r[c] = vals[i]
			}
		}
		out = append(out, r)
	}
	t.fail(rows.Err())
	return out
}

func (t *store) one(q string, args ...any) Row {
	if rs := t.all(q, args...); len(rs) > 0 {
		return rs[0]
	}
	return nil
}

func (t *store) int(q string, args ...any) int64 {
	for _, v := range t.one(q, args...) {
		return Row{"n": v}.I("n")
	}
	return 0
}

// run executes a statement and returns the number of records it touched.
func (t *store) run(q string, args ...any) int64 {
	if t.err != nil {
		return 0
	}
	r, err := t.q.ExecContext(context.Background(), q, args...)
	if err != nil {
		t.fail(err)
		return 0
	}
	n, err := r.RowsAffected()
	t.fail(err)
	return n
}

// insert adds a record. Column names come from code, never from outside.
func (t *store) insert(table string, r Row) int64 {
	if t.err != nil {
		return 0
	}
	cols, marks, args := []string{}, []string{}, []any{}
	for k, v := range r {
		cols, marks, args = append(cols, k), append(marks, "?"), append(args, v)
	}
	res, err := t.q.ExecContext(context.Background(), "INSERT INTO "+table+"("+strings.Join(cols, ",")+") VALUES("+strings.Join(marks, ",")+")", args...)
	if err != nil {
		t.fail(err)
		return 0
	}
	n, err := res.LastInsertId()
	t.fail(err)
	return n
}

// read gives access without a transaction.
func (s *service) read() *store { return &store{q: s.a.DB, now: s.clock.now()} }

// change runs f in one transaction. Everything that belongs together is written together,
// so a crash leaves either all of it or nothing. Events wake their agents after the commit.
func (s *service) change(f func(*store) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.a.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t := &store{q: tx, now: s.clock.now(), wake: map[int64]bool{}, seen: map[int64]bool{}}
	if err := f(t); err != nil {
		return err
	}
	if t.err != nil {
		return t.err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.bells.ring(t.wake)
	for u := range t.seen {
		s.a.Hub.Publish(fmt.Sprintf("user:%d", u), "board", Row{})
	}
	for _, f := range t.then {
		go f()
	}
	return nil
}

// boardClock counts the seconds during which the server was running. The time after which a silent
// agent loses its work is written in it: nobody loses work because the server was down, or
// because the clock of the computer was wrong or corrected.
type boardClock struct {
	base  int64
	start time.Time // its monotonic part is what counts
}

func (c *boardClock) now() int64 { return c.base + int64(time.Since(c.start)/time.Second) }

func (s *service) openClock() error {
	t := s.read0()
	base := t.int("SELECT n FROM boardclock WHERE id=1")
	if base == 0 {
		base = 1000
	}
	s.clock = &boardClock{base: base, start: time.Now()}
	return t.err
}

func (s *service) read0() *store { return &store{q: s.a.DB} }

func (s *service) saveClock() {
	n := s.clock.now()
	if n == s.saved {
		return
	}
	s.saved = n
	_, _ = s.a.DB.Run("INSERT INTO boardclock(id,n) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET n=max(n,excluded.n)", n)
}
