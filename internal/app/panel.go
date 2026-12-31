package app

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/imranbru99/multica-alternative-source-code/internal/platform"
)

func me(c *ctx) who { return who{user: c.UID(), role: c.Role} }

// refs loads what the select fields of a page offer.
func (s *service) refs(t *store, c *ctx) Row {
	ws, sees := c.WSID(), t.sees(c.WSID(), c.UID())
	return Row{
		"Kinds":      t.all("SELECT id,name,checked FROM kinds WHERE workspace_id=? ORDER BY name COLLATE NOCASE", ws),
		"Labels":     t.all("SELECT id,name,tone FROM labels WHERE workspace_id=? ORDER BY name COLLATE NOCASE", ws),
		"Cycles":     t.all("SELECT id,name FROM cycles WHERE workspace_id=? ORDER BY starts_on DESC LIMIT 50", ws),
		"Projects":   t.all("SELECT id,key,name,private FROM projects WHERE id IN ("+sees+") AND closed=0 ORDER BY key", nil...),
		"Mine":       t.all("SELECT id,key,name,private FROM projects WHERE id IN (" + t.writes(ws, c.UID()) + ") ORDER BY private,key"),
		"People":     t.all("SELECT u.id,u.name,m.role FROM members m JOIN users u ON u.id=m.user_id WHERE m.workspace_id=? ORDER BY u.name", ws),
		"Agents":     t.all("SELECT id,name,state FROM agents WHERE workspace_id=? AND state<>'removed' ORDER BY name", ws),
		"Priorities": priorities[1:],
		"States":     states,
		"StateNames": stateNames,
	}
}

func with(a Row, more Row) Row {
	for k, v := range more {
		a[k] = v
	}
	return a
}

// draftFrom reads the form of an issue. c.F parses the form, so it comes first.
func draftFrom(c *ctx) draft {
	d := draft{Title: c.F("title"), Body: c.F("body"), State: c.F("state"), Project: atoi(c.F("project")), Kind: atoi(c.F("kind")), Cycle: atoi(c.F("cycle")), Priority: atoi(c.F("priority"))}
	for _, l := range c.R.Form["label"] {
		d.Labels = append(d.Labels, atoi(l))
	}
	return d
}

