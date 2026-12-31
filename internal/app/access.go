package app

import (
	"fmt"
	"strings"

	"github.com/imranbru99/multica-alternative-source-code/internal/platform"
)

// who is the person or the agent behind a change. Exactly one of the two numbers is set,
// or none when the server itself acts.
type who struct {
	user, agent int64
	role        string // of the person
}

func (w who) is(r Row, user, agent string) bool {
	return w.user > 0 && r.I(user) == w.user || w.agent > 0 && r.I(agent) == w.agent
}

const peopleIn = "SELECT user_id FROM project_people WHERE project_id=p.id"

// seen lists the projects a person may read, as numbers for a query. Everything that shows,
// counts, finds, mails or exports issues goes through it.
func (t *store) sees(ws, user int64) string {
	return t.ids("SELECT p.id FROM projects p WHERE p.workspace_id=? AND (p.private=0 OR ? IN ("+peopleIn+"))", ws, user)
}

// writes lists the projects a person may change.
func (t *store) writes(ws, user int64) string {
	if !t.editor(ws, user) {
		return "0"
	}
	return t.ids("SELECT p.id FROM projects p WHERE p.workspace_id=? AND p.closed=0 AND (p.private=0 OR ? IN ("+peopleIn+" AND may='write'))", ws, user)
}

// seats lists the projects an agent works in.
func (t *store) seats(agent int64) string {
	return t.ids("SELECT p.id FROM projects p JOIN agent_projects x ON x.project_id=p.id WHERE x.agent_id=? AND p.closed=0", agent)
}

// ids returns numbers from the database as a list for IN. It never holds text.
func (t *store) ids(q string, args ...any) string {
	out := []string{"0"}
	for _, r := range t.all(q, args...) {
		out = append(out, fmt.Sprint(r.I("id")))
	}
	return strings.Join(out, ",")
}

func (t *store) editor(ws, user int64) bool {
	return t.int("SELECT COUNT(*) FROM members m JOIN users u ON u.id=m.user_id WHERE m.workspace_id=? AND m.user_id=? AND m.role<>'viewer' AND u.status='active'", ws, user) > 0
}

func (t *store) member(ws, user int64) bool {
	return t.int("SELECT COUNT(*) FROM members m JOIN users u ON u.id=m.user_id WHERE m.workspace_id=? AND m.user_id=? AND u.status='active'", ws, user) > 0
}

func (t *store) canSee(project, user int64) bool {
	return user > 0 && t.int("SELECT COUNT(*) FROM projects p JOIN members m ON m.workspace_id=p.workspace_id AND m.user_id=?2 JOIN users u ON u.id=m.user_id AND u.status='active' WHERE p.id=?1 AND (p.private=0 OR ?2 IN ("+peopleIn+"))", project, user) > 0
}

func (t *store) canWrite(project, user int64) bool {
	return user > 0 && t.int("SELECT COUNT(*) FROM projects p JOIN members m ON m.workspace_id=p.workspace_id AND m.user_id=?2 AND m.role<>'viewer' JOIN users u ON u.id=m.user_id AND u.status='active' WHERE p.id=?1 AND p.closed=0 AND (p.private=0 OR ?2 IN ("+peopleIn+" AND may='write'))", project, user) > 0
}

func (t *store) seated(agent, project int64) bool {
	return t.int("SELECT COUNT(*) FROM agent_projects x JOIN projects p ON p.id=x.project_id WHERE x.agent_id=? AND x.project_id=? AND p.closed=0", agent, project) > 0
}

// reader and writer check a who against one issue.
func (t *store) reader(w who, i Row) bool {
	if w.agent > 0 {
		return t.seated(w.agent, i.I("project_id"))
	}
	return t.canSee(i.I("project_id"), w.user)
}

func (t *store) writer(w who, i Row) bool {
	if w.agent > 0 {
		return t.seated(w.agent, i.I("project_id"))
	}
	return t.canWrite(i.I("project_id"), w.user)
}

const issueCols = "i.*,p.key||'-'||i.num AS key,p.name AS project,p.private AS private,p.closed AS project_closed,k.name AS kind,COALESCE(k.checked,1) AS checked,COALESCE(k.done_when,'') AS done_when,u.name AS person,a.name AS agent,c.name AS cycle"
const issueFrom = " FROM issues i JOIN projects p ON p.id=i.project_id LEFT JOIN kinds k ON k.id=i.kind_id LEFT JOIN users u ON u.id=i.user_id LEFT JOIN agents a ON a.id=i.agent_id LEFT JOIN cycles c ON c.id=i.cycle_id "

