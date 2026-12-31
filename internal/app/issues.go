package app

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/imranbru99/multica-alternative-source-code/internal/platform"
)

var states = []string{"backlog", "ready", "doing", "waiting", "check", "done", "dropped"}

var stateNames = map[string]string{"backlog": "Backlog", "ready": "Ready", "doing": "In work", "waiting": "Waiting for an answer", "check": "To check", "done": "Done", "dropped": "Dropped"}

var priorities = []string{"", "Urgent", "High", "Normal", "Low"}

func ended(state string) bool { return state == "done" || state == "dropped" }

// fold prepares text for a search that ignores case and width of spaces.
func fold(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }

// text checks one text that somebody has written.
func text(label, s string, most int) (string, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return "", fail(label + " contains characters that are not valid.")
	}
	if utf8.RuneCountInString(s) > most {
		return "", fail(fmt.Sprintf("%s has at most %d characters.", label, most))
	}
	return s, nil
}

// line is text without breaks and without characters that reorder or hide what follows.
func line(label, s string, most int) (string, error) {
	s, err := text(label, s, most)
	if err != nil {
		return "", err
	}
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		if r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
			return -1
		}
		return r
	}, s)), " ")
	if s == "" {
		return "", fail(label + " is missing.")
	}
	return s, nil
}

// draft is what a person or an agent may say about an issue.
type draft struct {
	Project, Kind, Parent, Cycle int64
	Title, Body, State           string
	Priority                     int64
	Labels                       []int64
}

func (t *store) checkDraft(ws int64, d *draft) error {
	var err error
	if d.Title, err = line("The title", d.Title, 200); err != nil {
		return err
	}
	if d.Body, err = text("The description", d.Body, 50000); err != nil {
		return err
	}
	if d.Priority < 1 || d.Priority > 4 {
		d.Priority = 3
	}
	if t.int("SELECT COUNT(*) FROM kinds WHERE id=? AND workspace_id=?", d.Kind, ws) == 0 {
		return fail("Choose a kind of issue.")
	}
	if d.Cycle > 0 && t.int("SELECT COUNT(*) FROM cycles WHERE id=? AND workspace_id=?", d.Cycle, ws) == 0 {
		return fail("This cycle does not exist.")
	}
	slices.Sort(d.Labels)
	d.Labels = slices.Compact(d.Labels)
	for _, l := range d.Labels {
		if t.int("SELECT COUNT(*) FROM labels WHERE id=? AND workspace_id=?", l, ws) == 0 {
			return fail("This label does not exist.")
		}
	}
	return nil
}

func (s *service) create(t *store, ws int64, d draft, w who) (Row, error) {
	if err := t.checkDraft(ws, &d); err != nil {
		return nil, err
	}
	probe := Row{"project_id": d.Project}
	if t.int("SELECT COUNT(*) FROM projects WHERE id=? AND workspace_id=?", d.Project, ws) == 0 || !t.writer(w, probe) {
		return nil, fail("Choose a project in which you may write.")
	}
	if err := s.room(t, ws, 1); err != nil {
		return nil, err
	}
	if d.State != "ready" {
		d.State = "backlog"
	}
	t.run("UPDATE projects SET seq=seq+1 WHERE id=?", d.Project)
	now := platform.Now()
	id := t.insert("issues", Row{"workspace_id": ws, "project_id": d.Project, "num": t.int("SELECT seq FROM projects WHERE id=?", d.Project), "title": d.Title, "body": d.Body, "fold": fold(d.Title + " " + d.Body), "kind_id": d.Kind, "state": "backlog", "priority": d.Priority, "cycle_id": d.Cycle, "rank": t.last(ws, "backlog"), "by_user": w.user, "by_agent": w.agent, "created_at": now, "updated_at": now})
	for _, l := range d.Labels {
		t.insert("issue_labels", Row{"issue_id": id, "label_id": l})
	}
	i := t.issue(id)
	if t.err != nil {
		return nil, t.err
	}
	t.note(i, w, "written", "")
	if d.Parent > 0 {
		if err := s.setParent(t, i, d.Parent, w); err != nil {
			return nil, err
		}
	}
	t.mention(s, i, w, d.Body)
	if d.State == "ready" {
		if err := s.ready(t, t.issue(id), w); err != nil {
			return nil, err
		}
	}
	return t.issue(id), t.err
}

