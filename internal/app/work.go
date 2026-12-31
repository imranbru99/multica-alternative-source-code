package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/imranbru99/multica-alternative-source-code/internal/platform"
)

const (
	hour  = time.Hour
	lease = 90 // seconds of silence after which an agent loses its turn
)

// Every piece of work is a stint: who, which issue, from when to when, and how it ended.
// Its number is the turn an agent has to name with every step. When the stint has ended,
// for whatever reason, messages with the old turn change nothing any more.

func (s *service) begin(t *store, i Row, w who, job string) int64 {
	r := Row{"workspace_id": i.I("workspace_id"), "issue_id": i.I("id"), "user_id": w.user, "agent_id": w.agent, "job": job, "started_at": platform.Now(), "tick": t.now}
	if w.agent > 0 {
		r["lease"] = t.now + lease
		r["keeper_id"] = t.one("SELECT keeper_id FROM agents WHERE id=?", w.agent).I("keeper_id")
	}
	return t.insert("stints", r)
}

// endStint closes a stint. The time is taken from the clock of the computer. If that was set
// back meanwhile, the seconds that the server has counted are used instead.
func (s *service) endStint(t *store, g Row, how string) {
	now := platform.Now()
	secs, ran := now-g.I("started_at"), t.now-g.I("tick")
	if secs < ran-60 {
		secs = max(0, ran)
	}
	t.run("UPDATE stints SET open=0,ended_at=?,secs=?,how=? WHERE id=? AND open=1", max(now, g.I("started_at")), secs, how, g.I("id"))
	if g.I("agent_id") > 0 {
		t.wake[g.I("agent_id")] = true
	}
}

func (t *store) stint(issue int64) Row {
	return t.one("SELECT * FROM stints WHERE issue_id=? AND open=1", issue)
}

// start lets a person begin to work on an issue.
func (s *service) start(t *store, i Row, w who) error {
	if i.S("state") == "backlog" {
		if err := s.ready(t, i, w); err != nil {
			return err
		}
		i = t.issue(i.I("id"))
	}
	if i.S("state") != "ready" {
		return fail("It is not ready for work: " + strings.ToLower(stateNames[i.S("state")]) + ".")
	}
	if n := t.blockers(i.I("id")); n > 0 {
		return fail("It still waits for another issue.")
	}
	if i.I("agent_id") > 0 || i.I("user_id") > 0 && i.I("user_id") != w.user {
		return fail("It is assigned to " + i.S("person") + i.S("agent") + ". Assign it to yourself first.")
	}
	if i.I("user_id") == 0 {
		t.run("UPDATE issues SET user_id=?,why='Took it.' WHERE id=?", w.user, i.I("id"))
	}
	s.begin(t, i, w, "work")
	t.put(i, "doing")
	t.note(i, w, "started", "began to work")
	return t.err
}

// ticked is one point of a definition of done together with how it was met.
type ticked struct {
	Item     string `json:"item"`
	Evidence string `json:"evidence"`
	OK       string `json:"ok,omitempty"` // what the check found: "yes" or "no"
}