func (t *store) issue(id int64) Row {
	return t.one("SELECT "+issueCols+issueFrom+"WHERE i.id=?", id)
}

// find turns a key such as WEB-12 into an issue. Keys from before a move keep working,
// and an issue the reader may not see is the same as none.
func (t *store) find(ws int64, key string, w who) (Row, error) {
	p, n, ok := strings.Cut(strings.ToUpper(strings.TrimSpace(key)), "-")
	if !ok || len(n) > 12 {
		return nil, errNotFound
	}
	i := t.one("SELECT "+issueCols+issueFrom+"WHERE i.workspace_id=? AND p.key=? AND i.num=?", ws, p, n)
	if i == nil {
		if o := t.one("SELECT issue_id FROM old_keys WHERE workspace_id=? AND key=?", ws, p+"-"+n); o != nil {
			i = t.issue(o.I("issue_id"))
		}
	}
	if i == nil || !t.reader(w, i) {
		return nil, errNotFound
	}
	return i, t.err
}

func (t *store) findToWrite(ws int64, key string, w who) (Row, error) {
	i, err := t.find(ws, key, w)
	if err != nil {
		return nil, err
	}
	if !t.writer(w, i) {
		if i.B("project_closed") {
			return nil, fail("The project is closed. Open it again to change its issues.")
		}
		return nil, platform.ErrForbidden
	}
	return i, nil
}

// person chooses who gets a question about an issue: the one who answers for the agent, the
// lead of the project, the one who wrote the issue, then anybody who may change it, managers
// first. Only people who may see the project come into question.
func (t *store) personFor(i Row, keeper int64) int64 {
	for _, u := range []int64{keeper, t.one("SELECT lead_id FROM projects WHERE id=?", i.I("project_id")).I("lead_id"), i.I("by_user")} {
		if t.canWrite(i.I("project_id"), u) {
			return u
		}
	}
	for _, m := range t.all("SELECT user_id FROM members WHERE workspace_id=? AND role<>'viewer' ORDER BY CASE role WHEN 'manager' THEN 0 WHEN 'owner' THEN 1 ELSE 2 END,user_id", i.I("workspace_id")) {
		if t.canWrite(i.I("project_id"), m.I("user_id")) {
			return m.I("user_id")
		}
	}
	return 0
}

// tell puts something into the inbox of a person, if that person may see the issue.
func (s *service) tell(t *store, i Row, user int64, what, text string, by who) {
	if user == 0 || user == by.user || !t.canSee(i.I("project_id"), user) {
		return
	}
	t.insert("inbox", Row{"workspace_id": i.I("workspace_id"), "user_id": user, "issue_id": i.I("id"), "agent_id": by.agent, "what": what, "text": text, "created_at": platform.Now()})
	t.seen[user] = true
	s.mail(t, i.I("workspace_id"), user, fmt.Sprintf("/app/issue/%s", i.S("key")))
}

// mail says only that something waits. No name, title or text leaves the server by mail.
func (s *service) mail(t *store, ws, user int64, path string) {
	u := t.one("SELECT u.email FROM users u JOIN prefs f ON f.user_id=u.id AND f.mail=1 WHERE u.id=? AND u.status='active'", user)
	if u == nil {
		return
	}
	to := u.S("email")
	t.then = append(t.then, func() {
		if s.a.Allow(fmt.Sprintf("mail:%d", user), 30, hour) {
			s.a.MailPrivate(to, "Something waits for you in "+Brand.Name, "Open it here:\n\n"+strings.TrimRight(s.a.Cfg.BaseURL, "/")+path+"\n\nYou can switch these messages off in your inbox.")
		}
	})
}

// changed marks an issue as changed for everybody who may see it.
func (t *store) changed(i Row) {
	for _, m := range t.all("SELECT m.user_id FROM members m JOIN projects p ON p.id=? WHERE m.workspace_id=p.workspace_id AND (p.private=0 OR m.user_id IN ("+peopleIn+"))", i.I("project_id")) {
		t.seen[m.I("user_id")] = true
	}
}

func (t *store) note(i Row, w who, what, text string) {
	t.insert("history", Row{"workspace_id": i.I("workspace_id"), "issue_id": i.I("id"), "user_id": w.user, "agent_id": w.agent, "what": what, "text": text, "created_at": platform.Now()})
	if w.user > 0 { // a person has looked at it, so agents may pass it on again
		t.run("DELETE FROM passed_on WHERE issue_id=?", i.I("id"))
	}
	t.changed(i)
}
