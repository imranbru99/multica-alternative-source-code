package app

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/imranbru99/multica-alternative-source-code/internal/platform"
)

var weekdays = []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}

// span is one line of working hours, such as "Mon-Fri 08:00-18:00".
type span struct {
	days     [7]bool
	from, to int // minutes of the day; to may be smaller, then it ends on the next day
}

// parseHours reads working hours. Nothing means always.
func parseHours(s string) ([]span, error) {
	out := []span{}
	for _, l := range strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == ',' || r == ';' }) {
		f := strings.Fields(l)
		if len(f) == 0 {
			continue
		}
		bad := fail("Write working hours like “Mon-Fri 08:00-18:00”, one line for each.")
		if len(f) != 2 {
			return nil, bad
		}
		var x span
		a, b, two := strings.Cut(f[0], "-")
		if !two {
			b = a
		}
		day := func(s string) int {
			return slices.IndexFunc(weekdays, func(d string) bool { return strings.EqualFold(d, s) })
		}
		i, j := day(a), day(b)
		if i < 0 || j < 0 {
			return nil, bad
		}
		for {
			x.days[i] = true
			if i == j {
				break
			}
			i = (i + 1) % 7
		}
		from, to, ok := strings.Cut(f[1], "-")
		p, err1 := time.Parse("15:04", from)
		q, err2 := time.Parse("15:04", strings.Replace(to, "24:00", "00:00", 1))
		if !ok || err1 != nil || err2 != nil {
			return nil, bad
		}
		x.from, x.to = p.Hour()*60+p.Minute(), q.Hour()*60+q.Minute()
		if to == "24:00" {
			x.to = 24 * 60
		}
		if x.from == x.to {
			return nil, fail("Working hours need an end that differs from the beginning. Leave the field empty for day and night.")
		}
		out = append(out, x)
	}
	if len(out) > 14 {
		return nil, fail("At most 14 lines of working hours.")
	}
	return out, nil
}

// onDuty reports whether the clock on the wall lies in the working hours.
func onDuty(spans []span, at time.Time) bool {
	if len(spans) == 0 {
		return true
	}
	m, d := at.Hour()*60+at.Minute(), int(at.Weekday())
	for _, x := range spans {
		if x.from < x.to {
			if x.days[d] && m >= x.from && m < x.to {
				return true
			}
		} else if x.days[d] && m >= x.from || x.days[(d+6)%7] && m < x.to {
			return true
		}
	}
	return false
}

// zone is the time zone of the board.
func (t *store) zone(ws int64) *time.Location {
	if r := t.one("SELECT tz FROM boards WHERE workspace_id=?", ws); r != nil {
		if l, err := time.LoadLocation(r.S("tz")); err == nil {
			return l
		}
	}
	return time.UTC
}

func (t *store) currency(ws int64) string {
	if r := t.one("SELECT currency FROM boards WHERE workspace_id=?", ws); r != nil {
		return r.S("currency")
	}
	return "USD"
}

// Money of agents is counted in ten-thousandths, because one step often costs less than a cent.
func parseAmount(s string) (int64, error) {
	bad := fail("An amount is a number such as 0.0125, with at most four digits after the point.")
	a, b, _ := strings.Cut(strings.TrimSpace(s), ".")
	if a == "" || len(a) > 9 || len(b) > 4 {
		return 0, bad
	}
	for _, r := range a + b {
		if r < '0' || r > '9' {
			return 0, bad
		}
	}
	n, err := strconv.ParseInt(a+(b + "0000")[:4], 10, 64)
	if err != nil {
		return 0, bad
	}
	return n, nil
}

func amount(n int64) string {
	s := fmt.Sprintf("%d.%04d", n/10000, n%10000)
	for range 2 {
		s = strings.TrimSuffix(s, "0")
	}
	return s
}

func (t *store) monthOf(ws int64) string { return time.Now().In(t.zone(ws)).Format("2006-01") }

func (t *store) spent(agent int64, month string) int64 {
	return t.int("SELECT COALESCE(SUM(amount),0) FROM costs WHERE agent_id=? AND month=?", agent, month)
}

// cost books what an agent spends. Before it spends, the budget decides. Something that has
// been spent already is booked in any case, and if it is too much, the agent gets no more work.
func (s *service) cost(t *store, g, stint Row, n int64, what string, already bool) error {
	what, err := line("What it was for", what, 200)
	if err != nil {
		return err
	}
	if n < 1 {
		return fail("An amount is more than 0.")
	}
	ws := g.I("workspace_id")
	month := t.monthOf(ws)
	left := g.I("budget") - t.spent(g.I("id"), month)
	if n > left && !already {
		return no(402, "budget", "The budget of this month has %s %s left.", amount(max(0, left)), t.currency(ws))
	}
	t.insert("costs", Row{"workspace_id": ws, "agent_id": g.I("id"), "issue_id": stint.I("issue_id"), "amount": n, "what": what, "month": month, "created_at": platform.Now()})
	if n >= left && left > 0 {
		if i := t.issue(stint.I("issue_id")); i != nil {
			s.tell(t, i, t.personFor(i, g.I("keeper_id")), "budget", g.S("name")+" has used up its budget of this month.", who{agent: g.I("id")})
		}
	}
	return t.err
}