// room checks the plan before n more issues are written.
func (s *service) room(t *store, ws, n int64) error {
	hall := t.one("SELECT * FROM workspaces WHERE id=?", ws)
	if hall.S("status") != "active" {
		return fail("This workspace is suspended.")
	}
	if lim, ok := s.a.PlanOf(hall).Limits["issues"]; ok && lim >= 0 && t.int("SELECT COUNT(*) FROM issues WHERE workspace_id=? AND state NOT IN ('done','dropped')", ws)+n > lim {
		return fail(fmt.Sprintf("Your plan includes %d open issues. Close some, or choose a larger plan.", lim))
	}
	return nil
}

// last is the place at the end of a column.
func (t *store) last(ws int64, state string) float64 {
	r := t.one("SELECT MAX(rank) AS n FROM issues WHERE workspace_id=? AND state=?", ws, state)
	return num(r["n"]) + 1024
}

func num(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int64:
		return float64(x)
	}
	return 0
}

// put moves an issue into a state. It is the only place that writes the state.
func (t *store) put(i Row, state string) {
	now := platform.Now()
	t.run("UPDATE issues SET state=?1, rank=CASE WHEN state=?1 THEN rank ELSE ?2 END, version=version+1, updated_at=?3, started_at=CASE WHEN started_at=0 AND ?1='doing' THEN ?3 ELSE started_at END, closed_at=CASE WHEN ?1 IN ('done','dropped') THEN ?3 ELSE 0 END WHERE id=?4", state, t.last(i.I("workspace_id"), state), now, i.I("id"))
	i["state"] = state
	if ended(state) {
		t.run("UPDATE inbox SET done_at=? WHERE issue_id=? AND done_at=0 AND what IN ('ask','check','assigned')", now, i.I("id"))
		// whatever waited for this one may start now
		for _, x := range t.all("SELECT agent_id FROM issues WHERE id IN (SELECT issue_id FROM waits WHERE for_id=?) AND agent_id>0", i.I("id")) {
			t.wake[x.I("agent_id")] = true
		}
	}
	if state == "ready" || state == "check" || ended(state) {
		t.wakeSeats(i)
	}
	t.changed(i)
}

// wakeSeats tells the agents of a project that there may be something to take.
func (t *store) wakeSeats(i Row) {
	for _, x := range t.all("SELECT agent_id FROM agent_projects WHERE project_id=?", i.I("project_id")) {
		t.wake[x.I("agent_id")] = true
	}
}

// between finds a place for a card right after another one, or at the top.
func (t *store) between(ws int64, state string, after, self int64) (float64, error) {
	for range 2 {
		lo, hi := 0.0, 0.0
		if after > 0 {
			a := t.one("SELECT rank FROM issues WHERE id=? AND workspace_id=? AND state=?", after, ws, state)
			if a == nil {
				return 0, fail("The card next to it has just moved. Look at the board again.")
			}
			lo = num(a["rank"])
			n := t.one("SELECT rank FROM issues WHERE workspace_id=? AND state=? AND id<>? AND (rank>? OR rank=? AND id>?) ORDER BY rank,id LIMIT 1", ws, state, self, lo, lo, after)
			if n == nil {
				return lo + 1024, nil
			}
			hi = num(n["rank"])
		} else {
			n := t.one("SELECT rank FROM issues WHERE workspace_id=? AND state=? AND id<>? ORDER BY rank,id LIMIT 1", ws, state, self)
			if n == nil {
				return 1024, nil
			}
			hi = num(n["rank"])
			lo = hi - 2048
		}
		if hi-lo > 1e-6 {
			return lo + (hi-lo)/2, nil
		}
		// no room between the two any more: number the column again
		t.run("UPDATE issues SET rank=x.n*1024.0 FROM (SELECT id,ROW_NUMBER() OVER (ORDER BY rank,id) n FROM issues WHERE workspace_id=?1 AND state=?2) x WHERE issues.id=x.id", ws, state)
	}
	return 0, fail("The board is being sorted. Try again.")
}

// drag is a card moved on the board. A state that needs more than a gesture is refused with the reason.
func (s *service) drag(t *store, i Row, state string, after int64, w who) error {
	if after == i.I("id") {
		return nil
	}
	if state != i.S("state") {
		switch state {
		case "backlog":
			if i.S("state") != "ready" {
				return fail("Only what is ready goes back to the backlog.")
			}
			t.put(i, "backlog")
			t.note(i, w, "state", "put it back into the backlog")
		case "ready":
			if err := s.ready(t, i, w); err != nil {
				return err
			}
		case "doing":
			if err := s.start(t, i, w); err != nil {
				return err
			}
		case "check", "done":
			return fail("Open the issue and deliver the work there. What “done” means is written on it.")
		default:
			return fail("Open the issue to do this.")
		}
		i = t.issue(i.I("id"))
		if i.S("state") != state {
			return t.err
		}
	}
	r, err := t.between(i.I("workspace_id"), state, after, i.I("id"))
	if err != nil {
		return err
	}
	t.run("UPDATE issues SET rank=? WHERE id=?", r, i.I("id"))
	t.changed(i)
	return t.err
}

