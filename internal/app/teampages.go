package app

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/imranbru99/multica-alternative-source-code/internal/platform"
)

type router = func(pattern, min string, h platform.Handler)

func (s *service) agentPages(m router) {
	m("GET /app/crew", "viewer", func(c *ctx) error {
		t := s.read()
		sees := t.sees(c.WSID(), c.UID())
		rows := t.workload(c.WSID(), sees, platform.Now()-14*86400)
		if t.err != nil {
			return t.err
		}
		return c.Render("crew", with(s.refs(t, c), Row{"Title": "People and agents", "Load": rows, "Now": platform.Now(), "Hidden": t.int("SELECT COUNT(*) FROM projects WHERE workspace_id=? AND id NOT IN ("+sees+")", c.WSID()) > 0, "Manage": c.Can("manager"), "Currency": t.currency(c.WSID())}))
	})
	form := func(c *ctx) profile {
		p := profile{Name: c.F("name"), About: c.F("about"), Hours: c.F("hours"), Budget: c.F("budget"), Keeper: atoi(c.F("keeper")), AtOnce: atoi(c.F("at_once")), Pick: c.F("may_pick") != "", Check: c.F("may_check") != "", Open: c.F("may_open") != "", Hand: c.F("may_hand") != ""}
		for _, k := range c.R.Form["kinds"] {
			p.Kinds = append(p.Kinds, atoi(k))
		}
		return p
	}
	m("POST /app/crew", "manager", func(c *ctx) error {
		id, p := int64(0), form(c)
		err := s.change(func(t *store) error {
			var err error
			id, err = s.saveAgent(t, c.WSID(), 0, p, c.UID())
			if err != nil {
				return err
			}
			for _, x := range c.R.Form["projects"] {
				if q := atoi(x); t.canWrite(q, c.UID()) && t.int("SELECT COUNT(*) FROM projects WHERE id=? AND workspace_id=?", q, c.WSID()) > 0 {
					t.run("INSERT INTO agent_projects(agent_id,project_id) VALUES(?,?) ON CONFLICT DO NOTHING", id, q)
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		c.Audit("agent.create", p.Name)
		return c.Go("/app/agent/"+itoa(id), "The agent is part of the team. Now give it a key.")
	})
	page := func(c *ctx, key string) error {
		t := s.read()
		g := t.one("SELECT a.*,u.name AS keeper FROM agents a LEFT JOIN users u ON u.id=a.keeper_id WHERE a.id=? AND a.workspace_id=? AND a.state<>'removed'", c.ID("id"), c.WSID())
		if g == nil {
			return errNotFound
		}
		sees := t.sees(c.WSID(), c.UID())
		id := g.I("id")
		month := t.monthOf(c.WSID())
		kinds, seats := map[int64]bool{}, []Row{}
		for _, k := range t.all("SELECT kind_id FROM agent_kinds WHERE agent_id=?", id) {
			kinds[k.I("kind_id")] = true
		}
		seats = t.all("SELECT p.key,p.name FROM projects p JOIN agent_projects x ON x.project_id=p.id WHERE x.agent_id=? AND p.id IN ("+sees+") ORDER BY p.key", id)
		stints := t.all("SELECT g.*,p.key||'-'||i.num AS key,i.title FROM stints g JOIN issues i ON i.id=g.issue_id JOIN projects p ON p.id=i.project_id WHERE g.agent_id=? AND i.project_id IN ("+sees+") ORDER BY g.id DESC LIMIT 25", id)
		for _, x := range stints {
			x["time"] = spell(x.I("secs"))
			if x.B("open") {
				x["time"] = spell(max(0, platform.Now()-x.I("started_at")))
			}
		}
		costs := t.all("SELECT p.key||'-'||i.num AS key,i.title,SUM(c.amount) AS n FROM costs c JOIN issues i ON i.id=c.issue_id JOIN projects p ON p.id=i.project_id WHERE c.agent_id=? AND c.month=? AND i.project_id IN ("+sees+") GROUP BY i.id ORDER BY n DESC LIMIT 10", id, month)
		for _, x := range costs {
			x["cost"] = amount(x.I("n"))
		}
		boss := c.Can("manager") || g.I("keeper_id") == c.UID() && c.Can("editor")
		r := Row{"Title": g.S("name"), "G": g, "KindsOn": kinds, "Seats": seats, "Stints": stints, "Costs": costs, "Spent": amount(t.spent(id, month)), "Budget": amount(g.I("budget")), "SpentRaw": t.spent(id, month), "Currency": t.currency(c.WSID()),
			"Keys": t.all("SELECT k.*,u.name AS by_name FROM agent_keys k LEFT JOIN users u ON u.id=k.created_by WHERE k.agent_id=? ORDER BY k.id", id), "Key": key, "Boss": boss, "Manage": c.Can("manager"), "Resting": t.idle(g, time.Now()), "Base": strings.TrimRight(s.a.Cfg.BaseURL, "/"), "Zone": t.zone(c.WSID()).String()}
		if t.err != nil {
			return t.err
		}
		return c.Render("agent", with(s.refs(t, c), r))
	}
	m("GET /app/agent/{id}", "viewer", func(c *ctx) error { return page(c, "") })
	// own runs a step that a manager or the person who answers for the agent may do.
	own := func(c *ctx, f func(t *store, g Row) error) error {
		return s.change(func(t *store) error {
			g := t.one("SELECT * FROM agents WHERE id=? AND workspace_id=? AND state<>'removed'", c.ID("id"), c.WSID())
			if g == nil {
				return errNotFound
			}
			if !c.Can("manager") && g.I("keeper_id") != c.UID() {
				return platform.ErrForbidden
			}
			return f(t, g)
		})
	}
	m("POST /app/agent/{id}", "manager", func(c *ctx) error {
		p := form(c)
		err := own(c, func(t *store, g Row) error {
			_, err := s.saveAgent(t, c.WSID(), g.I("id"), p, c.UID())
			return err
		})
		if err != nil {
			return err
		}
		c.Audit("agent.update", p.Name)
		return c.Go("/app/agent/"+c.R.PathValue("id"), "Saved.")
	})
	m("POST /app/agent/{id}/key", "editor", func(c *ctx) error {
		key := ""
		if err := own(c, func(t *store, g Row) error {
			var err error
			key, err = t.newKey(g.I("id"), c.F("label"), c.UID())
			return err
		}); err != nil {
			return err
		}
		c.Audit("agent.key", c.R.PathValue("id"))
		return page(c, key)
	})
	m("POST /app/agent/{id}/key/{key}/remove", "editor", func(c *ctx) error {
		if err := own(c, func(t *store, g Row) error {
			if t.run("DELETE FROM agent_keys WHERE id=? AND agent_id=?", c.ID("key"), g.I("id")) == 0 {
				return errNotFound
			}
			return nil
		}); err != nil {
			return err
		}
		c.Audit("agent.key.remove", c.R.PathValue("id"))
		return c.Go("/app/agent/"+c.R.PathValue("id"), "The key does not work any more.")
	})
	m("POST /app/agent/{id}/state", "editor", func(c *ctx) error {
		do := c.F("do")
		to, msg := "/app/agent/"+c.R.PathValue("id"), ""
		if err := own(c, func(t *store, g Row) error {
			switch do {
			case "pause":
				msg = "Paused. What it had in hand is free again."
				s.stopAgent(t, g, "paused", "Paused by "+c.User.S("name")+".", c.UID())
			case "resume":
				if !t.editor(c.WSID(), g.I("keeper_id")) {
					return fail("Choose first who answers for the agent.")
				}
				msg = "Active again."
				t.run("UPDATE agents SET state='active',why='' WHERE id=?", g.I("id"))
				t.wake[g.I("id")] = true
			case "remove":
				if !c.Can("manager") {
					return platform.ErrForbidden
				}
				msg, to = g.S("name")+" has left the team. What it did stays readable.", "/app/crew"
				s.stopAgent(t, g, "removed", "", c.UID())
			default:
				return errNotFound
			}
			return nil
		}); err != nil {
			return err
		}
		c.Audit("agent."+do, c.R.PathValue("id"))
		return c.Go(to, msg)
	})
}

func (s *service) skillPages(m router) {
	m("GET /app/skills", "viewer", func(c *ctx) error {
		t := s.read()
		sees := t.sees(c.WSID(), c.UID())
		rows := t.all("SELECT s.*,p.key AS project,k.name AS kind,(SELECT COUNT(*) FROM skill_versions v WHERE v.skill_id=s.id AND v.state='waiting') AS waiting,(SELECT COUNT(*) FROM skill_issues x JOIN issues i ON i.id=x.issue_id WHERE x.skill_id=s.id AND x.what='origin' AND i.project_id IN (" + sees + ")) AS origins FROM skills s LEFT JOIN projects p ON p.id=s.project_id LEFT JOIN kinds k ON k.id=s.kind_id WHERE s.id IN (" + t.skillsFor(c.WSID(), c.UID()) + ") ORDER BY waiting DESC,s.off,s.title COLLATE NOCASE")
		for _, r := range rows {
			u, f := t.helped(r.I("id"), sees)
			r["used"], r["first"] = u, f
		}
		if t.err != nil {
			return t.err
		}
		return c.Render("skills", with(s.refs(t, c), Row{"Title": "Skills", "Rows": rows}))
	})
	m("POST /app/skills", "editor", func(c *ctx) error {
		id := int64(0)
		err := s.change(func(t *store) (err error) {
			p := atoi(c.F("project"))
			id, err = s.propose(t, c.WSID(), 0, p, atoi(c.F("kind")), c.F("title"), c.F("text"), c.F("why"), me(c))
			return err
		})
		if err != nil {
			return err
		}
		return c.Go("/app/skill/"+itoa(id), "It is written down. A manager has to approve it before it counts.")
	})
	find := func(t *store, c *ctx) (Row, error) {
		k := t.one("SELECT s.*,p.key AS project,k.name AS kind FROM skills s LEFT JOIN projects p ON p.id=s.project_id LEFT JOIN kinds k ON k.id=s.kind_id WHERE s.id=? AND s.id IN ("+t.skillsFor(c.WSID(), c.UID())+")", c.ID("id"))
		if k == nil {
			return nil, errNotFound
		}
		return k, t.err
	}
	m("GET /app/skill/{id}", "viewer", func(c *ctx) error {
		t := s.read()
		k, err := find(t, c)
		if err != nil {
			return err
		}
		sees := t.sees(c.WSID(), c.UID())
		id := k.I("id")
		versions := t.all("SELECT v.*,u.name AS person,a.name AS agent,j.name AS judge FROM skill_versions v LEFT JOIN users u ON u.id=v.user_id LEFT JOIN agents a ON a.id=v.agent_id LEFT JOIN users j ON j.id=v.judge_id WHERE v.skill_id=? ORDER BY v.n DESC", id)
		live, waiting := Row(nil), Row(nil)
		for _, v := range versions {
			if v.I("n") == k.I("live") {
				live = v
			}
			if v.S("state") == "waiting" {
				waiting = v
			}
		}
		of := func(what string) []Row {
			return t.all("SELECT p.key||'-'||i.num AS key,i.title,x.n,d.state FROM skill_issues x JOIN issues i ON i.id=x.issue_id JOIN projects p ON p.id=i.project_id LEFT JOIN deliveries d ON d.id=x.delivery_id WHERE x.skill_id=? AND x.what=? AND i.project_id IN ("+sees+") ORDER BY x.issue_id DESC LIMIT 25", id, what)
		}
		used, first := t.helped(id, sees)
		later := t.int("SELECT COUNT(DISTINCT d.issue_id) FROM deliveries d JOIN issues i ON i.id=d.issue_id JOIN skill_versions v ON v.skill_id=? AND v.state='approved' WHERE d.workspace_id=? AND ?<>'' AND d.fold=? AND i.project_id=? AND i.kind_id=? AND d.checked_at>v.judged_at", id, c.WSID(), k.S("fold"), k.S("fold"), k.I("project_id"), k.I("kind_id"))
		if t.err != nil {
			return t.err
		}
		return c.Render("skill", Row{"Title": k.S("title"), "K": k, "Versions": versions, "Live": live, "Waiting": waiting, "Origins": of("origin"), "UsedIn": of("used"), "Used": used, "First": first, "Again": later, "Manage": c.Can("manager"), "Write": c.Can("editor")})
	})
	on := func(pattern, min, msg string, f func(c *ctx, t *store, k Row) error) {
		m("POST /app/skill/{id}/"+pattern, min, func(c *ctx) error {
			return s.done(c, "/app/skill/"+c.R.PathValue("id"), msg, func(t *store) error {
				k, err := find(t, c)
				if err != nil {
					return err
				}
				if k.I("project_id") > 0 && !t.canWrite(k.I("project_id"), c.UID()) {
					return platform.ErrForbidden
				}
				return f(c, t, k)
			})
		})
	}
	on("propose", "editor", "The new version waits for a decision.", func(c *ctx, t *store, k Row) error {
		_, err := s.propose(t, c.WSID(), k.I("id"), 0, 0, "", c.F("text"), c.F("why"), me(c))
		return err
	})
	on("judge", "manager", "Decided.", func(c *ctx, t *store, k Row) error {
		return s.judge(t, k, atoi(c.F("n")), me(c), c.F("verdict") == "yes", c.F("note"))
	})
	on("switch", "manager", "Saved.", func(c *ctx, t *store, k Row) error {
		t.run("UPDATE skills SET off=1-off WHERE id=?", k.I("id"))
		return nil
	})
}

var projectKey = regexp.MustCompile(`^[A-Z]{2,6}$`)

func (s *service) projectPages(m router) {
	m("GET /app/projects", "viewer", func(c *ctx) error {
		t, ws := s.read(), c.WSID()
		sees := t.sees(ws, c.UID())
		rows := t.all("SELECT p.*,u.name AS lead,(SELECT COUNT(*) FROM issues i WHERE i.project_id=p.id AND i.state NOT IN ('done','dropped')) AS open,(SELECT COUNT(*) FROM issues i WHERE i.project_id=p.id AND i.state='done') AS done,(SELECT COUNT(*) FROM agent_projects x WHERE x.project_id=p.id) AS agents FROM projects p LEFT JOIN users u ON u.id=p.lead_id WHERE p.id IN (" + sees + ") ORDER BY p.closed,p.key")
		hidden := []Row{}
		if c.Can("owner") {
			// the owner learns that such projects exist and who keeps them, but not their name
			hidden = t.all("SELECT p.id,p.created_at,(SELECT GROUP_CONCAT(name,', ') FROM (SELECT u.name FROM project_people x JOIN users u ON u.id=x.user_id WHERE x.project_id=p.id ORDER BY u.name)) AS people FROM projects p WHERE p.workspace_id=? AND p.id NOT IN ("+sees+") ORDER BY p.id", ws)
		}
		if t.err != nil {
			return t.err
		}
		return c.Render("projects", with(s.refs(t, c), Row{"Title": "Projects", "Rows": rows, "Hidden": hidden, "Write": c.Can("editor"), "Manage": c.Can("manager"), "Tz": t.zone(ws).String(), "Currency": t.currency(ws)}))
	})
	m("POST /app/projects", "editor", func(c *ctx) error {
		key := strings.ToUpper(c.F("key"))
		err := s.change(func(t *store) error {
			name, err := line("The name", c.F("name"), 60)
			if err != nil {
				return err
			}
			about, err := text("The description", c.F("about"), 2000)
			if err != nil {
				return err
			}
			if !projectKey.MatchString(key) {
				return fail("The letters of a project are 2 to 6 letters from A to Z.")
			}
			if t.int("SELECT COUNT(*) FROM projects WHERE workspace_id=? AND key=?", c.WSID(), key) > 0 || t.int("SELECT COUNT(*) FROM old_keys WHERE workspace_id=? AND key LIKE ?", c.WSID(), key+"-%") > 0 {
				return fail("These letters cannot be used. Choose others.")
			}
			if t.int("SELECT COUNT(*) FROM projects WHERE workspace_id=?", c.WSID()) >= 500 {
				return fail("There are 500 projects already.")
			}
			id := t.insert("projects", Row{"workspace_id": c.WSID(), "key": key, "name": name, "about": about, "private": c.F("private") != "", "lead_id": c.UID(), "created_at": platform.Now()})
			if c.F("private") != "" {
				t.insert("project_people", Row{"project_id": id, "user_id": c.UID(), "may": "write"})
			}
			return nil
		})
		if err != nil {
			return err
		}
		return c.Go("/app/project/"+key, "The project is there.")
	})
	find := func(t *store, c *ctx) (Row, error) {
		p := t.one("SELECT * FROM projects WHERE workspace_id=? AND key=? AND id IN ("+t.sees(c.WSID(), c.UID())+")", c.WSID(), strings.ToUpper(c.R.PathValue("key")))
		if p == nil {
			return nil, errNotFound
		}
		return p, t.err
	}
	// runs reports who may change the project itself: a writer of a private one, a manager or the lead of an open one.
	runs := func(t *store, c *ctx, p Row) bool {
		if p.B("private") {
			return t.editor(c.WSID(), c.UID()) && t.int("SELECT COUNT(*) FROM project_people WHERE project_id=? AND user_id=? AND may='write'", p.I("id"), c.UID()) > 0
		}
		return c.Can("manager") || c.Can("editor") && p.I("lead_id") == c.UID()
	}
	m("GET /app/project/{key}", "viewer", func(c *ctx) error {
		t := s.read()
		p, err := find(t, c)
		if err != nil {
			return err
		}
		id := p.I("id")
		people := t.all("SELECT u.id,u.name,m.role,x.may FROM project_people x JOIN users u ON u.id=x.user_id JOIN members m ON m.user_id=u.id AND m.workspace_id=? WHERE x.project_id=? ORDER BY u.name", c.WSID(), id)
		agents := t.all("SELECT a.id,a.name,a.state,a.may_check,u.name AS keeper,(SELECT COUNT(*) FROM agent_projects x WHERE x.agent_id=a.id AND x.project_id=?) AS seat FROM agents a LEFT JOIN users u ON u.id=a.keeper_id WHERE a.workspace_id=? AND a.state<>'removed' ORDER BY a.name", id, c.WSID())
		counts := []Row{}
		for _, st := range states {
			counts = append(counts, Row{"state": st, "name": stateNames[st], "n": t.int("SELECT COUNT(*) FROM issues WHERE project_id=? AND state=?", id, st)})
		}
		if t.err != nil {
			return t.err
		}
		return c.Render("project", with(s.refs(t, c), Row{"Title": p.S("key") + " " + p.S("name"), "P": p, "Members": people, "AgentRows": agents, "Counts": counts, "Runs": runs(t, c, p), "LeadName": t.one("SELECT name FROM users WHERE id=?", p.I("lead_id")).S("name")}))
	})
	on := func(pattern, msg string, f func(c *ctx, t *store, p Row) error) {
		m("POST /app/project/{key}"+pattern, "editor", func(c *ctx) error {
			_ = c.F("x")
			err := s.change(func(t *store) error {
				p, err := find(t, c)
				if err != nil {
					return err
				}
				if !runs(t, c, p) {
					return platform.ErrForbidden
				}
				return f(c, t, p)
			})
			if err != nil {
				return err
			}
			c.Audit("project.change", c.R.PathValue("key"))
			return c.Go("/app/projects", msg)
		})
	}
	on("", "Saved.", func(c *ctx, t *store, p Row) error {
		name, err := line("The name", c.F("name"), 60)
		if err != nil {
			return err
		}
		about, err := text("The description", c.F("about"), 2000)
		if err != nil {
			return err
		}
		lead := atoi(c.F("lead"))
		private := c.F("private") != ""
		if p.B("private") && !private && c.F("reveal") == "" {
			return fail("Everybody in the workspace will be able to read this project. Tick the second box if you want that.")
		}
		if !p.B("private") && private {
			t.run("INSERT INTO project_people(project_id,user_id,may) VALUES(?,?,'write') ON CONFLICT(project_id,user_id) DO UPDATE SET may='write'", p.I("id"), c.UID())
			t.run("UPDATE rules SET active=0 WHERE workspace_id=? AND project=?", c.WSID(), p.S("key"))
		}
		t.run("UPDATE projects SET name=?,about=?,private=?,closed=? WHERE id=?", name, about, private, c.F("closed") != "", p.I("id"))
		if lead > 0 && !t.editor(c.WSID(), lead) || lead > 0 && private && t.int("SELECT COUNT(*) FROM project_people WHERE project_id=? AND user_id=? AND may='write'", p.I("id"), lead) == 0 {
			return fail("The lead has to be somebody who may write in the project.")
		}
		t.run("UPDATE projects SET lead_id=? WHERE id=?", lead, p.I("id"))
		s.release(t, p.I("id"))
		return nil
	})
	on("/people", "Saved.", func(c *ctx, t *store, p Row) error {
		u, may := atoi(c.F("user")), c.F("may")
		if !p.B("private") {
			return fail("The project is open. Everybody in the workspace takes part.")
		}
		if !t.member(c.WSID(), u) {
			return fail("Choose somebody of the workspace.")
		}
		switch may {
		case "read", "write":
			t.run("INSERT INTO project_people(project_id,user_id,may) VALUES(?,?,?) ON CONFLICT(project_id,user_id) DO UPDATE SET may=excluded.may", p.I("id"), u, may)
		case "none":
			t.run("DELETE FROM project_people WHERE project_id=? AND user_id=?", p.I("id"), u)
		default:
			return fail("Choose what the person may do.")
		}
		if t.int("SELECT COUNT(*) FROM project_people x JOIN members m ON m.user_id=x.user_id AND m.workspace_id=? AND m.role<>'viewer' WHERE x.project_id=? AND x.may='write'", c.WSID(), p.I("id")) == 0 {
			return fail("Somebody has to stay who may write.")
		}
		s.release(t, p.I("id"))
		return nil
	})
	on("/agents", "Saved.", func(c *ctx, t *store, p Row) error {
		g := t.one("SELECT * FROM agents WHERE id=? AND workspace_id=? AND state<>'removed'", atoi(c.F("agent")), c.WSID())
		if g == nil {
			return errNotFound
		}
		if c.F("seat") != "" {
			t.run("INSERT INTO agent_projects(agent_id,project_id) VALUES(?,?) ON CONFLICT DO NOTHING", g.I("id"), p.I("id"))
		} else {
			t.run("DELETE FROM agent_projects WHERE agent_id=? AND project_id=?", g.I("id"), p.I("id"))
			s.release(t, p.I("id"))
		}
		t.wake[g.I("id")] = true
		return nil
	})
	m("POST /app/projects/{id}/join", "owner", func(c *ctx) error {
		key := ""
		err := s.change(func(t *store) error {
			p := t.one("SELECT * FROM projects WHERE id=? AND workspace_id=? AND private=1", c.ID("id"), c.WSID())
			if p == nil {
				return errNotFound
			}
			key = p.S("key")
			for _, x := range t.all("SELECT user_id FROM project_people WHERE project_id=?", p.I("id")) {
				u := x.I("user_id")
				t.then = append(t.then, func() { s.a.Notify(u, "The owner has joined the private project "+key, "/app/project/"+key) })
			}
			t.run("INSERT INTO project_people(project_id,user_id,may) VALUES(?,?,'write') ON CONFLICT DO NOTHING", p.I("id"), c.UID())
			return nil
		})
		if err != nil {
			return err
		}
		c.Audit("project.join", fmt.Sprint(c.ID("id")))
		return c.Go("/app/project/"+key, "You take part now. The others have been told.")
	})
	m("POST /app/board-settings", "manager", func(c *ctx) error {
		return s.done(c, "/app/projects", "Saved.", func(t *store) error {
			tz := c.F("tz")
			if _, err := time.LoadLocation(tz); err != nil || tz == "" || tz == "Local" {
				return fail("Write a time zone like Europe/Berlin or Asia/Dhaka.")
			}
			cur := strings.ToUpper(c.F("currency"))
			if !regexp.MustCompile(`^[A-Z]{3}$`).MatchString(cur) {
				return fail("A currency has three letters, for example EUR.")
			}
			t.run("INSERT INTO boards(workspace_id,tz,currency) VALUES(?,?,?) ON CONFLICT(workspace_id) DO UPDATE SET tz=excluded.tz,currency=excluded.currency", c.WSID(), tz, cur)
			return nil
		})
	})
}

// release takes issues away from people and agents who may not work in the project any more.
func (s *service) release(t *store, project int64) {
	for _, r := range t.all("SELECT id FROM issues WHERE project_id=? AND state NOT IN ('done','dropped') AND (user_id>0 OR agent_id>0 OR EXISTS(SELECT 1 FROM stints g WHERE g.issue_id=issues.id AND g.open=1))", project) {
		i := t.issue(r.I("id"))
		may := func(u, a int64) bool { return t.writer(who{user: u, agent: a}, i) }
		if g := t.stint(i.I("id")); g != nil && !may(g.I("user_id"), g.I("agent_id")) {
			s.endStint(t, g, "taken away")
			if g.S("job") == "work" {
				t.put(i, "ready")
			}
		}
		if (i.I("user_id") > 0 || i.I("agent_id") > 0) && !may(i.I("user_id"), i.I("agent_id")) {
			t.run("UPDATE issues SET user_id=0,agent_id=0,why='Whoever had it does not work in this project any more.',version=version+1 WHERE id=?", i.I("id"))
			t.note(i, who{}, "assigned", "assigned to nobody, because whoever had it does not work in this project any more")
		}
	}
	for _, a := range t.all("SELECT a.id,a.to_user FROM asks a JOIN issues i ON i.id=a.issue_id WHERE i.project_id=? AND a.answered_at=0 AND a.to_user>0", project) {
		if !t.canWrite(project, a.I("to_user")) {
			t.run("UPDATE asks SET to_user=0 WHERE id=?", a.I("id"))
		}
	}
}