func (s *service) pages() {
	m, api := s.a.Member, s.a.API
	m("GET /app/board", "viewer", s.board)
	m("GET /app/list", "viewer", func(c *ctx) error {
		t := s.read()
		f := parseFilter(c.R.URL.Query())
		rows, n := t.list(f, c.WSID(), c.UID(), t.sees(c.WSID(), c.UID()), pageSize)
		if t.err != nil {
			return t.err
		}
		return c.Render("list", with(s.refs(t, c), Row{"Title": "Issues", "F": f, "Query": f.Query(), "Rows": rows, "Total": n, "Prev": f.Page - 1, "Next": f.Page + 1, "More": n > f.Page*pageSize, "Views": s.views(t, c), "Page": "list"}))
	})
	m("GET /app/list/export.csv", "viewer", s.exportIssues)
	m("GET /app/write", "editor", func(c *ctx) error {
		t := s.read()
		r := Row{"Title": "Write an issue", "D": draft{Priority: 3, State: "ready", Kind: atoi(c.F("kind")), Project: atoi(c.F("project"))}}
		if k := c.F("parent"); k != "" {
			p, err := t.findToWrite(c.WSID(), k, me(c))
			if err != nil {
				return err
			}
			r["Parent"], r["D"] = p, draft{Priority: 3, State: "ready", Project: p.I("project_id"), Kind: p.I("kind_id"), Cycle: p.I("cycle_id")}
		}
		return c.Render("write", with(s.refs(t, c), r))
	})
	m("POST /app/write", "editor", func(c *ctx) error {
		d, key := draftFrom(c), ""
		err := s.change(func(t *store) error {
			if k := c.F("parent"); k != "" {
				p, err := t.findToWrite(c.WSID(), k, me(c))
				if err != nil {
					return err
				}
				d.Parent = p.I("id")
			}
			i, err := s.create(t, c.WSID(), d, me(c))
			key = i.S("key")
			return err
		})
		var ue platform.UserError
		if errors.As(err, &ue) { // what was written stays in the form
			t := s.read()
			r := Row{"Title": "Write an issue", "D": d, "Problem": ue.Error()}
			if d.Parent > 0 {
				r["Parent"] = t.issue(d.Parent)
			}
			return c.Render("write", with(s.refs(t, c), r))
		}
		if err != nil {
			return err
		}
		if c.F("more") != "" {
			return c.Go("/app/write?project="+itoa(d.Project)+"&kind="+itoa(d.Kind), key+" is written. Here is the next one.")
		}
		return c.Go("/app/issue/"+key, key+" is written.")
	})
	m("GET /app/issue/{key}", "viewer", func(c *ctx) error {
		return s.issuePage(c, nil)
	})
	m("POST /app/drag", "editor", func(c *ctx) error {
		err := s.change(func(t *store) error {
			i, err := t.findToWrite(c.WSID(), c.F("key"), me(c))
			if err != nil {
				return err
			}
			after := int64(0)
			if k := c.F("after"); k != "" {
				a, err := t.find(c.WSID(), k, me(c))
				if err != nil {
					return err
				}
				after = a.I("id")
			}
			return s.drag(t, i, c.F("state"), after, me(c))
		})
		var ue platform.UserError
		if errors.As(err, &ue) {
			return c.JSON(422, Row{"error": ue.Error()})
		}
		if errors.Is(err, errNotFound) || errors.Is(err, platform.ErrForbidden) {
			return c.JSON(403, Row{"error": "You may not move this card."})
		}
		if err != nil {
			return err
		}
		return c.JSON(200, Row{"ok": true})
	})
	s.issueSteps(m)
	s.inboxPages(m)
	s.agentPages(m)
	s.skillPages(m)
	s.projectPages(m)
	s.importPages(m)

	m("GET /app/plan", "viewer", func(c *ctx) error {
		t, ws := s.read(), c.WSID()
		sees := t.sees(ws, c.UID())
		now := time.Now()
		scope := "SELECT id FROM projects WHERE workspace_id=" + itoa(ws)
		if p := t.one("SELECT id FROM projects WHERE workspace_id=? AND key=? AND id IN ("+sees+")", ws, strings.ToUpper(c.F("project"))); p != nil {
			scope = itoa(p.I("id"))
		}
		open := t.int("SELECT COUNT(*) FROM issues WHERE workspace_id=? AND state NOT IN ('done','dropped','backlog') AND project_id IN ("+scope+") AND project_id IN ("+sees+")", ws)
		kinds := t.all("SELECT id,name FROM kinds WHERE workspace_id=? ORDER BY name COLLATE NOCASE", ws)
		for _, k := range kinds {
			k["Usual"] = t.usually(ws, 0, k.I("id"), sees)
			k["open"] = t.int("SELECT COUNT(*) FROM issues WHERE workspace_id=? AND kind_id=? AND state NOT IN ('done','dropped') AND project_id IN ("+sees+")", ws, k.I("id"))
		}
		cycles := t.all("SELECT * FROM cycles WHERE workspace_id=? ORDER BY starts_on DESC LIMIT 12", ws)
		z := t.zone(ws)
		today := now.In(z).Format("2006-01-02")
		for _, y := range cycles {
			r := t.one("SELECT COUNT(*) AS n,COALESCE(SUM(state='done'),0) AS done,COALESCE(SUM(state='dropped'),0) AS dropped,COALESCE(SUM(state IN ('doing','check','waiting')),0) AS moving FROM issues WHERE cycle_id=? AND project_id IN ("+sees+")", y.I("id"))
			with(y, r)
			y["done"], y["n"], y["dropped"], y["moving"] = r.I("done"), r.I("n"), r.I("dropped"), r.I("moving")
			y["phase"] = "past"
			if y.S("ends_on") >= today {
				y["phase"] = "coming"
				if y.S("starts_on") <= today {
					y["phase"] = "now"
					a, _ := time.ParseInLocation("2006-01-02", today, z)
					b, _ := time.ParseInLocation("2006-01-02", y.S("ends_on"), z)
					y["left"] = int(b.Sub(a).Hours()/24+0.5) + 1
				}
			}
		}
		if t.err != nil {
			return t.err
		}
		return c.Render("plan", with(s.refs(t, c), Row{"Title": "Plan", "Pace": t.pace(ws, sees, scope, open, now), "KindRows": kinds, "CycleRows": cycles, "Picked": strings.ToUpper(c.F("project")), "Enough": enough, "Zone": z.String()}))
	})
	m("GET /app/report", "viewer", func(c *ctx) error {
		t := s.read()
		r, err := t.report(c.WSID(), t.sees(c.WSID(), c.UID()), c.F("day"), time.Now())
		if err != nil {
			return err
		}
		return c.Render("report", Row{"Title": "Report of the day", "R": r})
	})
	m("GET /app/report/export.csv", "viewer", func(c *ctx) error {
		t := s.read()
		r, err := t.report(c.WSID(), t.sees(c.WSID(), c.UID()), c.F("day"), time.Now())
		if err != nil {
			return err
		}
		return writeCSV(c, "report-"+r.Day, []string{"what", "issue", "title", "who", "text", "at"}, func(add func([]string)) error {
			for _, g := range []struct {
				what string
				rows []Row
			}{{"closed", r.Closed}, {"dropped", r.Dropped}, {"returned", r.Returned}, {"question", r.Asked}, {"connection lost", r.Lost}} {
				for _, x := range g.rows {
					add([]string{g.what, x.S("key"), x.S("title"), x.S("person") + x.S("agent"), x.S("text"), time.Unix(x.I("created_at"), 0).UTC().Format(time.RFC3339)})
				}
			}
			return nil
		})
	})
	m("POST /app/views", "viewer", func(c *ctx) error {
		page := c.F("page")
		if page != "board" {
			page = "list"
		}
		v, err := url.ParseQuery(c.F("query"))
		if err != nil {
			return fail("This view cannot be saved.")
		}
		q := parseFilter(v).Query()
		return s.done(c, "/app/"+page+"?"+q, "The view is saved.", func(t *store) error {
			n, err := line("The name", c.F("name"), 40)
			if err != nil {
				return err
			}
			if t.int("SELECT COUNT(*) FROM views WHERE workspace_id=? AND user_id=?", c.WSID(), c.UID()) >= 50 {
				return fail("You have 50 views already.")
			}
			t.insert("views", Row{"workspace_id": c.WSID(), "user_id": c.UID(), "name": n, "page": page, "query": q, "shared": c.F("shared") != "" && c.Can("editor")})
			return nil
		})
	})
	m("POST /app/views/{id}/delete", "viewer", func(c *ctx) error {
		return s.done(c, "/app/list", "The view is gone.", func(t *store) error {
			if t.run("DELETE FROM views WHERE id=? AND workspace_id=? AND (user_id=? OR shared=1 AND ?)", c.ID("id"), c.WSID(), c.UID(), c.Can("manager")) == 0 {
				return errNotFound
			}
			return nil
		})
	})

	// The interface for people and their scripts. A key is worth what its person may do.
	api("GET /api/v1/issues", "viewer", func(c *ctx) error {
		t := s.read()
		f := parseFilter(c.R.URL.Query())
		rows, n := t.list(f, c.WSID(), c.UID(), t.sees(c.WSID(), c.UID()), pageSize)
		if t.err != nil {
			return t.err
		}
		out := []Row{}
		for _, r := range rows {
			out = append(out, brief(r))
		}
		return c.JSON(200, Row{"data": out, "total": n, "page": f.Page})
	})
	api("GET /api/v1/issues/{key}", "viewer", func(c *ctx) error {
		t := s.read()
		i, err := t.find(c.WSID(), c.R.PathValue("key"), me(c))
		if err != nil {
			return err
		}
		return c.JSON(200, with(brief(i), Row{"body": i.S("body"), "version": i.I("version"), "why_assigned": i.S("why")}))
	})
	api("POST /api/v1/issues", "editor", func(c *ctx) error {
		var in struct {
			Project, Kind, Title, Body, State, Priority string
			Labels                                      []string
		}
		if err := readJSON(c.R, &in); err != nil {
			return err
		}
		var i Row
		err := s.change(func(t *store) error {
			d := draft{Title: in.Title, Body: in.Body, State: in.State, Priority: 3}
			d.Project = t.one("SELECT id FROM projects WHERE workspace_id=? AND key=?", c.WSID(), strings.ToUpper(in.Project)).I("id")
			d.Kind = t.one("SELECT id FROM kinds WHERE workspace_id=? AND name=? COLLATE NOCASE", c.WSID(), in.Kind).I("id")
			for n, p := range priorities {
				if n > 0 && strings.EqualFold(p, in.Priority) {
					d.Priority = int64(n)
				}
			}
			for _, l := range in.Labels {
				d.Labels = append(d.Labels, t.one("SELECT id FROM labels WHERE workspace_id=? AND name=? COLLATE NOCASE", c.WSID(), l).I("id"))
			}
			var err error
			i, err = s.create(t, c.WSID(), d, me(c))
			return err
		})
		if err != nil {
			return err
		}
		return c.JSON(201, brief(i))
	})
	api("POST /api/v1/issues/{key}/comments", "editor", func(c *ctx) error {
		var in struct{ Text string }
		if err := readJSON(c.R, &in); err != nil {
			return err
		}
		id := int64(0)
		err := s.change(func(t *store) error {
			i, err := t.findToWrite(c.WSID(), c.R.PathValue("key"), me(c))
			if err != nil {
				return err
			}
			id, err = s.comment(t, i, me(c), "", in.Text)
			return err
		})
		if err != nil {
			return err
		}
		return c.JSON(201, Row{"id": id})
	})
}