// ready opens an issue for work and lets the rules choose who does it.
func (s *service) ready(t *store, i Row, w who) error {
	switch i.S("state") {
	case "backlog":
		t.put(i, "ready")
		t.note(i, w, "state", "said it is ready for work")
	case "done", "dropped":
		if err := s.room(t, i.I("workspace_id"), 1); err != nil {
			return err
		}
		t.put(i, "ready")
		t.note(i, w, "state", "opened it again")
	case "ready":
	default:
		return fail("It is in work. End that first.")
	}
	if i.I("user_id") == 0 && i.I("agent_id") == 0 {
		s.byRules(t, t.issue(i.I("id")))
	}
	return t.err
}

// conflict is an edit on top of a version that somebody else has replaced meanwhile.
type conflict struct {
	mine draft
	now  Row
}

func (conflict) Error() string {
	return "Somebody has changed this issue since you opened it. Nothing has been overwritten."
}

// edit changes the texts and properties of an issue, if version is still the current one.
func (s *service) edit(t *store, i Row, d draft, version int64, w who) error {
	ws := i.I("workspace_id")
	if err := t.checkDraft(ws, &d); err != nil {
		return err
	}
	if version != i.I("version") {
		return conflict{d, i}
	}
	id, said := i.I("id"), []string{}
	if d.Title != i.S("title") {
		said = append(said, "the title, before: “"+i.S("title")+"”")
	}
	if d.Body != i.S("body") {
		said = append(said, "the description")
	}
	if d.Kind != i.I("kind_id") {
		if t.int("SELECT COUNT(*) FROM stints WHERE issue_id=?", id) > 0 && w.role != "manager" && w.role != "owner" {
			return fail("Work on this issue has begun. Only a manager changes the kind now, because the kind says what “done” means.")
		}
		if i.S("state") == "check" {
			return fail("It is being checked. The kind can change when the check is over.")
		}
		said = append(said, "the kind, before: "+i.S("kind"))
	}
	if d.Priority != i.I("priority") {
		said = append(said, "the priority to "+priorities[d.Priority])
	}
	if d.Cycle != i.I("cycle_id") {
		said = append(said, "the cycle")
	}
	old := []int64{}
	for _, l := range t.all("SELECT label_id FROM issue_labels WHERE issue_id=? ORDER BY label_id", id) {
		old = append(old, l.I("label_id"))
	}
	if !slices.Equal(old, d.Labels) {
		said = append(said, "the labels")
		t.run("DELETE FROM issue_labels WHERE issue_id=?", id)
		for _, l := range d.Labels {
			t.insert("issue_labels", Row{"issue_id": id, "label_id": l})
		}
	}
	if len(said) == 0 {
		return t.err
	}
	t.run("UPDATE issues SET title=?,body=?,fold=?,kind_id=?,priority=?,cycle_id=?,version=version+1,updated_at=? WHERE id=?", d.Title, d.Body, fold(d.Title+" "+d.Body), d.Kind, d.Priority, d.Cycle, platform.Now(), id)
	t.note(i, w, "edited", "changed "+strings.Join(said, ", "))
	if d.Body != i.S("body") {
		t.mention(s, i, w, d.Body)
	}
	return t.err
}

// waitsFor reports whether a has to wait for b, directly or through others. A parent waits for its sub-issues.
func (t *store) waitsFor(a, b int64) bool {
	return t.int(`WITH RECURSIVE w(id) AS (VALUES(?1) UNION SELECT x.for_id FROM w JOIN waits x ON x.issue_id=w.id UNION SELECT c.id FROM w JOIN issues c ON c.parent_id=w.id)
SELECT COUNT(*) FROM w WHERE id=?2`, a, b) > 0
}

const circle = "That would make a circle: each of them would wait for the other one."

func (s *service) wait(t *store, i Row, other Row, w who) error {
	a, b := i.I("id"), other.I("id")
	if t.waitsFor(b, a) {
		return fail(circle)
	}
	if t.int("SELECT COUNT(*) FROM waits WHERE issue_id=?", a) >= 50 {
		return fail("An issue waits for at most 50 others.")
	}
	t.run("INSERT INTO waits(issue_id,for_id) VALUES(?,?) ON CONFLICT DO NOTHING", a, b)
	t.note(i, w, "waits", "made it wait for another issue")
	return t.err
}

