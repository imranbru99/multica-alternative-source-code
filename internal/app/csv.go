package app

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/imranbru99/multica-alternative-source-code/internal/platform"
)

// safeCell stops spreadsheet programs from running a text as a formula.
func safeCell(s string) string {
	t := strings.TrimLeft(s, " \t\r\n\u00a0\ufeff\u3000")
	if t != "" && strings.ContainsRune("=+-@＝＋－＠", []rune(t)[0]) || s != "" && strings.ContainsRune("\t\r", rune(s[0])) {
		if _, err := strconv.ParseFloat(s, 64); err != nil {
			return "'" + s
		}
	}
	return s
}

// plainCell takes back what safeCell has added, so that an export can be read in again.
func plainCell(s string) string {
	if r, ok := strings.CutPrefix(s, "'"); ok && safeCell(r) == s {
		return r
	}
	return s
}

func writeCSV(c *ctx, name string, head []string, rows func(func([]string)) error) error {
	c.W.Header().Set("Content-Type", "text/csv; charset=utf-8")
	c.W.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
	w := csv.NewWriter(c.W)
	_ = w.Write(head)
	err := rows(func(r []string) {
		for i := range r {
			r[i] = safeCell(r[i])
		}
		_ = w.Write(r)
	})
	w.Flush()
	if err == nil {
		err = w.Error()
	}
	return err
}

var issueHead = []string{"key", "title", "description", "kind", "state", "priority", "labels", "assigned_to", "parent", "cycle", "created_at", "closed_at"}

func (s *service) exportIssues(c *ctx) error {
	t, ws := s.read(), c.WSID()
	sees := t.sees(ws, c.UID())
	f := parseFilter(c.R.URL.Query())
	f.Page, f.Sort = 1, "new"
	day := func(n int64) string {
		if n == 0 {
			return ""
		}
		return time.Unix(n, 0).UTC().Format(time.RFC3339)
	}
	rows, _ := t.list(f, ws, c.UID(), sees, 100000)
	if t.err != nil {
		return t.err
	}
	above := map[int64]string{}
	for _, p := range t.all("SELECT i.id,p.key||'-'||i.num AS key FROM issues i JOIN projects p ON p.id=i.project_id WHERE i.workspace_id=? AND i.id IN (SELECT parent_id FROM issues) AND i.project_id IN ("+sees+")", ws) {
		above[p.I("id")] = p.S("key")
	}
	return writeCSV(c, "issues", slices.Clone(issueHead), func(add func([]string)) error {
		for _, r := range rows {
			ls := []string{}
			for _, l := range r["labels"].([]Row) {
				ls = append(ls, l.S("name"))
			}
			add([]string{r.S("key"), r.S("title"), r.S("body"), r.S("kind"), r.S("state"), r.S("prio"), strings.Join(ls, "; "), r.S("person") + r.S("agent"), above[r.I("parent_id")], r.S("cycle"), day(r.I("created_at")), day(r.I("closed_at"))})
		}
		return t.err
	})
}

const mostRows = 2000

// readIssues turns a CSV into drafts. Every problem names its line, and nothing is written
// before all lines are good.
func (t *store) readIssues(ws, project int64, data []byte) ([]draft, []string) {
	data = bytes.TrimPrefix(data, []byte("\ufeff"))
	if !utf8.Valid(data) {
		return nil, []string{"The file is not in UTF-8. Save it as “CSV UTF-8”."}
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	if l, _, _ := bytes.Cut(data, []byte("\n")); bytes.Count(l, []byte(";")) > bytes.Count(l, []byte(",")) {
		r.Comma = ';'
	}
	head, err := r.Read()
	if err != nil {
		return nil, []string{"The file is empty or not a CSV."}
	}
	at := map[string]int{}
	for i, h := range head {
		at[strings.ToLower(strings.TrimSpace(h))] = i
	}
	if _, ok := at["title"]; !ok {
		return nil, []string{"The first line has to name the columns. A column “title” is needed; description, kind, state, priority and labels are possible."}
	}
	kinds, labels := map[string]int64{}, map[string]int64{}
	first := int64(0)
	for _, k := range t.all("SELECT id,name FROM kinds WHERE workspace_id=? ORDER BY id", ws) {
		kinds[fold(k.S("name"))] = k.I("id")
		if first == 0 {
			first = k.I("id")
		}
	}
	for _, l := range t.all("SELECT id,name FROM labels WHERE workspace_id=?", ws) {
		labels[fold(l.S("name"))] = l.I("id")
	}
	out, bad := []draft{}, []string{}
	for {
		rec, err := r.Read()
		if rec == nil && err != nil {
			if err.Error() != "EOF" {
				bad = append(bad, "The file cannot be read: "+err.Error())
			}
			break
		}
		n, _ := r.FieldPos(0)
		get := func(k string) string {
			if i, ok := at[k]; ok && i < len(rec) {
				return strings.TrimSpace(plainCell(rec[i]))
			}
			return ""
		}
		if strings.TrimSpace(strings.Join(rec, "")) == "" {
			continue
		}
		d := draft{Project: project, Title: get("title"), Body: get("description"), State: "backlog", Kind: first, Priority: 3}
		say := func(f string, a ...any) { bad = append(bad, fmt.Sprintf("Line %d: ", n)+fmt.Sprintf(f, a...)) }
		if k := get("kind"); k != "" {
			if d.Kind = kinds[fold(k)]; d.Kind == 0 {
				say("there is no kind “%s”.", platform.Trunc(40, k))
				continue
			}
		}
		if p := get("priority"); p != "" {
			if d.Priority = int64(slices.IndexFunc(priorities, func(x string) bool { return strings.EqualFold(x, p) })); d.Priority < 1 {
				say("the priority is Urgent, High, Normal or Low.")
				continue
			}
		}
		if strings.EqualFold(get("state"), "ready") {
			d.State = "ready"
		}
		missing := false
		for _, l := range strings.Split(get("labels"), ";") {
			if l = strings.TrimSpace(l); l == "" {
				continue
			}
			if labels[fold(l)] == 0 {
				say("there is no label “%s”.", platform.Trunc(40, l))
				missing = true
				break
			}
			d.Labels = append(d.Labels, labels[fold(l)])
		}
		if missing {
			continue
		}
		if err := t.checkDraft(ws, &d); err != nil {
			say("%s", err.Error())
			continue
		}
		out = append(out, d)
		if len(out) > mostRows {
			return nil, []string{fmt.Sprintf("At most %d issues in one file.", mostRows)}
		}
		if len(bad) > 50 {
			break
		}
	}
	if len(out) == 0 && len(bad) == 0 {
		bad = append(bad, "The file has no issues.")
	}
	return out, bad
}