func readJSON(r *http.Request, v any) error {
	if err := jsonDecode(io.LimitReader(r.Body, maxBody), v); err != nil {
		return fail("Send a JSON object with the fields of the documentation.")
	}
	return nil
}

// done runs a change and goes to a page with a message.
func (s *service) done(c *ctx, to, msg string, f func(*store) error) error {
	if err := s.change(f); err != nil {
		return err
	}
	return c.Go(to, msg)
}

func (s *service) views(t *store, c *ctx) []Row {
	return t.all("SELECT v.*,v.user_id=?1 AS own FROM views v WHERE v.workspace_id=?2 AND (v.user_id=?1 OR v.shared=1) ORDER BY v.name COLLATE NOCASE LIMIT 60", c.UID(), c.WSID())
}

type column struct {
	State, Name string
	Rows        []Row
	Total, Rest int64
}

const cardsShown = 40

func (s *service) board(c *ctx) error {
	t := s.read()
	f := parseFilter(c.R.URL.Query())
	f.State, f.Page, f.Sort = "", 1, ""
	query := f.Query()
	f.Sort = "board"
	sees := t.sees(c.WSID(), c.UID())
	cols := []column{}
	for _, st := range states[:6] {
		g := f
		g.State = st
		if st == "done" {
			g.Sort = ""
		}
		rows, n := t.list(g, c.WSID(), c.UID(), sees, cardsShown)
		cols = append(cols, column{State: st, Name: stateNames[st], Rows: rows, Total: n, Rest: n - int64(len(rows))})
	}
	if t.err != nil {
		return t.err
	}
	return c.Render("board", with(s.refs(t, c), Row{"Title": "Board", "F": f, "Query": query, "Cols": cols, "Write": c.Can("editor"), "Views": s.views(t, c), "Page": "board"}))
}