func (s *service) setParent(t *store, i Row, parent int64, w who) error {
	id := i.I("id")
	if parent == i.I("parent_id") {
		return nil
	}
	if parent > 0 {
		p := t.issue(parent)
		if p == nil || p.I("workspace_id") != i.I("workspace_id") || !t.writer(w, p) {
			return fail("There is no issue with this key in which you may write.")
		}
		if ended(p.S("state")) {
			return fail("The issue above is closed. Open it again first.")
		}
		if parent == id || t.waitsFor(id, parent) {
			return fail(circle)
		}
		if t.int("SELECT COUNT(*) FROM issues WHERE parent_id=?", parent) >= 200 {
			return fail("An issue has at most 200 sub-issues.")
		}
	}
	t.run("UPDATE issues SET parent_id=?,version=version+1,updated_at=? WHERE id=?", parent, platform.Now(), id)
	t.note(i, w, "parent", map[bool]string{true: "made it part of another issue", false: "let it stand on its own"}[parent > 0])
	return t.err
}

// blockers counts what an issue still waits for before work can begin.
func (t *store) blockers(id int64) int64 {
	return t.int("SELECT COUNT(*) FROM waits w JOIN issues b ON b.id=w.for_id WHERE w.issue_id=? AND b.state NOT IN ('done','dropped')", id)
}

// move takes an issue into another project. Whoever has no access there loses the work.
func (s *service) move(t *store, i Row, to int64, reveal bool, w who) error {
	id, from := i.I("id"), i.I("project_id")
	if to == from {
		return nil
	}
	p := t.one("SELECT * FROM projects WHERE id=? AND workspace_id=?", to, i.I("workspace_id"))
	if p == nil || !t.canWrite(to, w.user) {
		return fail("Choose a project in which you may write.")
	}
	wider := i.B("private") && (!p.B("private") || t.int("SELECT COUNT(*) FROM project_people WHERE project_id=? AND user_id NOT IN (SELECT user_id FROM project_people WHERE project_id=?)", to, from) > 0 || t.int("SELECT COUNT(*) FROM agent_projects WHERE project_id=? AND agent_id NOT IN (SELECT agent_id FROM agent_projects WHERE project_id=?)", to, from) > 0)
	if wider && !reveal {
		return fail("People or agents who could not read this issue will be able to read it there, with every comment and delivery. Tick the box if you want that.")
	}
	t.run("INSERT INTO old_keys(workspace_id,key,issue_id) VALUES(?,?,?) ON CONFLICT(workspace_id,key) DO UPDATE SET issue_id=excluded.issue_id", i.I("workspace_id"), i.S("key"), id)
	t.run("UPDATE projects SET seq=seq+1 WHERE id=?", to)
	t.changed(i) // for those who see it no more
	t.run("UPDATE issues SET project_id=?,num=(SELECT seq FROM projects WHERE id=?),version=version+1,updated_at=? WHERE id=?", to, to, platform.Now(), id)
	n := t.issue(id)
	t.note(n, w, "moved", "moved it here from another project")
	if g := t.one("SELECT * FROM stints WHERE issue_id=? AND open=1", id); g != nil && !t.writer(who{user: g.I("user_id"), agent: g.I("agent_id")}, n) {
		s.endStint(t, g, "moved")
		if g.S("job") == "work" {
			t.put(n, "ready")
		}
	}
	if i.I("agent_id") > 0 && !t.seated(i.I("agent_id"), to) || i.I("user_id") > 0 && !t.canWrite(to, i.I("user_id")) {
		t.run("UPDATE issues SET user_id=0,agent_id=0,why='Whoever had it does not work in this project.' WHERE id=?", id)
	}
	for _, a := range t.all("SELECT * FROM asks WHERE issue_id=? AND answered_at=0", id) {
		if !t.canSee(to, a.I("to_user")) {
			t.run("UPDATE asks SET to_user=0 WHERE id=?", a.I("id"))
		}
	}
	return t.err
}

