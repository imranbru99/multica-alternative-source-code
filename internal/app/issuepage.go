package app

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/imranbru99/multica-alternative-source-code/internal/platform"
)

func jsonDecode(r io.Reader, v any) error {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	return d.Decode(v)
}

// moment is one entry in the story of an issue.
type moment struct {
	At     int64
	ID     int64
	What   string // comment, history
	Person string
	Agent  string
	Text   string
	Left   bool // the author is no member any more
}

func (s *service) issuePage(c *ctx, clash *conflict) error {
	t, ws := s.read(), c.WSID()
	i, err := t.find(ws, c.R.PathValue("key"), me(c))
	if err != nil {
		return err
	}
	if c.R.Method == "GET" && !strings.EqualFold(c.R.PathValue("key"), i.S("key")) {
		return c.Go("/app/issue/"+i.S("key"), "This issue has moved. Its key is now "+i.S("key")+".")
	}
	id := i.I("id")
	sees := t.sees(ws, c.UID())
	t.dress([]Row{i})
	story := []moment{}
	for _, x := range t.all("SELECT x.*,u.name AS person,a.name AS agent FROM comments x LEFT JOIN users u ON u.id=x.user_id LEFT JOIN agents a ON a.id=x.agent_id WHERE x.issue_id=? ORDER BY x.id DESC LIMIT 200", id) {
		story = append(story, moment{At: x.I("created_at"), ID: x.I("id"), What: "comment", Person: x.S("person"), Agent: x.S("agent"), Text: x.S("text")})
	}
	for _, x := range t.all("SELECT x.*,u.name AS person,a.name AS agent FROM history x LEFT JOIN users u ON u.id=x.user_id LEFT JOIN agents a ON a.id=x.agent_id WHERE x.issue_id=? ORDER BY x.id DESC LIMIT 200", id) {
		story = append(story, moment{At: x.I("created_at"), ID: x.I("id"), What: x.S("what"), Person: x.S("person"), Agent: x.S("agent"), Text: x.S("text")})
	}
	slices.Reverse(story)
	slices.SortStableFunc(story, func(a, b moment) int { return int(a.At - b.At) })
	asks := t.all("SELECT q.*,u.name AS person,a.name AS agent,w.name AS to_name,b.name AS answered_by FROM asks q LEFT JOIN users u ON u.id=q.user_id LEFT JOIN agents a ON a.id=q.agent_id LEFT JOIN users w ON w.id=q.to_user LEFT JOIN users b ON b.id=q.answer_by WHERE q.issue_id=? ORDER BY q.id", id)
	ds := t.all("SELECT d.*,u.name AS person,a.name AS agent,cu.name AS checker_person,ca.name AS checker FROM deliveries d LEFT JOIN users u ON u.id=d.user_id LEFT JOIN agents a ON a.id=d.agent_id LEFT JOIN users cu ON cu.id=d.checker_user LEFT JOIN agents ca ON ca.id=d.checker_agent WHERE d.issue_id=? ORDER BY d.n DESC", id)
	for _, d := range ds {
		items := []ticked{}
		_ = json.Unmarshal([]byte(d.S("items")), &items)
		d["Items"] = items
		d["Used"] = t.all("SELECT s.id,s.title FROM skill_issues x JOIN skills s ON s.id=x.skill_id WHERE x.delivery_id=? AND x.what='used'", d.I("id"))
	}
	near := func(q string, args ...any) ([]Row, int) {
		all := t.all("SELECT "+issueCols+issueFrom+"WHERE i.id IN ("+q+") ORDER BY i.rank,i.id LIMIT 300", args...)
		out := []Row{}
		in := strings.Split(sees, ",")
		for _, r := range all {
			if slices.Contains(in, itoa(r.I("project_id"))) {
				r["state_name"] = stateNames[r.S("state")]
				out = append(out, r)
			}
		}
		return out, len(all) - len(out)
	}
	subs, subsHidden := near("SELECT id FROM issues WHERE parent_id=?", id)
	waits, waitsHidden := near("SELECT for_id FROM waits WHERE issue_id=?", id)
	holds, holdsHidden := near("SELECT issue_id FROM waits WHERE for_id=?", id)
	parent, parentHidden := near("SELECT parent_id FROM issues WHERE id=?", id)
	stint := t.one("SELECT g.*,u.name AS person,a.name AS agent FROM stints g LEFT JOIN users u ON u.id=g.user_id LEFT JOIN agents a ON a.id=g.agent_id WHERE g.issue_id=? AND g.open=1", id)
	write := t.canWrite(i.I("project_id"), c.UID())
	chosen := map[int64]bool{}
	for _, l := range t.all("SELECT label_id FROM issue_labels WHERE issue_id=?", id) {
		chosen[l.I("label_id")] = true
	}
	r := Row{"Title": i.S("key") + " " + i.S("title"), "Issue": i, "Story": story, "Asks": asks, "Deliveries": ds, "Stint": stint, "Write": write,
		"Subs": subs, "SubsHidden": subsHidden, "Waits": waits, "WaitsHidden": waitsHidden, "Holds": holds, "HoldsHidden": holdsHidden, "ParentRows": parent, "ParentHidden": parentHidden,
		"Points": points(i.S("done_when")), "Skills": t.skillsOn(i), "Usual": t.usually(ws, i.I("project_id"), i.I("kind_id"), sees), "Chosen": chosen,
		"MyStint": stint != nil && stint.I("user_id") == c.UID(), "Cost": amount(t.int("SELECT COALESCE(SUM(amount),0) FROM costs WHERE issue_id=?", id)), "Currency": t.currency(ws),
		"Time": spell(t.int("SELECT COALESCE(SUM(secs),0) FROM stints WHERE issue_id=?", id)), "Closed": ended(i.S("state")), "Split": suggested(i.S("body")), "HasModel": s.model(c.WS).Ready(),
		"Corrections": t.all("SELECT correction FROM deliveries d JOIN issues x ON x.id=d.issue_id WHERE d.workspace_id=? AND d.fold<>'' AND x.project_id=? AND x.kind_id=? GROUP BY d.fold ORDER BY COUNT(*) DESC LIMIT 20", ws, i.I("project_id"), i.I("kind_id"))}
	if i.S("state") == "check" && write {
		r["CheckNo"] = t.did(i, me(c))
	}
	if i.I("user_id") == 0 && i.I("agent_id") == 0 && !ended(i.S("state")) {
		ch, past := t.choose(i)
		r["Choice"], r["Past"] = ch, past
	}
	r["AskHere"] = false
	for _, a := range asks {
		if a.I("answered_at") == 0 {
			r["AskHere"] = true
		}
	}
	if clash != nil {
		n := draft{Title: clash.now.S("title"), Body: clash.now.S("body")}
		r["Clash"], r["Theirs"] = clash.mine, n
		for k := range chosen {
			delete(chosen, k)
		}
		for _, l := range clash.mine.Labels {
			chosen[l] = true
		}
	}
	if t.err != nil {
		return t.err
	}
	return c.Render("issue", with(s.refs(t, c), r))
}