// dashboard is the first page: what waits for me, and what the others are doing.
func (s *service) dashboard(c *ctx) (string, Row, error) {
	t, ws, uid := s.read(), c.WSID(), c.UID()
	sees := t.sees(ws, uid)
	mine, _ := t.list(filter{State: "open", Who: "me", Sort: "priority", Page: 1}, ws, uid, sees, 12)
	asks := t.all("SELECT a.id,a.text,a.created_at,a.what,g.name AS agent,u.name AS person,p.key||'-'||i.num AS key,i.title FROM asks a JOIN issues i ON i.id=a.issue_id JOIN projects p ON p.id=i.project_id LEFT JOIN agents g ON g.id=a.agent_id LEFT JOIN users u ON u.id=a.user_id WHERE a.workspace_id=? AND a.answered_at=0 AND a.to_user=? AND i.project_id IN ("+sees+") ORDER BY a.id LIMIT 12", ws, uid)
	checks := []Row{}
	if c.Can("editor") {
		rows, _ := t.list(filter{State: "check", Sort: "priority", Page: 1}, ws, uid, t.writes(ws, uid), 40)
		for _, i := range rows {
			if len(checks) < 8 && t.did(i, who{user: uid}) == "" {
				checks = append(checks, i)
			}
		}
	}
	now := t.all("SELECT g.id,g.job,g.started_at,a.name AS agent,u.name AS person,g.agent_id,g.user_id,p.key||'-'||i.num AS key,i.title FROM stints g JOIN issues i ON i.id=g.issue_id JOIN projects p ON p.id=i.project_id LEFT JOIN agents a ON a.id=g.agent_id LEFT JOIN users u ON u.id=g.user_id WHERE g.workspace_id=? AND g.open=1 AND i.project_id IN ("+sees+") ORDER BY g.id DESC LIMIT 12", ws)
	last := t.all("SELECT h.what,h.text,h.created_at,a.name AS agent,u.name AS person,h.agent_id,h.user_id,p.key||'-'||i.num AS key,i.title FROM history h JOIN issues i ON i.id=h.issue_id JOIN projects p ON p.id=i.project_id LEFT JOIN agents a ON a.id=h.agent_id LEFT JOIN users u ON u.id=h.user_id WHERE h.workspace_id=? AND i.project_id IN ("+sees+") ORDER BY h.id DESC LIMIT 14", ws)
	count := func(st string) int64 {
		return t.int("SELECT COUNT(*) FROM issues WHERE workspace_id=? AND state=? AND project_id IN ("+sees+")", ws, st)
	}
	stats := []Row{}
	for _, st := range []string{"ready", "doing", "waiting", "check"} {
		stats = append(stats, Row{"name": stateNames[st], "n": count(st), "state": st})
	}
	r := Row{"Title": "Today", "Mine": mine, "Asks": asks, "Checks": checks, "Now": now, "Last": last, "Stats": stats, "Write": c.Can("editor"),
		"Done": t.int("SELECT COUNT(*) FROM issues WHERE workspace_id=? AND state='done' AND closed_at>=? AND project_id IN ("+sees+")", ws, dayStart(time.Now().In(t.zone(ws)), t.zone(ws)).Unix())}
	return "today", r, t.err
}