// idle says why an agent gets no work now, or nothing.
func (t *store) idle(g Row, at time.Time) string {
	if g.S("state") != "active" {
		return "You are paused. " + g.S("why")
	}
	spans, err := parseHours(g.S("hours"))
	if err != nil || !onDuty(spans, at.In(t.zone(g.I("workspace_id")))) {
		return "It is outside of your working hours."
	}
	if n := t.int("SELECT COUNT(*) FROM stints WHERE agent_id=? AND open=1", g.I("id")); n >= g.I("at_once") {
		return fmt.Sprintf("You have %d in hand, that is all you may do at once.", n)
	}
	if g.I("budget") > 0 && t.spent(g.I("id"), t.monthOf(g.I("workspace_id"))) >= g.I("budget") {
		return "Your budget of this month is used up."
	}
	return ""
}

// pick finds the next piece of work for an agent: first what is assigned to it, then checks,
// then what is free. Inside of each group the priority counts, then the order on the board.
func (t *store) pick(g Row, key string, kinds []string) (Row, string) {
	id, ws := g.I("id"), g.I("workspace_id")
	free := " AND NOT EXISTS(SELECT 1 FROM stints s WHERE s.issue_id=i.id AND s.open=1) AND NOT EXISTS(SELECT 1 FROM asks q WHERE q.issue_id=i.id AND q.answered_at=0)"
	base := "SELECT " + issueCols + issueFrom + "WHERE i.workspace_id=? AND i.project_id IN (" + t.seats(id) + ") AND i.kind_id IN (" + t.ids("SELECT kind_id AS id FROM agent_kinds WHERE agent_id=?", id) + ")"
	args := []any{ws}
	if key != "" {
		p, n, _ := strings.Cut(strings.ToUpper(key), "-")
		base += " AND p.key=? AND i.num=?"
		args = append(args, p, n)
	}
	if len(kinds) > 0 {
		marks := []string{}
		for _, k := range kinds {
			marks = append(marks, "?")
			args = append(args, k)
		}
		base += " AND k.name COLLATE NOCASE IN (" + strings.Join(marks, ",") + ")"
	}
	order := " ORDER BY i.priority,i.rank,i.id LIMIT "
	done := " AND NOT EXISTS(SELECT 1 FROM waits w JOIN issues b ON b.id=w.for_id WHERE w.issue_id=i.id AND b.state NOT IN ('done','dropped'))"
	if i := t.one(base+" AND i.state='ready' AND i.agent_id=?"+done+free+order+"1", append(slices.Clone(args), id)...); i != nil {
		return i, "work"
	}
	if g.B("may_check") {
		for _, i := range t.all(base+" AND i.state='check' AND NOT EXISTS(SELECT 1 FROM passed_on x WHERE x.issue_id=i.id AND x.agent_id=?)"+free+order+"50", append(slices.Clone(args), id)...) {
			if t.did(i, who{agent: id}) == "" {
				return i, "check"
			}
		}
	}
	if g.B("may_pick") {
		if i := t.one(base+" AND i.state='ready' AND i.agent_id=0 AND i.user_id=0 AND NOT EXISTS(SELECT 1 FROM passed_on x WHERE x.issue_id=i.id AND x.agent_id=?)"+done+free+order+"1", append(slices.Clone(args), id)...); i != nil {
			return i, "work"
		}
	}
	return nil, ""
}

// take gives an agent its next piece of work. The database allows one open stint for each
// issue, so two agents can never hold the same one.
func (s *service) take(t *store, g Row, key string, kinds []string) (turn int64, i Row, job, why string) {
	if why = t.idle(g, time.Now()); why != "" {
		return
	}
	if i, job = t.pick(g, key, kinds); i == nil {
		return 0, nil, "", "There is nothing for you to take."
	}
	w := who{agent: g.I("id")}
	turn = s.begin(t, i, w, job)
	if job == "check" {
		t.note(i, w, "checking", "looks at the delivery")
		return
	}
	if i.I("agent_id") == 0 {
		t.run("UPDATE issues SET agent_id=?,why='Took it from the board.' WHERE id=?", g.I("id"), i.I("id"))
	}
	t.put(i, "doing")
	t.note(i, w, "started", "began to work")
	return turn, t.issue(i.I("id")), job, ""
}

