package app

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/imranbru99/multica-alternative-source-code/internal/platform"
)

const enough = 5 // finished issues that a range needs

// around says how long something takes in the words people use.
func around(secs int64) string {
	h := float64(secs) / 3600
	switch {
	case secs < 90:
		return "a minute"
	case secs < 3600:
		return fmt.Sprintf("%d minutes", int(math.Round(float64(secs)/60)))
	case h < 36:
		if n := int(math.Round(h)); n > 1 {
			return fmt.Sprintf("%d hours", n)
		}
		return "an hour"
	case h < 24*21:
		return fmt.Sprintf("%d days", int(math.Round(h/24)))
	}
	return fmt.Sprintf("%d weeks", int(math.Round(h/24/7)))
}

// usual is a range from issues that were really finished. Without enough of them it says so.
type usual struct {
	N        int
	From, To string
	Low, Hi  int64
	Where    string
}

func (u usual) Known() bool { return u.N >= enough }

// spread takes the middle of what happened: one in five was faster, one in five was slower.
func spread(secs []int64) (int64, int64) {
	slices.Sort(secs)
	at := func(p float64) int64 { return secs[int(math.Round(p*float64(len(secs)-1)))] }
	return at(0.2), at(0.8)
}

// usually looks at finished issues of the same kind, in the same project if there are enough.
func (t *store) usually(ws, project, kind int64, sees string) usual {
	var u usual
	for _, scope := range []string{"project_id=?3", "project_id IN (" + sees + ") AND ?3>=0"} {
		secs := []int64{}
		for _, r := range t.all("SELECT closed_at-started_at AS n FROM issues WHERE workspace_id=?1 AND kind_id=?2 AND state='done' AND started_at>0 AND closed_at>started_at AND "+scope+" ORDER BY closed_at DESC LIMIT 100", ws, kind, project) {
			secs = append(secs, r.I("n"))
		}
		u = usual{N: len(secs), Where: "in this project"}
		if scope[len("project_id")] != '=' {
			u.Where = "in all projects you see"
		}
		if u.Known() {
			u.Low, u.Hi = spread(secs)
			u.From, u.To = around(u.Low), around(u.Hi)
			return u
		}
	}
	return u
}

// pace is how many issues were finished in each of the last eight full weeks.
type pace struct {
	Weeks    []platform.Point
	Low, Hi  int64
	Known    bool
	Open     int64
	Soonest  string
	Latest   string
	Sentence string
}

// dayStart is midnight at the beginning of a day. Days have 23 or 25 hours when the clocks change.
func dayStart(d time.Time, z *time.Location) time.Time {
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, z)
}

func (t *store) pace(ws int64, sees, project string, open int64, now time.Time) pace {
	z := t.zone(ws)
	now = now.In(z)
	monday := dayStart(now.AddDate(0, 0, -(int(now.Weekday())+6)%7), z)
	p := pace{Open: open}
	ns := []int64{}
	busy := 0
	for k := 8; k >= 1; k-- {
		a, b := monday.AddDate(0, 0, -7*k), monday.AddDate(0, 0, -7*(k-1))
		n := t.int("SELECT COUNT(*) FROM issues WHERE workspace_id=? AND state='done' AND closed_at>=? AND closed_at<? AND project_id IN ("+project+") AND project_id IN ("+sees+")", ws, a.Unix(), b.Unix())
		p.Weeks = append(p.Weeks, platform.Point{Label: a.Format("2 Jan"), N: n})
		ns = append(ns, n)
		if n > 0 {
			busy++
		}
	}
	if busy < 4 {
		p.Sentence = fmt.Sprintf("In %d of the last 8 full weeks something was finished. From 4 on there is a forecast here.", busy)
		return p
	}
	p.Low, p.Hi = spread(ns)
	p.Known = true
	switch {
	case open == 0:
		p.Sentence = "Nothing is open."
	case p.Low == 0:
		p.Soonest = weeks(open, p.Hi)
		p.Sentence = fmt.Sprintf("At the pace of the better weeks (%d a week) %d open issues take about %s. There were weeks with nothing finished, so there is no honest latest date.", p.Hi, open, p.Soonest)
	default:
		p.Soonest, p.Latest = weeks(open, p.Hi), weeks(open, p.Low)
		if p.Soonest == p.Latest {
			p.Sentence = fmt.Sprintf("%d open issues take about %s, if the coming weeks are like the last eight.", open, p.Soonest)
		} else {
			p.Sentence = fmt.Sprintf("%d open issues take between %s and %s, if the coming weeks are like the last eight (%d to %d finished a week).", open, p.Soonest, p.Latest, p.Low, p.Hi)
		}
	}
	return p
}