func (s *service) inboxPages(m func(string, string, platform.Handler)) {
	m("GET /app/inbox", "viewer", func(c *ctx) error {
		t := s.read()
		sees := t.sees(c.WSID(), c.UID())
		all := c.F("all") != ""
		rows := t.all("SELECT x.*,p.key||'-'||i.num AS key,i.title,a.name AS agent FROM inbox x JOIN issues i ON i.id=x.issue_id JOIN projects p ON p.id=i.project_id LEFT JOIN agents a ON a.id=x.agent_id WHERE x.user_id=? AND x.workspace_id=? AND i.project_id IN ("+sees+") AND (x.done_at=0 OR ?) ORDER BY x.done_at>0,x.id DESC LIMIT 200", c.UID(), c.WSID(), all)
		if t.err != nil {
			return t.err
		}
		return c.Render("inbox", Row{"Title": "Inbox", "Rows": rows, "All": all, "Mail": t.int("SELECT COALESCE(MAX(mail),0) FROM prefs WHERE user_id=?", c.UID()) > 0})
	})
	m("POST /app/inbox/{id}/done", "viewer", func(c *ctx) error {
		return s.done(c, "/app/inbox", "Put away.", func(t *store) error {
			if t.run("UPDATE inbox SET done_at=? WHERE id=? AND user_id=? AND workspace_id=?", platform.Now(), c.ID("id"), c.UID(), c.WSID()) == 0 {
				return errNotFound
			}
			return nil
		})
	})
	m("POST /app/inbox/clear", "viewer", func(c *ctx) error {
		return s.done(c, "/app/inbox", "Everything that needed no answer is put away.", func(t *store) error {
			t.run("UPDATE inbox SET done_at=? WHERE user_id=? AND workspace_id=? AND done_at=0 AND what NOT IN ('ask','check')", platform.Now(), c.UID(), c.WSID())
			return nil
		})
	})
	m("POST /app/inbox/mail", "viewer", func(c *ctx) error {
		on := c.F("mail") != ""
		return s.done(c, "/app/inbox", map[bool]string{true: "You get a mail when something waits for you.", false: "No more mails."}[on], func(t *store) error {
			t.run("INSERT INTO prefs(user_id,mail) VALUES(?,?) ON CONFLICT(user_id) DO UPDATE SET mail=excluded.mail", c.UID(), on)
			return nil
		})
	})
}

