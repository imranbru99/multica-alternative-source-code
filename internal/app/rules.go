package app

import (
	"fmt"
	"strings"

	"github.com/imranbru99/multica-alternative-source-code/internal/platform"
)

// choice is what the rules say about an issue.
type choice struct {
	User, Agent int64
	Name, Why   string
}

// choose goes through the rules in their order. The first rule that fits and has somebody
// who can take the issue decides. It changes nothing.
func (t *store) choose(i Row) (choice, []string) {
	past := []string{}
	for _, r := range t.all("SELECT r.*,k.name AS kind_name,l.name AS label_name FROM rules r LEFT JOIN kinds k ON k.id=r.kind LEFT JOIN labels l ON l.id=r.label WHERE r.workspace_id=? AND r.active=1 ORDER BY r.position,r.id", i.I("workspace_id")) {
		because := []string{}
		if p := r.S("project"); p != "" {
			if !strings.HasPrefix(i.S("key"), strings.ToUpper(p)+"-") {
				continue
			}
			because = append(because, "the project is "+strings.ToUpper(p))
		}
		if r.I("kind") > 0 {
			if r.I("kind") != i.I("kind_id") {
				continue
			}
			because = append(because, "the kind is "+r.S("kind_name"))
		}
		if r.I("label") > 0 {
			if t.int("SELECT COUNT(*) FROM issue_labels WHERE issue_id=? AND label_id=?", i.I("id"), r.I("label")) == 0 {
				continue
			}
			because = append(because, "it has the label "+r.S("label_name"))
		}
		if w := fold(r.S("words")); w != "" {
			if !strings.Contains(fold(i.S("title")), w) {
				continue
			}
			because = append(because, "the title contains “"+r.S("words")+"”")
		}
		if len(because) == 0 {
			because = append(because, "it applies to everything")
		}
		var first choice
		for _, name := range strings.Split(r.S("give_to"), "\n") {
			if strings.TrimSpace(name) == "" {
				continue
			}
			u, a, err := t.colleague(i.I("workspace_id"), name)
			if err != nil {
				past = append(past, r.S("name")+": nobody here has the name "+strings.TrimSpace(name))
				continue
			}
			c := choice{User: u, Agent: a, Name: strings.TrimSpace(name)}
			var busy string
			if a > 0 {
				g := t.one("SELECT * FROM agents WHERE id=?", a)
				c.Name = g.S("name")
				if g.S("state") != "active" {
					past = append(past, r.S("name")+": "+g.S("name")+" is paused")
					continue
				}
				if bad := t.unfit(g, i); bad != "" {
					past = append(past, r.S("name")+": "+bad)
					continue
				}
				if n := t.int("SELECT COUNT(*) FROM issues WHERE agent_id=? AND state IN ('ready','doing')", a); n >= g.I("at_once") {
					busy = fmt.Sprintf("%s has %d in hand", g.S("name"), n)
				}
			} else {
				if !t.canWrite(i.I("project_id"), u) {
					past = append(past, r.S("name")+": "+c.Name+" may not write in this project")
					continue
				}
				c.Name = t.one("SELECT name FROM users WHERE id=?", u).S("name")
			}
			c.Why = "Rule “" + r.S("name") + "”: " + strings.Join(because, " and ") + "."
			if busy == "" {
				return c, past
			}
			past = append(past, r.S("name")+": "+busy)
			if first.Name == "" {
				first = c
				first.Why += " Everybody in the rule is busy, so it waits for the first one."
			}
		}
		if first.Name != "" {
			return first, past
		}
	}
	return choice{}, past
}

func (s *service) byRules(t *store, i Row) {
	c, _ := t.choose(i)
	if c.Name == "" {
		return
	}
	if err := s.assign(t, i, c.User, c.Agent, c.Why, who{}); err != nil {
		t.fail(err)
	}
}