// comment adds a remark. It is text for the readers and has no other effect.
func (s *service) comment(t *store, i Row, w who, what, body string) (int64, error) {
	body, err := text("The comment", body, 20000)
	if err != nil {
		return 0, err
	}
	if body == "" {
		return 0, fail("Write something first.")
	}
	if t.int("SELECT COUNT(*) FROM comments WHERE issue_id=?", i.I("id")) >= 2000 {
		return 0, fail("This issue has 2,000 comments. Go on in a new one.")
	}
	id := t.insert("comments", Row{"workspace_id": i.I("workspace_id"), "issue_id": i.I("id"), "user_id": w.user, "agent_id": w.agent, "what": what, "text": body, "fold": fold(body), "created_at": platform.Now()})
	t.run("UPDATE issues SET updated_at=? WHERE id=?", platform.Now(), i.I("id"))
	if w.user > 0 {
		t.run("DELETE FROM passed_on WHERE issue_id=?", i.I("id"))
	}
	t.mention(s, i, w, body)
	t.changed(i)
	return id, t.err
}

// mentioned finds names after an @ in a text. It compares letter by letter without changing
// their case first, because some letters change their length then.
func mentioned(body string, names map[string]int64) []int64 {
	order := []string{}
	for n := range names {
		order = append(order, n)
	}
	slices.SortFunc(order, func(a, b string) int { return len([]rune(b)) - len([]rune(a)) })
	out := []int64{}
	rs := []rune(body)
	for k, r := range rs {
		if r != '@' || k > 0 && (unicode.IsLetter(rs[k-1]) || unicode.IsDigit(rs[k-1])) {
			continue // the middle of an address is not a mention
		}
		for _, n := range order {
			l := len([]rune(n))
			end := k + 1 + l
			if end > len(rs) || !strings.EqualFold(string(rs[k+1:end]), n) || end < len(rs) && (unicode.IsLetter(rs[end]) || unicode.IsDigit(rs[end])) {
				continue
			}
			if !slices.Contains(out, names[n]) {
				out = append(out, names[n])
			}
			break
		}
	}
	return out
}

// mention tells the people who are named in a text, but only those who may read it.
func (t *store) mention(s *service, i Row, w who, body string) {
	if !strings.Contains(body, "@") {
		return
	}
	names := map[string]int64{}
	for _, m := range t.all("SELECT u.id,u.name FROM members m JOIN users u ON u.id=m.user_id WHERE m.workspace_id=? ORDER BY u.id DESC", i.I("workspace_id")) {
		if strings.TrimSpace(m.S("name")) != "" {
			names[m.S("name")] = m.I("id")
		}
	}
	for _, u := range mentioned(body, names) {
		s.tell(t, i, u, "mention", platform.Trunc(200, body), w)
	}
}

// assign gives an issue to a person or an agent. why is kept and shown.
func (s *service) assign(t *store, i Row, user, agent int64, why string, w who) error {
	if ended(i.S("state")) {
		return fail("It is closed. Open it again first.")
	}
	if user == i.I("user_id") && agent == i.I("agent_id") {
		return nil
	}
	if i.S("state") == "check" {
		return fail("The work is delivered and waits for its check. It can be assigned again if it comes back.")
	}
	name := "nobody"
	switch {
	case user > 0:
		if !t.canWrite(i.I("project_id"), user) {
			return fail("This person may not write in the project.")
		}
		name = t.one("SELECT name FROM users WHERE id=?", user).S("name")
	case agent > 0:
		g := t.one("SELECT * FROM agents WHERE id=? AND workspace_id=? AND state<>'removed'", agent, i.I("workspace_id"))
		if g == nil {
			return fail("This agent does not exist.")
		}
		if bad := t.unfit(g, i); bad != "" {
			return fail(bad)
		}
		name = g.S("name")
	}
	if g := t.one("SELECT * FROM stints WHERE issue_id=? AND open=1", i.I("id")); g != nil {
		s.endStint(t, g, "taken away")
		t.put(i, "ready")
	}
	t.run("UPDATE issues SET user_id=?,agent_id=?,why=?,version=version+1,updated_at=? WHERE id=?", user, agent, why, platform.Now(), i.I("id"))
	t.note(i, w, "assigned", "assigned to "+name+". "+why)
	i = t.issue(i.I("id"))
	if user > 0 {
		s.tell(t, i, user, "assigned", i.S("title"), w)
	}
	if agent > 0 {
		t.wake[agent] = true
	}
	return t.err
}

// unfit says why an agent cannot have an issue, or nothing.
func (t *store) unfit(g, i Row) string {
	if !t.seated(g.I("id"), i.I("project_id")) {
		return g.S("name") + " has no seat in this project."
	}
	if t.int("SELECT COUNT(*) FROM agent_kinds WHERE agent_id=? AND kind_id=?", g.I("id"), i.I("kind_id")) == 0 {
		return g.S("name") + " does not take issues of the kind " + i.S("kind") + "."
	}
	return ""
}

func atoi(s string) int64 { n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64); return n }