func (s *service) importPages(m func(string, string, platform.Handler)) {
	m("GET /app/import", "editor", func(c *ctx) error {
		t := s.read()
		return c.Render("import", with(s.refs(t, c), Row{"Title": "Import issues", "Ref": platform.Token(12), "Picked": int64(0)}))
	})
	m("POST /app/import", "editor", func(c *ctx) error {
		text := c.F("csv")
		ref, pid := c.F("ref"), atoi(c.F("project"))
		if f, _, err := c.R.FormFile("file"); err == nil {
			defer f.Close()
			b, err := io.ReadAll(io.LimitReader(f, 5<<20))
			if err != nil {
				return fail("The file could not be read.")
			}
			if len(b) > 0 {
				text = string(b)
			}
		}
		t := s.read()
		if !t.canWrite(pid, c.UID()) || t.int("SELECT COUNT(*) FROM projects WHERE id=? AND workspace_id=?", pid, c.WSID()) == 0 {
			return fail("Choose a project in which you may write.")
		}
		ds, bad := t.readIssues(c.WSID(), pid, []byte(text))
		show := func() error {
			return c.Render("import", with(s.refs(t, c), Row{"Title": "Import issues", "Ref": ref, "Text": text, "Picked": pid, "Drafts": ds, "Bad": bad, "Looked": true}))
		}
		if len(bad) > 0 || c.F("go") == "" || len(ref) < 8 || len(ref) > 64 {
			return show()
		}
		n := int64(0)
		err := s.change(func(t *store) error {
			if o := t.one("SELECT n FROM imports WHERE workspace_id=? AND ref=?", c.WSID(), ref); o != nil {
				n = o.I("n") // the button was pressed twice
				return nil
			}
			if err := s.room(t, c.WSID(), int64(len(ds))); err != nil {
				return err
			}
			for _, d := range ds {
				if _, err := s.create(t, c.WSID(), d, me(c)); err != nil {
					return err
				}
				n++
			}
			t.insert("imports", Row{"workspace_id": c.WSID(), "ref": ref, "n": n, "created_at": platform.Now()})
			return nil
		})
		if err != nil {
			return err
		}
		c.Audit("issues.import", fmt.Sprint(n))
		return c.Go("/app/list?sort=new", fmt.Sprintf("%d issues are written.", n))
	})
}
