package app

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// filter is what a list, a board, a saved view, an export and the interface for people share.
type filter struct {
	Q, State, Who, Project, Sort string
	Kind, Label, Cycle, Priority int64
	Page                         int64
}

func parseFilter(v url.Values) filter {
	f := filter{Q: strings.TrimSpace(v.Get("q")), State: v.Get("state"), Who: v.Get("who"), Project: strings.ToUpper(v.Get("project")), Sort: v.Get("sort"), Kind: atoi(v.Get("kind")), Label: atoi(v.Get("label")), Cycle: atoi(v.Get("cycle")), Priority: atoi(v.Get("priority")), Page: min(100000, max(1, atoi(v.Get("page"))))}
	if !slices.Contains(states, f.State) && f.State != "open" {
		f.State = ""
	}
	if len([]rune(f.Q)) > 200 {
		f.Q = string([]rune(f.Q)[:200])
	}
	return f
}

// Query writes the filter as part of an address, without the page.
func (f filter) Query() string {
	v := url.Values{}
	set := func(k, s string) {
		if s != "" && s != "0" {
			v.Set(k, s)
		}
	}
	set("q", f.Q)
	set("state", f.State)
	set("who", f.Who)
	set("project", f.Project)
	set("sort", f.Sort)
	set("kind", itoa(f.Kind))
	set("label", itoa(f.Label))
	set("cycle", itoa(f.Cycle))
	set("priority", itoa(f.Priority))
	return v.Encode()
}

// where builds the condition. The projects a person may see are always part of it.
func (f filter) where(ws, me int64, sees string) (string, []any) {
	q, args := "i.workspace_id=? AND i.project_id IN ("+sees+")", []any{ws}
	and := func(s string, a ...any) { q += " AND " + s; args = append(args, a...) }
	switch f.State {
	case "":
	case "open":
		and("i.state NOT IN ('done','dropped')")
	default:
		and("i.state=?", f.State)
	}
	if f.Project != "" {
		and("p.key=?", f.Project)
	}
	if f.Kind > 0 {
		and("i.kind_id=?", f.Kind)
	}
	if f.Cycle > 0 {
		and("i.cycle_id=?", f.Cycle)
	}
	if f.Priority > 0 {
		and("i.priority=?", f.Priority)
	}
	if f.Label > 0 {
		and("EXISTS(SELECT 1 FROM issue_labels l WHERE l.issue_id=i.id AND l.label_id=?)", f.Label)
	}
	switch {
	case f.Who == "me":
		and("i.user_id=?", me)
	case f.Who == "none":
		and("i.user_id=0 AND i.agent_id=0")
	case f.Who == "agents":
		and("i.agent_id>0")
	case strings.HasPrefix(f.Who, "u"):
		and("i.user_id=?", atoi(f.Who[1:]))
	case strings.HasPrefix(f.Who, "a"):
		and("i.agent_id=?", atoi(f.Who[1:]))
	}
	if f.Q != "" {
		if p, n, ok := strings.Cut(strings.ToUpper(f.Q), "-"); ok && isNumber(n) {
			and("(p.key=? AND i.num=? OR i.id IN (SELECT issue_id FROM old_keys WHERE workspace_id=? AND key=?))", p, n, ws, p+"-"+n)
		} else {
			for _, w := range strings.Fields(fold(f.Q)) {
				l := "%" + like(w) + "%"
				and(`(i.fold LIKE ? ESCAPE '\' OR EXISTS(SELECT 1 FROM comments m WHERE m.issue_id=i.id AND m.fold LIKE ? ESCAPE '\'))`, l, l)
			}
		}
	}
	return q, args
}

func isNumber(s string) bool {
	_, err := strconv.ParseInt(s, 10, 64)
	return err == nil && s[0] != '-' && s[0] != '+'
}

func (f filter) order() string {
	switch f.Sort {
	case "new":
		return "i.id DESC"
	case "priority":
		return "i.priority,i.updated_at DESC,i.id DESC"
	case "board":
		return "i.state,i.rank,i.id"
	}
	return "i.updated_at DESC,i.id DESC"
}

const pageSize = 50

func (t *store) list(f filter, ws, me int64, sees string, limit int64) ([]Row, int64) {
	q, args := f.where(ws, me, sees)
	n := t.int("SELECT COUNT(*)"+strings.Replace(issueFrom, " LEFT JOIN kinds k ON k.id=i.kind_id LEFT JOIN users u ON u.id=i.user_id LEFT JOIN agents a ON a.id=i.agent_id LEFT JOIN cycles c ON c.id=i.cycle_id ", " ", 1)+"WHERE "+q, args...)
	rows := t.all("SELECT "+issueCols+issueFrom+"WHERE "+q+" ORDER BY "+f.order()+" LIMIT ? OFFSET ?", append(args, limit, (f.Page-1)*pageSize)...)
	t.dress(rows)
	return rows, n
}

// dress adds the small things a card shows: labels, blockers, sub-issues.
func (t *store) dress(rows []Row) {
	if len(rows) == 0 {
		return
	}
	at, ids := map[int64]Row{}, []string{}
	for _, r := range rows {
		at[r.I("id")] = r
		ids = append(ids, itoa(r.I("id")))
		r["prio"] = priorities[min(4, max(0, r.I("priority")))]
		r["state_name"] = stateNames[r.S("state")]
		r["labels"] = []Row{}
	}
	in := "(" + strings.Join(ids, ",") + ")"
	for _, l := range t.all("SELECT x.issue_id,l.name,l.tone FROM issue_labels x JOIN labels l ON l.id=x.label_id WHERE x.issue_id IN " + in + " ORDER BY l.name") {
		r := at[l.I("issue_id")]
		r["labels"] = append(r["labels"].([]Row), l)
	}
	for _, l := range t.all("SELECT w.issue_id,COUNT(*) AS n FROM waits w JOIN issues b ON b.id=w.for_id AND b.state NOT IN ('done','dropped') WHERE w.issue_id IN " + in + " GROUP BY w.issue_id") {
		at[l.I("issue_id")]["blocked"] = l.I("n")
	}
	for _, l := range t.all("SELECT parent_id,COUNT(*) AS n,SUM(state IN ('done','dropped')) AS closed FROM issues WHERE parent_id IN " + in + " GROUP BY parent_id") {
		at[l.I("parent_id")]["subs"], at[l.I("parent_id")]["subs_closed"] = l.I("n"), l.I("closed")
	}
}