// suggested reads the points of a description that could become sub-issues.
func suggested(body string) []string {
	out := []string{}
	for _, l := range strings.Split(body, "\n") {
		l = strings.TrimSpace(l)
		for _, p := range []string{"- [ ] ", "- ", "* "} {
			if x, ok := strings.CutPrefix(l, p); ok {
				if x = strings.TrimSpace(x); x != "" && len(out) < 20 {
					out = append(out, platform.Trunc(150, x))
				}
				break
			}
		}
	}
	return out
}

func (s *service) issueSteps(m func(string, string, platform.Handler)) {
	// on runs a step on an issue in which the person may write.
	on := func(pattern, msg string, f func(c *ctx, t *store, i Row) error) {
		m("POST /app/issue/{key}/"+pattern, "editor", func(c *ctx) error {
			_ = c.F("x") // parses the form
			key := ""
			err := s.change(func(t *store) error {
				i, err := t.findToWrite(c.WSID(), c.R.PathValue("key"), me(c))
				if err != nil {
					return err
				}
				if err := f(c, t, i); err != nil {
					return err
				}
				if n := t.issue(i.I("id")); n != nil {
					key = n.S("key")
				}
				return nil
			})
			var x conflict
			if errors.As(err, &x) {
				return s.issuePage(c, &x)
			}
			if err != nil {
				return err
			}
			return c.Go("/app/issue/"+key, msg)
		})
	}
	on("edit", "Saved.", func(c *ctx, t *store, i Row) error {
		return s.edit(t, i, draftFrom(c), atoi(c.F("version")), me(c))
	})
	on("comment", "Written.", func(c *ctx, t *store, i Row) error {
		_, err := s.comment(t, i, me(c), "", c.F("text"))
		return err
	})
	on("ready", "It is ready for work.", func(c *ctx, t *store, i Row) error { return s.ready(t, i, me(c)) })
	on("backlog", "Back in the backlog.", func(c *ctx, t *store, i Row) error { return s.drag(t, i, "backlog", 0, me(c)) })
	on("start", "You are working on it.", func(c *ctx, t *store, i Row) error { return s.start(t, i, me(c)) })
	on("deliver", "Delivered.", func(c *ctx, t *store, i Row) error {
		skills := []int64{}
		for _, k := range c.R.Form["skill"] {
			skills = append(skills, atoi(k))
		}
		return s.deliver(t, i, me(c), c.F("text"), c.R.Form["evidence"], skills)
	})
	on("ask", "The question is on its way.", func(c *ctx, t *store, i Row) error {
		return s.ask(t, i, me(c), "question", c.F("text"), atoi(c.F("to")))
	})
	on("answer", "Answered.", func(c *ctx, t *store, i Row) error {
		return s.reply(t, i, atoi(c.F("ask")), me(c), c.F("text"))
	})
	on("put_back", "It is free for others.", func(c *ctx, t *store, i Row) error { return s.putBack(t, i, me(c), c.F("text")) })
	on("hand_over", "Handed over.", func(c *ctx, t *store, i Row) error {
		return s.handOver(t, i, me(c), c.F("to"), c.F("text"))
	})
	on("drop", "Dropped.", func(c *ctx, t *store, i Row) error { return s.drop(t, i, me(c), c.F("text")) })
	on("check", "The check is written down.", func(c *ctx, t *store, i Row) error {
		v := verdict{Pass: c.F("verdict") == "pass", Note: c.F("text"), Correction: c.F("correction")}
		met := c.R.Form["met"]
		for n := range 12 {
			v.Marks = append(v.Marks, slices.Contains(met, itoa(int64(n))))
		}
		return s.check(t, i, me(c), atoi(c.F("delivery")), v)
	})
	on("assign", "Assigned.", func(c *ctx, t *store, i Row) error {
		to := c.F("to")
		if to == "rules" {
			ch, _ := t.choose(i)
			if ch.Name == "" {
				return fail("No rule fits.")
			}
			return s.assign(t, i, ch.User, ch.Agent, ch.Why, me(c))
		}
		why := ""
		if c.F("why") != "" {
			var err error
			if why, err = line("The reason", c.F("why"), 200); err != nil {
				return err
			}
		}
		if n, ok := strings.CutPrefix(to, "a"); ok {
			return s.assign(t, i, 0, atoi(n), why, me(c))
		}
		return s.assign(t, i, atoi(strings.TrimPrefix(to, "u")), 0, why, me(c))
	})
	on("wait", "Saved.", func(c *ctx, t *store, i Row) error {
		o, err := t.find(c.WSID(), c.F("other"), me(c))
		if err != nil {
			return fail("There is no issue with this key.")
		}
		return s.wait(t, i, o, me(c))
	})
	on("unwait", "Saved.", func(c *ctx, t *store, i Row) error {
		o, err := t.find(c.WSID(), c.F("other"), me(c))
		if err != nil {
			return err
		}
		if t.run("DELETE FROM waits WHERE issue_id=? AND for_id=?", i.I("id"), o.I("id")) > 0 {
			t.note(i, me(c), "waits", "let it wait no longer for another issue")
			if i.I("agent_id") > 0 {
				t.wake[i.I("agent_id")] = true
			}
			t.wakeSeats(i)
		}
		return nil
	})
	on("parent", "Saved.", func(c *ctx, t *store, i Row) error {
		if c.F("other") == "" {
			return s.setParent(t, i, 0, me(c))
		}
		o, err := t.find(c.WSID(), c.F("other"), me(c))
		if err != nil {
			return fail("There is no issue with this key.")
		}
		return s.setParent(t, i, o.I("id"), me(c))
	})
	on("move", "Moved.", func(c *ctx, t *store, i Row) error {
		return s.move(t, i, atoi(c.F("project")), c.F("reveal") != "", me(c))
	})
	on("split", "The sub-issues are written.", func(c *ctx, t *store, i Row) error {
		parts := c.R.Form["part"]
		if len(parts) == 0 || len(parts) > 20 {
			return fail("Choose between one and 20 parts.")
		}
		for _, p := range parts {
			if _, err := s.create(t, c.WSID(), draft{Project: i.I("project_id"), Kind: i.I("kind_id"), Cycle: i.I("cycle_id"), Priority: i.I("priority"), Title: p, Parent: i.I("id"), State: "backlog"}, me(c)); err != nil {
				return err
			}
		}
		return nil
	})
	m("POST /app/issue/{key}/suggest", "editor", s.suggest)
	m("POST /app/issue/{key}/delete", "manager", func(c *ctx) error {
		key := ""
		err := s.change(func(t *store) error {
			i, err := t.findToWrite(c.WSID(), c.R.PathValue("key"), me(c))
			if err != nil {
				return err
			}
			id := i.I("id")
			if t.int("SELECT COUNT(*) FROM issues WHERE parent_id=?", id) > 0 {
				return fail("It has sub-issues. Detach or delete them first.")
			}
			if g := t.stint(id); g != nil && g.I("agent_id") > 0 {
				s.endStint(t, g, "taken away")
			}
			key = i.S("key")
			t.changed(i)
			for _, q := range []string{"issues WHERE id", "comments WHERE issue_id", "history WHERE issue_id", "stints WHERE issue_id", "asks WHERE issue_id", "deliveries WHERE issue_id", "inbox WHERE issue_id", "skill_issues WHERE issue_id", "issue_labels WHERE issue_id", "waits WHERE issue_id", "waits WHERE for_id", "old_keys WHERE issue_id", "passed_on WHERE issue_id"} {
				t.run("DELETE FROM "+q+"=?", id)
			}
			return nil // what it has cost stays, a budget does not grow by deleting
		})
		if err != nil {
			return err
		}
		c.Audit("issue.delete", key)
		return c.Go("/app/list", key+" is deleted.")
	})
}
