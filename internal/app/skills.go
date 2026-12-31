package app

import (
	"fmt"
	"strings"

	"github.com/imranbru99/multica-alternative-source-code/internal/platform"
)

// seesSkill: a skill of one project is visible to those who see the project.
func (t *store) skillsFor(ws, user int64) string {
	return t.ids("SELECT id FROM skills WHERE workspace_id=? AND (project_id=0 OR project_id IN ("+t.sees(ws, user)+"))", ws)
}

// usable reports whether an approved skill applies to an issue.
func (t *store) usable(skill int64, i Row) bool {
	return t.int("SELECT COUNT(*) FROM skills WHERE id=? AND workspace_id=? AND live>0 AND off=0 AND project_id IN (0,?) AND kind_id IN (0,?)", skill, i.I("workspace_id"), i.I("project_id"), i.I("kind_id")) > 0
}

// skillsOn returns the approved texts that apply to an issue.
func (t *store) skillsOn(i Row) []Row {
	return t.all("SELECT s.id,s.title,v.n,v.text FROM skills s JOIN skill_versions v ON v.skill_id=s.id AND v.n=s.live WHERE s.workspace_id=? AND s.live>0 AND s.off=0 AND s.project_id IN (0,?) AND s.kind_id IN (0,?) ORDER BY s.id LIMIT 30", i.I("workspace_id"), i.I("project_id"), i.I("kind_id"))
}

// propose writes a skill or a new version of one. It counts only after somebody else has approved it.
func (s *service) propose(t *store, ws, skill, project, kind int64, title, body, why string, w who) (int64, error) {
	body, err := text("The text", body, 20000)
	if err != nil {
		return 0, err
	}
	if body == "" {
		return 0, fail("Write down how it is done.")
	}
	if why, err = text("The reason", why, 1000); err != nil {
		return 0, err
	}
	if skill == 0 {
		if title, err = line("The title", title, 120); err != nil {
			return 0, err
		}
		if project > 0 && w != (who{}) && !t.writer(w, Row{"project_id": project}) {
			return 0, fail("Choose a project in which you may write.")
		}
		if kind > 0 && t.int("SELECT COUNT(*) FROM kinds WHERE id=? AND workspace_id=?", kind, ws) == 0 {
			return 0, fail("This kind does not exist.")
		}
		if t.int("SELECT COUNT(*) FROM skills WHERE workspace_id=?", ws) >= 500 {
			return 0, fail("There are 500 skills already. Remove some that nobody uses.")
		}
		skill = t.insert("skills", Row{"workspace_id": ws, "title": title, "project_id": project, "kind_id": kind, "created_at": platform.Now()})
	}
	if t.int("SELECT COUNT(*) FROM skill_versions WHERE skill_id=? AND state='waiting'", skill) > 0 {
		return 0, fail("A version of this skill already waits for a decision.")
	}
	n := t.int("SELECT COALESCE(MAX(n),0)+1 FROM skill_versions WHERE skill_id=?", skill)
	t.insert("skill_versions", Row{"skill_id": skill, "n": n, "text": body, "why": why, "user_id": w.user, "agent_id": w.agent, "created_at": platform.Now()})
	return skill, t.err
}