func weeks(open, per int64) string {
	n := (open + per - 1) / per
	if n <= 1 {
		return "a week"
	}
	return fmt.Sprintf("%d weeks", n)
}

// load is one colleague in the workload table. People and agents have the same columns.
type load struct {
	Agent                              bool
	ID                                 int64
	Name, About, State, Keeper         string
	Ready, Doing, Waiting, Check       int64
	Owes, Done, Returned, Hours, Limit int64
	Cost                               string
	Seen                               int64
}

// part is a piece of the coloured bar.
type part struct {
	Class string
	Width int64
}

// Parts divides the bar. Ten issues fill it. With more than that the parts share it.
func (l load) Parts() []part {
	all := max(10, l.Ready+l.Doing+l.Waiting+l.Check)
	out := []part{}
	for _, p := range []part{{"b-doing", l.Doing}, {"b-waiting", l.Waiting}, {"b-check", l.Check}, {"b-ready", l.Ready}} {
		if p.Width > 0 {
			out = append(out, part{p.Class, p.Width * 100 / all})
		}
	}
	return out
}

func (l load) Worked() string { return spell(l.Hours) }

func (t *store) workload(ws int64, sees string, since int64) []load {
	in := " AND i.project_id IN (" + sees + ")"
	out := []load{}
	row := func(l load, col string) load {
		for _, r := range t.all("SELECT i.state,COUNT(*) AS n FROM issues i WHERE i.workspace_id=? AND i."+col+"=? AND i.state IN ('ready','doing','waiting','check')"+in+" GROUP BY i.state", ws, l.ID) {
			switch r.S("state") {
			case "ready":
				l.Ready = r.I("n")
			case "doing":
				l.Doing = r.I("n")
			case "waiting":
				l.Waiting = r.I("n")
			case "check":
				l.Check = r.I("n")
			}
		}
		r := t.one("SELECT COALESCE(SUM(d.state='passed'),0) AS done,COALESCE(SUM(d.state='returned'),0) AS back FROM deliveries d JOIN issues i ON i.id=d.issue_id WHERE d.workspace_id=? AND d."+col+"=? AND d.checked_at>=?"+in, ws, l.ID, since)
		l.Done, l.Returned = r.I("done"), r.I("back")
		l.Hours = t.int("SELECT COALESCE(SUM(g.secs),0) FROM stints g JOIN issues i ON i.id=g.issue_id WHERE g.workspace_id=? AND g."+col+"=? AND g.open=0 AND g.ended_at>=?"+in, ws, l.ID, since)
		return l
	}
	for _, m := range t.all("SELECT u.id,u.name,m.role FROM members m JOIN users u ON u.id=m.user_id WHERE m.workspace_id=? AND m.role<>'viewer' ORDER BY u.name", ws) {
		l := row(load{ID: m.I("id"), Name: m.S("name"), About: m.S("role"), State: "active"}, "user_id")
		l.Owes = t.int("SELECT COUNT(*) FROM asks a JOIN issues i ON i.id=a.issue_id WHERE a.to_user=? AND a.answered_at=0 AND a.workspace_id=?"+in, m.I("id"), ws)
		out = append(out, l)
	}
	month := t.monthOf(ws)
	for _, g := range t.all("SELECT a.*,u.name AS keeper FROM agents a LEFT JOIN users u ON u.id=a.keeper_id WHERE a.workspace_id=? AND a.state<>'removed' ORDER BY a.name", ws) {
		l := row(load{Agent: true, ID: g.I("id"), Name: g.S("name"), About: g.S("about"), State: g.S("state"), Keeper: g.S("keeper"), Limit: g.I("at_once"), Seen: g.I("seen_at")}, "agent_id")
		l.Cost = amount(t.int("SELECT COALESCE(SUM(c.amount),0) FROM costs c JOIN issues i ON i.id=c.issue_id WHERE c.agent_id=? AND c.month=?"+in, l.ID, month))
		out = append(out, l)
	}
	return out
}

// report holds what happened on one day, counted from the records and nothing else.
type report struct {
	Day, Prev, Next    string
	From, To           int64
	Hours              int
	Zone               string
	Closed, Dropped    []Row
	Returned, Asked    []Row
	Lost               []Row
	Written, Delivered int64
	Open               []Row // questions still open at this moment
	Hands              []Row // work by colleague
	Cost               string
	Currency           string
}