// newKey makes a key for an agent. All keys of an agent are the same colleague.
func (t *store) newKey(agent int64, label string, by int64) (string, error) {
	label, err := line("The name of the key", label, 60)
	if err != nil {
		return "", err
	}
	if t.int("SELECT COUNT(*) FROM agent_keys WHERE agent_id=?", agent) >= 5 {
		return "", fail("An agent has at most five keys. Remove one first.")
	}
	k := "ev_" + platform.Token(24)
	t.insert("agent_keys", Row{"agent_id": agent, "label": label, "hash": platform.Hash(k), "tail": k[len(k)-4:], "created_by": by, "created_at": platform.Now()})
	return k, t.err
}

// profile is what a person decides about an agent.
type profile struct {
	Name, About, Hours, Budget string
	Keeper, AtOnce             int64
	Pick, Check, Open, Hand    bool
	Kinds                      []int64
}

func (s *service) saveAgent(t *store, ws, id int64, p profile, by int64) (int64, error) {
	name, err := line("The name", p.Name, 40)
	if err != nil {
		return 0, err
	}
	about, err := text("The description", p.About, 1000)
	if err != nil {
		return 0, err
	}
	if _, err := parseHours(p.Hours); err != nil {
		return 0, err
	}
	budget := int64(0)
	if strings.TrimSpace(p.Budget) != "" {
		if budget, err = parseAmount(p.Budget); err != nil {
			return 0, err
		}
	}
	if p.AtOnce < 1 || p.AtOnce > 50 {
		return 0, fail("An agent does between 1 and 50 things at once.")
	}
	if !t.editor(ws, p.Keeper) {
		return 0, fail("Choose a person of the team who answers for the agent and may do more than read.")
	}
	for _, m := range t.all("SELECT u.name FROM members m JOIN users u ON u.id=m.user_id WHERE m.workspace_id=?", ws) {
		if fold(m.S("name")) == fold(name) {
			return 0, fail("A person of the team has this name. An agent needs one of its own.")
		}
	}
	if t.int("SELECT COUNT(*) FROM agents WHERE workspace_id=? AND fold=? AND id<>? AND state<>'removed'", ws, fold(name), id) > 0 {
		return 0, fail("There is an agent with this name already.")
	}
	r := Row{"name": name, "fold": fold(name), "about": about, "hours": strings.TrimSpace(p.Hours), "budget": budget, "keeper_id": p.Keeper, "at_once": p.AtOnce, "may_pick": p.Pick, "may_check": p.Check, "may_open": p.Open, "may_hand": p.Hand}
	if id == 0 {
		hall := t.one("SELECT * FROM workspaces WHERE id=?", ws)
		if lim, ok := s.a.PlanOf(hall).Limits["agents"]; ok && lim >= 0 && t.int("SELECT COUNT(*) FROM agents WHERE workspace_id=? AND state<>'removed'", ws) >= lim {
			return 0, fail(fmt.Sprintf("Your plan includes %d agents.", lim))
		}
		r["workspace_id"], r["created_at"] = ws, platform.Now()
		id = t.insert("agents", r)
	} else {
		sets, args := []string{}, []any{}
		for k, v := range r {
			sets, args = append(sets, k+"=?"), append(args, v)
		}
		t.run("UPDATE agents SET "+strings.Join(sets, ",")+" WHERE id=?", append(args, id)...)
	}
	t.run("DELETE FROM agent_kinds WHERE agent_id=?", id)
	for _, k := range p.Kinds {
		if t.int("SELECT COUNT(*) FROM kinds WHERE id=? AND workspace_id=?", k, ws) > 0 {
			t.run("INSERT INTO agent_kinds(agent_id,kind_id) VALUES(?,?) ON CONFLICT DO NOTHING", id, k)
		}
	}
	t.wake[id] = true
	return id, t.err
}

// stopAgent pauses or removes an agent. What it has in hand is free again at once.
func (s *service) stopAgent(t *store, g Row, state, why string, by int64) {
	t.run("UPDATE agents SET state=?,why=? WHERE id=?", state, why, g.I("id"))
	for _, x := range t.all("SELECT * FROM stints WHERE agent_id=? AND open=1", g.I("id")) {
		i := t.issue(x.I("issue_id"))
		s.endStint(t, x, "taken away")
		if x.S("job") == "work" {
			t.put(i, "ready")
		}
		t.note(i, who{user: by}, "stopped", g.S("name")+" was stopped while it worked on this")
	}
	if state == "removed" {
		t.run("DELETE FROM agent_keys WHERE agent_id=?", g.I("id"))
		t.run("DELETE FROM agent_projects WHERE agent_id=?", g.I("id"))
		t.run("UPDATE issues SET agent_id=0,why=?,version=version+1 WHERE agent_id=? AND state NOT IN ('done','dropped')", g.S("name")+" is not part of the team any more.", g.I("id"))
	}
	t.wake[g.I("id")] = true
}