// judge approves or refuses a version. The author cannot do it, unless there is nobody else who could.
func (s *service) judge(t *store, k Row, n int64, w who, yes bool, note string) error {
	v := t.one("SELECT * FROM skill_versions WHERE skill_id=? AND n=? AND state='waiting'", k.I("id"), n)
	if v == nil {
		return fail("This version has been decided already.")
	}
	note, err := text("The note", note, 1000)
	if err != nil {
		return err
	}
	if v.I("user_id") == w.user {
		others := 0
		for _, m := range t.all("SELECT user_id FROM members WHERE workspace_id=? AND role IN ('manager','owner') AND user_id<>?", k.I("workspace_id"), w.user) {
			if k.I("project_id") == 0 && t.member(k.I("workspace_id"), m.I("user_id")) || t.canSee(k.I("project_id"), m.I("user_id")) {
				others++
			}
		}
		if others > 0 {
			return fail("You wrote this version. Another manager has to read it.")
		}
		note = strings.TrimSpace("Approved by its author, because there is no other manager. " + note)
	}
	t.run("UPDATE skill_versions SET state=?,judge_id=?,note=?,judged_at=? WHERE id=?", map[bool]string{true: "approved", false: "refused"}[yes], w.user, note, platform.Now(), v.I("id"))
	if yes {
		t.run("UPDATE skills SET live=?,off=0 WHERE id=?", n, k.I("id"))
	}
	t.run("UPDATE inbox SET done_at=? WHERE skill_id=? AND done_at=0", platform.Now(), k.I("id"))
	return t.err
}

// learn looks whether the same correction was necessary before. The second issue with it
// makes a proposal for a skill. It stays inside of the project.
func (s *service) learn(t *store, i Row, correction string) error {
	f, ws := fold(correction), i.I("workspace_id")
	if f == "" {
		return t.err
	}
	seen := t.all("SELECT DISTINCT d.issue_id FROM deliveries d JOIN issues x ON x.id=d.issue_id WHERE d.workspace_id=? AND d.fold=? AND x.project_id=? AND x.kind_id=? ORDER BY d.issue_id LIMIT 50", ws, f, i.I("project_id"), i.I("kind_id"))
	k := t.one("SELECT * FROM skills WHERE workspace_id=? AND fold=? AND project_id=? AND kind_id=?", ws, f, i.I("project_id"), i.I("kind_id"))
	if k == nil {
		if len(seen) < 2 {
			return t.err
		}
		id, err := s.propose(t, ws, 0, i.I("project_id"), i.I("kind_id"), platform.Trunc(110, correction), "When you work on “"+i.S("kind")+"”, take care of this before you deliver:\n\n- "+correction+"\n\nSay in your delivery how you have checked it.", fmt.Sprintf("The same correction was necessary in %d issues.", len(seen)), who{})
		if err != nil {
			return err
		}
		t.run("UPDATE skills SET fold=? WHERE id=?", f, id)
		k = Row{"id": id}
		for _, m := range t.all("SELECT user_id FROM members WHERE workspace_id=? AND role IN ('manager','owner') ORDER BY role LIMIT 20", ws) {
			if t.canSee(i.I("project_id"), m.I("user_id")) {
				t.insert("inbox", Row{"workspace_id": ws, "user_id": m.I("user_id"), "issue_id": i.I("id"), "skill_id": id, "what": "skill", "text": "A skill is proposed, because the same correction came again: " + correction, "created_at": platform.Now()})
				t.seen[m.I("user_id")] = true
				s.mail(t, ws, m.I("user_id"), fmt.Sprintf("/app/skill/%d", id))
				break
			}
		}
	}
	for _, x := range append(seen, Row{"issue_id": i.I("id")}) {
		t.run("INSERT INTO skill_issues(skill_id,issue_id,delivery_id,n,what,created_at) VALUES(?,?,0,0,'origin',?) ON CONFLICT DO NOTHING", k.I("id"), x.I("issue_id"), platform.Now())
	}
	return t.err
}

// helped counts deliveries that named the skill, and how many of them passed at the first try.
func (t *store) helped(skill int64, sees string) (used, first int64) {
	r := t.one("SELECT COUNT(*) AS used,COALESCE(SUM(d.state='passed' AND d.n=1),0) AS first FROM skill_issues x JOIN deliveries d ON d.id=x.delivery_id JOIN issues i ON i.id=x.issue_id WHERE x.skill_id=? AND x.what='used' AND d.state<>'waiting' AND i.project_id IN ("+sees+")", skill)
	return r.I("used"), r.I("first")
}