func (s *service) resources() []*platform.Resource {
	return []*platform.Resource{
		{Key: "kinds", Title: "Kinds of issues", Singular: "kind", Icon: "layers", Write: "manager", Order: "name COLLATE NOCASE,id", Desc: "What sorts of work there are, and what “done” means for each of them.", Fields: []platform.Field{
			{Name: "name", Label: "Name", Type: "text", Required: true, List: true},
			{Name: "done_when", Label: "Done when", Type: "textarea", Help: "One point in each line. Whoever delivers says for every point how it is met. A change counts for later deliveries, not for one that is being checked."},
			{Name: "checked", Label: "Needs a check by somebody else", Type: "bool", List: true, Default: "1", Help: "Without a check the issue closes when it is delivered."},
		}, Check: func(c *platform.Ctx, r Row) error {
			n, err := line("The name", r.S("name"), 40)
			if err != nil {
				return err
			}
			r["name"] = n
			if s.read().int("SELECT COUNT(*) FROM kinds WHERE workspace_id=? AND id<>? AND name=? COLLATE NOCASE", c.WSID(), r.I("id"), n) > 0 {
				return fail("There is a kind with this name already.")
			}
			if len(points(r.S("done_when"))) > 12 {
				return fail("At most 12 points. A long list is ticked without reading.")
			}
			for _, p := range points(r.S("done_when")) {
				if len([]rune(p)) > 200 {
					return fail("A point has at most 200 characters.")
				}
			}
			return nil
		}},
		{Key: "labels", Title: "Labels", Singular: "label", Icon: "list", Order: "name COLLATE NOCASE,id", Desc: "Words that you put on issues to find them again and to use them in rules.", Fields: []platform.Field{
			{Name: "name", Label: "Name", Type: "text", Required: true, List: true},
			{Name: "tone", Label: "Colour", Type: "select", List: true, Options: []string{"olive", "rose", "sand", "sea", "plum", "stone"}, Default: "stone"},
		}, Check: func(c *platform.Ctx, r Row) error {
			n, err := line("The name", r.S("name"), 30)
			if err != nil {
				return err
			}
			r["name"] = n
			if s.read().int("SELECT COUNT(*) FROM labels WHERE workspace_id=? AND id<>? AND name=? COLLATE NOCASE", c.WSID(), r.I("id"), n) > 0 {
				return fail("There is a label with this name already.")
			}
			return nil
		}},
		{Key: "cycles", Title: "Cycles", Singular: "cycle", Icon: "clock", Order: "starts_on DESC,id DESC", Desc: "Stretches of time with a goal. The first and the last day belong to the cycle, in the time zone of the board.", Fields: []platform.Field{
			{Name: "name", Label: "Name", Type: "text", Required: true, List: true},
			{Name: "starts_on", Label: "First day", Type: "date", Required: true, List: true},
			{Name: "ends_on", Label: "Last day", Type: "date", Required: true, List: true},
			{Name: "goal", Label: "Goal", Type: "textarea"},
		}, Check: func(c *platform.Ctx, r Row) error {
			n, err := line("The name", r.S("name"), 60)
			if err != nil {
				return err
			}
			r["name"] = n
			if r.S("ends_on") < r.S("starts_on") {
				return fail("The last day is before the first one.")
			}
			if r.S("starts_on") < "2000" || r.S("ends_on") > "2100" {
				return fail("Choose days between 2000 and 2099.")
			}
			return nil
		}},
		{Key: "rules", Title: "Rules for assigning", Singular: "rule", Icon: "bolt", Write: "manager", Order: "position,id", Desc: "When an issue becomes ready and nobody has it, the rules are read from the top. The first one that fits decides, and its name is written on the issue.", Fields: []platform.Field{
			{Name: "name", Label: "Name", Type: "text", Required: true, List: true},
			{Name: "position", Label: "Position", Type: "number", List: true, Default: "10", Help: "Lower numbers are read first."},
			{Name: "project", Label: "Project", Type: "text", List: true, Help: "The letters of an open project, for example WEB. Empty means every project."},
			{Name: "kind", Label: "Kind", Type: "ref", Ref: "kinds", List: true},
			{Name: "label", Label: "Label", Type: "ref", Ref: "labels", List: true},
			{Name: "words", Label: "Words in the title", Type: "text"},
			{Name: "give_to", Label: "Give it to", Type: "textarea", Required: true, List: true, Help: "Names of agents or people, one in each line. The first one who is free gets the issue."},
			{Name: "active", Label: "Active", Type: "bool", List: true, Default: "1"},
		}, Check: s.checkRule},
	}
}

func (s *service) checkRule(c *platform.Ctx, r Row) error {
	t := s.read()
	n, err := line("The name", r.S("name"), 80)
	if err != nil {
		return err
	}
	r["name"] = n
	if p := strings.ToUpper(r.S("project")); p != "" {
		if t.int("SELECT COUNT(*) FROM projects WHERE workspace_id=? AND key=? AND private=0", c.WSID(), p) == 0 {
			return fail("There is no open project with these letters. Everybody can read the rules, so they do not name private projects. A rule without a project works there too.")
		}
		r["project"] = p
	}
	names := []string{}
	for _, l := range strings.Split(strings.ReplaceAll(r.S("give_to"), "\r", ""), "\n") {
		if l = strings.TrimSpace(l); l == "" {
			continue
		}
		if _, _, err := t.colleague(c.WSID(), l); err != nil {
			return fail("Nobody here has the name “" + platform.Trunc(60, l) + "”.")
		}
		names = append(names, l)
	}
	if len(names) == 0 || len(names) > 20 {
		return fail("Name between one and 20 colleagues.")
	}
	r["give_to"] = strings.Join(names, "\n")
	return nil
}