func points(doneWhen string) []string {
	out := []string{}
	for _, l := range strings.Split(doneWhen, "\n") {
		if l = strings.TrimSpace(strings.TrimLeft(l, "-* \t")); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// deliver hands in the work of a turn. Every point of the definition of done needs a sentence.
func (s *service) deliver(t *store, i Row, w who, body string, evidence []string, skills []int64) error {
	g := t.stint(i.I("id"))
	if i.S("state") != "doing" || g == nil || !w.is(g, "user_id", "agent_id") {
		return fail("You are not working on this issue.")
	}
	body, err := text("The delivery", body, 50000)
	if err != nil {
		return err
	}
	if body == "" {
		return fail("Say what you deliver.")
	}
	if n := t.int("SELECT COUNT(*) FROM issues WHERE parent_id=? AND state NOT IN ('done','dropped')", i.I("id")); n > 0 {
		return fail(fmt.Sprintf("%d sub-issues are still open.", n))
	}
	want := points(i.S("done_when"))
	items := []ticked{}
	for k, p := range want {
		e := ""
		if k < len(evidence) {
			if e, err = text("A point", evidence[k], 2000); err != nil {
				return err
			}
		}
		if e == "" {
			return fail("Done means: “" + p + "”. Say how that is met.")
		}
		items = append(items, ticked{Item: p, Evidence: e})
	}
	b, _ := json.Marshal(items)
	n := t.int("SELECT COALESCE(MAX(n),0)+1 FROM deliveries WHERE issue_id=?", i.I("id"))
	d := Row{"workspace_id": i.I("workspace_id"), "issue_id": i.I("id"), "n": n, "user_id": w.user, "agent_id": w.agent, "text": body, "items": string(b), "created_at": platform.Now()}
	if !i.B("checked") {
		d["state"], d["checked_at"] = "passed", platform.Now()
	}
	id := t.insert("deliveries", d)
	for _, k := range skills {
		if t.usable(k, i) {
			t.run("INSERT INTO skill_issues(skill_id,issue_id,delivery_id,n,what,created_at) VALUES(?,?,?,?,'used',?) ON CONFLICT DO NOTHING", k, i.I("id"), id, n, platform.Now())
		}
	}
	s.endStint(t, g, "delivered")
	if !i.B("checked") {
		t.put(i, "done")
		t.note(i, w, "done", "delivered. This kind needs no check by somebody else")
		return t.err
	}
	t.put(i, "check")
	t.note(i, w, "delivered", fmt.Sprintf("handed in delivery %d, which waits for a check", n))
	s.seekChecker(t, t.issue(i.I("id")), w)
	return t.err
}

// did reports whether somebody has worked on the issue, alone or through an agent that
// answers to the same person. key says it in words.
func (t *store) did(i Row, w who) string {
	id := i.I("id")
	if w.user > 0 {
		if t.int("SELECT COUNT(*) FROM stints WHERE issue_id=? AND user_id=? AND job='work'", id, w.user) > 0 {
			return "You have worked on this issue yourself. Somebody else has to check it."
		}
		return ""
	}
	if t.int("SELECT COUNT(*) FROM stints WHERE issue_id=? AND agent_id=? AND job='work'", id, w.agent) > 0 {
		return "This agent has worked on the issue itself. Another key does not change that."
	}
	k := t.one("SELECT keeper_id FROM agents WHERE id=?", w.agent).I("keeper_id")
	if t.int("SELECT COUNT(*) FROM stints g LEFT JOIN agents a ON a.id=g.agent_id WHERE g.issue_id=?1 AND g.job='work' AND (g.user_id=?2 OR g.keeper_id=?2 OR a.keeper_id=?2)", id, k) > 0 {
		return "The person who answers for this agent also answers for the work. Somebody else has to check it."
	}
	return ""
}

// seekChecker tells somebody that a check waits, unless an agent can do it.
func (s *service) seekChecker(t *store, i Row, w who) {
	for _, g := range t.all("SELECT a.* FROM agents a JOIN agent_projects x ON x.agent_id=a.id AND x.project_id=? JOIN agent_kinds k ON k.agent_id=a.id AND k.kind_id=? WHERE a.may_check=1 AND a.state='active' AND a.id NOT IN (SELECT agent_id FROM passed_on WHERE issue_id=?)", i.I("project_id"), i.I("kind_id"), i.I("id")) {
		if t.did(i, who{agent: g.I("id")}) == "" {
			t.wake[g.I("id")] = true
			return
		}
	}
	for _, u := range t.checkers(i) {
		s.tell(t, i, u, "check", i.S("title"), w)
		return
	}
}

// checkers lists the people who may check, the lead of the project first.
func (t *store) checkers(i Row) []int64 {
	out := []int64{}
	for _, m := range t.all("SELECT m.user_id FROM members m JOIN projects p ON p.id=? WHERE m.workspace_id=p.workspace_id AND m.role<>'viewer' ORDER BY m.user_id=p.lead_id DESC, CASE m.role WHEN 'manager' THEN 0 WHEN 'editor' THEN 1 ELSE 2 END,m.user_id", i.I("project_id")) {
		if u := m.I("user_id"); t.canWrite(i.I("project_id"), u) && t.did(i, who{user: u}) == "" {
			out = append(out, u)
		}
	}
	return out
}

// verdict is the result of a check: one mark for each point and a reason if it comes back.
type verdict struct {
	Pass       bool
	Marks      []bool
	Note       string
	Correction string
}

// check passes a delivery or sends it back. It is the only way to “done” for a kind that needs a check.
func (s *service) check(t *store, i Row, w who, n int64, v verdict) error {
	d := t.one("SELECT * FROM deliveries WHERE issue_id=? ORDER BY n DESC LIMIT 1", i.I("id"))
	if i.S("state") != "check" || d == nil || d.S("state") != "waiting" {
		return fail("There is nothing to check here now.")
	}
	if n != d.I("n") {
		return fail("There is a newer delivery. Look at that one.")
	}
	if bad := t.did(i, w); bad != "" {
		return fail(bad)
	}
	g := t.stint(i.I("id"))
	if w.user > 0 && g != nil {
		s.endStint(t, g, "taken away") // a person decides, an agent that was still looking stops
		g = nil
	}
	if w.agent > 0 && (g == nil || g.I("agent_id") != w.agent || g.S("job") != "check") {
		return fail("You are not checking this issue.")
	}
	var err error
	if v.Note, err = text("The note", v.Note, 5000); err != nil {
		return err
	}
	items := []ticked{}
	if json.Unmarshal([]byte(d.S("items")), &items) != nil {
		return fail("The delivery cannot be read.")
	}
	bad := 0
	for k := range items {
		items[k].OK = "yes"
		if k >= len(v.Marks) || !v.Marks[k] {
			items[k].OK = "no"
			bad++
		}
	}
	if v.Pass && bad > 0 {
		return fail("Every point has to be met before the issue closes. Mark each one, or send the work back.")
	}
	if !v.Pass {
		if v.Correction, err = line("What has to be corrected", v.Correction, 120); err != nil {
			return err
		}
	} else {
		v.Correction = ""
	}
	if v.Pass && t.int("SELECT COUNT(*) FROM issues WHERE parent_id=? AND state NOT IN ('done','dropped')", i.I("id")) > 0 {
		return fail("A sub-issue is open again. Close it first.")
	}
	b, _ := json.Marshal(items)
	t.run("UPDATE deliveries SET state=?,checker_user=?,checker_agent=?,note=?,correction=?,fold=?,items=?,checked_at=? WHERE id=?", map[bool]string{true: "passed", false: "returned"}[v.Pass], w.user, w.agent, v.Note, v.Correction, fold(v.Correction), string(b), platform.Now(), d.I("id"))
	t.run("UPDATE inbox SET done_at=? WHERE issue_id=? AND what='check' AND done_at=0", platform.Now(), i.I("id"))
	if g != nil {
		s.endStint(t, g, "checked")
	}
	if v.Pass {
		t.put(i, "done")
		t.note(i, w, "done", fmt.Sprintf("checked delivery %d and closed the issue", n))
		if i.I("by_user") > 0 {
			s.tell(t, i, i.I("by_user"), "done", i.S("title"), w)
		}
		return t.err
	}
	t.put(i, "ready")
	t.note(i, w, "returned", fmt.Sprintf("sent delivery %d back: %s", n, v.Correction))
	if i.I("user_id") > 0 {
		s.tell(t, i, i.I("user_id"), "returned", v.Correction, w)
	}
	if d.I("n") == 5 && i.I("agent_id") > 0 { // an agent that does not get it right needs a person
		if err := s.assign(t, t.issue(i.I("id")), t.personFor(i, 0), 0, "Five deliveries of an agent came back.", who{}); err != nil {
			return err
		}
	}
	return s.learn(t, i, v.Correction)
}

// ask stops the work with a question. The issue waits, the agent is free for something else.
func (s *service) ask(t *store, i Row, w who, what, body string, to int64) error {
	g := t.stint(i.I("id"))
	if g == nil || !w.is(g, "user_id", "agent_id") {
		return fail("You are not working on this issue.")
	}
	body, err := text("The question", body, 5000)
	if err != nil {
		return err
	}
	if body == "" {
		return fail("Say what you need.")
	}
	if to == 0 || !t.canWrite(i.I("project_id"), to) {
		to = t.personFor(i, g.I("keeper_id"))
	}
	t.insert("asks", Row{"workspace_id": i.I("workspace_id"), "issue_id": i.I("id"), "user_id": w.user, "agent_id": w.agent, "to_user": to, "what": what, "text": body, "created_at": platform.Now()})
	s.endStint(t, g, "asked")
	if g.S("job") == "check" {
		t.changed(i) // the delivery keeps waiting, a person looks at it
		s.tell(t, i, to, "ask", body, w)
		return t.err
	}
	t.put(i, "waiting")
	t.note(i, w, what, map[string]string{"question": "has a question", "block": "cannot go on"}[what])
	s.tell(t, i, to, "ask", body, w)
	return t.err
}

// reply answers what is open. After the last answer the same colleague goes on.
func (s *service) reply(t *store, i Row, ask int64, w who, body string) error {
	a := t.one("SELECT * FROM asks WHERE id=? AND issue_id=? AND answered_at=0", ask, i.I("id"))
	if a == nil {
		return fail("This question has been answered already.")
	}
	body, err := text("The answer", body, 10000)
	if err != nil {
		return err
	}
	if body == "" {
		return fail("Write an answer.")
	}
	now := platform.Now()
	t.run("UPDATE asks SET answered_at=?,answer=?,answer_by=? WHERE id=?", now, body, w.user, ask)
	t.run("UPDATE inbox SET done_at=? WHERE issue_id=? AND what='ask' AND done_at=0", now, i.I("id"))
	t.note(i, w, "answered", "answered a question")
	if a.I("user_id") > 0 {
		s.tell(t, i, a.I("user_id"), "answer", body, w)
	}
	if i.S("state") == "waiting" && t.int("SELECT COUNT(*) FROM asks WHERE issue_id=? AND answered_at=0", i.I("id")) == 0 {
		t.put(i, "ready")
	}
	return t.err
}

// putBack ends a stint without a result. The issue is open for others again.
func (s *service) putBack(t *store, i Row, w who, why string) error {
	g := t.stint(i.I("id"))
	if g == nil || !w.is(g, "user_id", "agent_id") {
		return fail("You are not working on this issue.")
	}
	why, err := line("The reason", why, 500)
	if err != nil {
		return err
	}
	s.endStint(t, g, "put back")
	if g.S("job") == "work" {
		t.run("UPDATE issues SET user_id=0,agent_id=0,why='' WHERE id=?", i.I("id"))
		t.put(i, "ready")
	}
	t.note(i, w, "put back", "put it back: "+why)
	if w.agent > 0 { // not to the same one again until a person has looked
		t.passed(i, w.agent)
	}
	if g.S("job") == "check" {
		s.seekChecker(t, i, w)
	}
	return t.err
}

func (t *store) passed(i Row, agent int64) {
	t.run("INSERT INTO passed_on(issue_id,agent_id) VALUES(?,?) ON CONFLICT DO NOTHING", i.I("id"), agent)
}

// handOver gives the work to a colleague. Between agents an issue goes to each one only once,
// until a person has looked at it. That ends circles.
func (s *service) handOver(t *store, i Row, w who, to, why string) error {
	g := t.stint(i.I("id"))
	if g == nil || !w.is(g, "user_id", "agent_id") || g.S("job") != "work" {
		return fail("You are not working on this issue.")
	}
	why, err := line("The reason", why, 500)
	if err != nil {
		return err
	}
	user, agent, err := t.colleague(i.I("workspace_id"), to)
	if err != nil {
		return err
	}
	if agent > 0 {
		h := t.one("SELECT * FROM agents WHERE id=?", agent)
		if agent == w.agent {
			return fail("That is you.")
		}
		if bad := t.unfit(h, i); bad != "" {
			return fail(bad)
		}
		if h.S("state") != "active" {
			return fail(h.S("name") + " is paused.")
		}
		if w.agent > 0 && t.int("SELECT COUNT(*) FROM passed_on WHERE issue_id=? AND agent_id=?", i.I("id"), agent) > 0 {
			return fail(h.S("name") + " has had this issue already. Hand it to a person, or ask a question.")
		}
	} else if !t.canWrite(i.I("project_id"), user) {
		return fail("This person may not write in the project.")
	}
	s.endStint(t, g, "handed over")
	t.put(i, "ready")
	t.run("UPDATE issues SET user_id=?,agent_id=?,why=? WHERE id=?", user, agent, "Handed over: "+why, i.I("id"))
	t.note(i, w, "handed", "handed it to "+to+": "+why)
	if w.agent > 0 {
		t.passed(i, w.agent)
	}
	s.tell(t, i, user, "assigned", why, w)
	if agent > 0 {
		t.wake[agent] = true
	}
	return t.err
}

// colleague finds a person or an agent by name.
func (t *store) colleague(ws int64, name string) (user, agent int64, err error) {
	f := fold(name)
	if a := t.one("SELECT id FROM agents WHERE workspace_id=? AND fold=? AND state<>'removed'", ws, f); a != nil {
		return 0, a.I("id"), nil
	}
	for _, m := range t.all("SELECT u.id,u.name FROM members m JOIN users u ON u.id=m.user_id WHERE m.workspace_id=? ORDER BY u.id", ws) {
		if f != "" && fold(m.S("name")) == f {
			return m.I("id"), 0, nil
		}
	}
	return 0, 0, fail("There is no colleague with this name here.")
}

// drop closes an issue without a result.
func (s *service) drop(t *store, i Row, w who, why string) error {
	if ended(i.S("state")) {
		return fail("It is closed already.")
	}
	why, err := line("The reason", why, 500)
	if err != nil {
		return err
	}
	if t.int("SELECT COUNT(*) FROM issues WHERE parent_id=? AND state NOT IN ('done','dropped')", i.I("id")) > 0 {
		return fail("It has open sub-issues. Close or detach them first.")
	}
	if g := t.stint(i.I("id")); g != nil {
		s.endStint(t, g, "taken away")
	}
	t.run("UPDATE asks SET answered_at=?,answer='The issue was dropped.',answer_by=? WHERE issue_id=? AND answered_at=0", platform.Now(), w.user, i.I("id"))
	t.run("UPDATE deliveries SET state='returned',note='The issue was dropped.',checker_user=?,checked_at=? WHERE issue_id=? AND state='waiting'", w.user, platform.Now(), i.I("id"))
	t.put(i, "dropped")
	t.note(i, w, "dropped", "dropped it: "+why)
	return t.err
}

// tick looks for agents that have gone silent and for questions that nobody has.
func (s *service) tick() {
	t := s.read()
	silent := t.int("SELECT COUNT(*) FROM stints WHERE open=1 AND lease>0 AND lease<?", t.now) > 0
	lost := t.int("SELECT COUNT(*) FROM asks WHERE answered_at=0 AND to_user=0") > 0
	if !silent && !lost {
		return
	}
	_ = s.change(func(t *store) error {
		for _, g := range t.all("SELECT * FROM stints WHERE open=1 AND lease>0 AND lease<?", t.now) {
			s.goneSilent(t, g)
		}
		for _, a := range t.all("SELECT * FROM asks WHERE answered_at=0 AND to_user=0 LIMIT 200") {
			i := t.issue(a.I("issue_id"))
			u := t.personFor(i, 0)
			if u == 0 {
				continue
			}
			t.run("UPDATE asks SET to_user=? WHERE id=?", u, a.I("id"))
			s.tell(t, i, u, "ask", a.S("text"), who{agent: a.I("agent_id")})
		}
		return t.err
	})
}

// goneSilent gives the issue back. After the third time a person has to look.
func (s *service) goneSilent(t *store, g Row) {
	i := t.issue(g.I("issue_id"))
	s.endStint(t, g, "lost")
	if g.S("job") == "check" {
		t.note(i, who{agent: g.I("agent_id")}, "lost", "fell silent during the check")
		t.passed(i, g.I("agent_id"))
		s.seekChecker(t, i, who{agent: g.I("agent_id")})
		return
	}
	t.put(i, "ready")
	t.note(i, who{agent: g.I("agent_id")}, "lost", "fell silent for more than 90 seconds, so the issue is free again")
	if t.int("SELECT COUNT(*) FROM stints WHERE issue_id=? AND agent_id=? AND how='lost'", i.I("id"), g.I("agent_id"))%3 == 0 {
		to := t.personFor(i, g.I("keeper_id"))
		t.insert("asks", Row{"workspace_id": i.I("workspace_id"), "issue_id": i.I("id"), "agent_id": g.I("agent_id"), "to_user": to, "what": "block", "text": "The connection was lost three times during this work. Look at the agent, then answer here so that it goes on.", "created_at": platform.Now()})
		t.put(i, "waiting")
		s.tell(t, i, to, "ask", "The connection was lost three times during this work.", who{agent: g.I("agent_id")})
	}
}