func (t *store) report(ws int64, sees string, day string, now time.Time) (report, error) {
	z := t.zone(ws)
	d := now.In(z)
	if day != "" {
		var err error
		if d, err = time.ParseInLocation("2006-01-02", day, z); err != nil {
			return report{}, fail("Choose a day.")
		}
	}
	a := dayStart(d, z)
	b := time.Date(d.Year(), d.Month(), d.Day()+1, 0, 0, 0, 0, z)
	r := report{Day: a.Format("2006-01-02"), From: a.Unix(), To: b.Unix(), Zone: z.String(), Hours: int(b.Sub(a).Round(time.Hour) / time.Hour), Currency: t.currency(ws)}
	r.Prev = time.Date(d.Year(), d.Month(), d.Day()-1, 12, 0, 0, 0, z).Format("2006-01-02")
	r.Next = time.Date(d.Year(), d.Month(), d.Day()+1, 12, 0, 0, 0, z).Format("2006-01-02")
	at := " AND i.project_id IN (" + sees + ") AND "
	issue := "p.key||'-'||i.num AS key,i.title"
	who := ",COALESCE(u.name,'') AS person,COALESCE(g.name,'') AS agent"
	names := func(a string) string {
		return " LEFT JOIN users u ON u.id=" + a + ".user_id LEFT JOIN agents g ON g.id=" + a + ".agent_id "
	}
	base := " JOIN issues i ON i.id=x.issue_id JOIN projects p ON p.id=i.project_id"
	hist := func(what string) []Row {
		return t.all("SELECT "+issue+who+",x.text,x.created_at FROM history x"+base+names("x")+"WHERE x.workspace_id=? AND x.what=?"+at+"x.created_at>=? AND x.created_at<? ORDER BY x.id LIMIT 300", ws, what, r.From, r.To)
	}
	r.Closed, r.Dropped, r.Returned, r.Lost = hist("done"), hist("dropped"), hist("returned"), hist("lost")
	r.Asked = t.all("SELECT "+issue+who+",x.text,x.created_at,x.answered_at FROM asks x"+base+names("x")+"WHERE x.workspace_id=?"+at+"x.created_at>=? AND x.created_at<? ORDER BY x.id LIMIT 300", ws, r.From, r.To)
	r.Open = t.all("SELECT "+issue+who+",x.text,x.created_at,w.name AS waits_for FROM asks x"+base+names("x")+" LEFT JOIN users w ON w.id=x.to_user WHERE x.workspace_id=? AND x.answered_at=0"+at+"1 ORDER BY x.id LIMIT 100", ws)
	r.Written = t.int("SELECT COUNT(*) FROM issues i WHERE i.workspace_id=?"+at+"i.created_at>=? AND i.created_at<?", ws, r.From, r.To)
	r.Delivered = t.int("SELECT COUNT(*) FROM deliveries x JOIN issues i ON i.id=x.issue_id WHERE x.workspace_id=?"+at+"x.created_at>=? AND x.created_at<?", ws, r.From, r.To)
	// a stint that runs over midnight counts for each day with its part
	r.Hands = t.all("SELECT COALESCE(u.name,'') AS person,COALESCE(g.name,'') AS agent,COUNT(DISTINCT x.issue_id) AS issues,SUM(MAX(0,MIN(CASE WHEN x.open=1 THEN ?4 ELSE x.ended_at END,?3)-MAX(x.started_at,?2))) AS secs FROM stints x"+base+names("x")+"WHERE x.workspace_id=?1"+at+"x.started_at<?3 AND (x.open=1 OR x.ended_at>=?2) GROUP BY x.user_id,x.agent_id ORDER BY secs DESC", ws, r.From, r.To, max(r.From, min(now.Unix(), r.To)))
	for _, h := range r.Hands {
		h["time"] = spell(h.I("secs"))
	}
	r.Cost = amount(t.int("SELECT COALESCE(SUM(x.amount),0) FROM costs x JOIN issues i ON i.id=x.issue_id WHERE x.workspace_id=?"+at+"x.created_at>=? AND x.created_at<?", ws, r.From, r.To))
	return r, t.err
}

// spell writes a duration exactly to the minute.
func spell(secs int64) string {
	switch {
	case secs < 60:
		return fmt.Sprintf("%d s", secs)
	case secs < 3600:
		return fmt.Sprintf("%d min", secs/60)
	}
	return fmt.Sprintf("%d h %02d min", secs/3600, secs/60%60)
}
