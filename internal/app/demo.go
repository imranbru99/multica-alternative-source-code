package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/imranbru99/multica-alternative-source-code/internal/crew"
	"github.com/imranbru99/multica-alternative-source-code/internal/hitch"
	"github.com/imranbru99/multica-alternative-source-code/internal/platform"
)

func demoDir(a *platform.App) string { return filepath.Join(a.Cfg.DataDir, "demo") }

// Seed fills the demo with a small print shop. Finished issues of the last weeks are invented,
// so that the plan and the report have something to count. The open ones are not: the example
// agents take, deliver and check them after the start, through the same connector and the same
// interface as yours would.
func Seed(a *platform.App, ws, owner int64) error {
	s, err := open(a)
	if err != nil {
		return err
	}
	if _, err := a.DB.Run("UPDATE workspaces SET name='Fernhill Print Works' WHERE id=?", ws); err != nil {
		return err
	}
	if err := os.MkdirAll(demoDir(a), 0o700); err != nil {
		return err
	}
	return s.change(func(t *store) error {
		now := platform.Now()
		role := func(r string) int64 {
			return t.int("SELECT user_id FROM members WHERE workspace_id=? AND role=?", ws, r)
		}
		manager, editor := role("manager"), role("editor")
		t.insert("boards", Row{"workspace_id": ws, "tz": "Europe/Berlin", "currency": "EUR"})
		base := func(r Row) Row {
			r["workspace_id"], r["created_by"], r["created_at"] = ws, manager, now-60*86400
			return r
		}
		kind := map[string]int64{}
		for _, k := range [][3]string{{"Task", "The result is described so that others can use it\nWhoever is affected has been told", "1"}, {"Sum", "Every line is counted\nThe total is written to the cent", "1"}, {"List", "No entry appears twice\nThe entries are in order", "1"}, {"Fix", "The cause is named\nThe case that went wrong was tried again", "1"}, {"Note", "", "0"}} {
			kind[k[0]] = t.insert("kinds", base(Row{"name": k[0], "done_when": k[1], "checked": atoi(k[2])}))
		}
		label := map[string]int64{}
		for _, l := range [][2]string{{"Customer", "rose"}, {"Paper", "sand"}, {"Website", "sea"}, {"Before the fair", "plum"}, {"Small", "stone"}} {
			label[l[0]] = t.insert("labels", base(Row{"name": l[0], "tone": l[1]}))
		}
		z := t.zone(ws)
		today := time.Now().In(z)
		monday := today.AddDate(0, 0, -(int(today.Weekday())+6)%7)
		day := func(n int) string { return monday.AddDate(0, 0, n).Format("2006-01-02") }
		t.insert("cycles", base(Row{"name": "Two weeks before", "starts_on": day(-14), "ends_on": day(-1), "goal": "Clear the old orders."}))
		cycle := t.insert("cycles", base(Row{"name": "Ready for the fair", "starts_on": day(0), "ends_on": day(13), "goal": "Everything for the stand is printed, counted and packed."}))
		project := func(key, name, about string, private int, lead int64) int64 {
			return t.insert("projects", Row{"workspace_id": ws, "key": key, "name": name, "about": about, "private": private, "lead_id": lead, "created_at": now - 60*86400})
		}
		shop := project("SHOP", "Shop floor", "Orders, paper and machines.", 0, manager)
		web := project("WEB", "Website", "The shop on the web and its texts.", 0, editor)
		pay := project("PAY", "Wages", "Only for those who need to know.", 1, owner)
		for _, u := range []int64{owner, manager} {
			t.insert("project_people", Row{"project_id": pay, "user_id": u, "may": "write"})
		}

		agents := map[string]int64{}
		for _, g := range []struct {
			name, about, hours, budget, role string
			keeper, once                     int64
			check                            bool
			kinds                            []string
		}{
			{"Abacus", "Adds up orders, to the cent. Asks when a price is missing.", "", "20", "sums", editor, 2, false, []string{"Sum"}},
			{"Linnet", "Sorts lists and removes what appears twice.", "Mon-Sun 00:00-24:00", "15", "lists", editor, 1, false, []string{"List"}},
			{"Proof", "Checks sums and lists by doing them once more.", "", "10", "check", manager, 3, true, []string{"Sum", "List"}},
			{"Night Owl", "Looks through the website when nobody uses it. Not connected in this demo.", "Mon-Fri 22:00-05:00", "5", "", manager, 1, false, []string{"Fix"}},
		} {
			p := profile{Name: g.name, About: g.about, Hours: g.hours, Budget: g.budget, Keeper: g.keeper, AtOnce: g.once, Pick: g.role != "check", Check: g.check, Hand: true, Open: g.role == ""}
			for _, k := range g.kinds {
				p.Kinds = append(p.Kinds, kind[k])
			}
			id, err := s.saveAgent(t, ws, 0, p, manager)
			if err != nil {
				return err
			}
			agents[g.name] = id
			for _, p := range []int64{shop, web} {
				t.insert("agent_projects", Row{"agent_id": id, "project_id": p})
			}
			key, err := t.newKey(id, "Demo computer", manager)
			if err != nil {
				return err
			}
			if g.role != "" {
				if err := demoFile(a, g.role, key, g.kinds, g.once); err != nil {
					return err
				}
			}
		}
		rule := func(pos int, name, project string, k, l int64, to string) {
			t.insert("rules", base(Row{"name": name, "position": pos, "project": project, "kind": k, "label": l, "give_to": to, "active": 1}))
		}
		rule(10, "Sums go to Abacus", "", kind["Sum"], 0, "Abacus")
		rule(20, "Lists go to Linnet", "", kind["List"], 0, "Linnet")
		rule(30, "What customers wait for", "", 0, label["Customer"], "Mahin Manager\nElena Editor")
		rule(40, "The website has a person", "WEB", 0, 0, "Elena Editor")

		// the past
		skill := t.insert("skills", Row{"workspace_id": ws, "title": "Write the currency after a total", "kind_id": kind["Sum"], "live": 2, "created_at": now - 40*86400})
		t.insert("skill_versions", Row{"skill_id": skill, "n": 1, "text": "Write the currency after the total.", "why": "A customer from Denmark asked.", "state": "approved", "user_id": editor, "judge_id": manager, "created_at": now - 40*86400, "judged_at": now - 39*86400})
		t.insert("skill_versions", Row{"skill_id": skill, "n": 2, "text": "Write the currency after every total, for example “Total: 12.50 EUR”.\n\n- Use the three letters, not the sign. Some printers cannot print it.\n- Do not convert anything. The order is in one currency.", "why": "The sign was missing on two delivery notes.", "state": "approved", "user_id": editor, "judge_id": manager, "note": "Good, short.", "created_at": now - 20*86400, "judged_at": now - 19*86400})
		old := func(n int64, project, k int64, title string, user, agent, checker, days, secs int64, back bool) {
			end := now - days*86400 - n*977%20000
			begin := end - secs
			t.run("UPDATE projects SET seq=seq+1 WHERE id=?", project)
			id := t.insert("issues", Row{"workspace_id": ws, "project_id": project, "num": t.int("SELECT seq FROM projects WHERE id=?", project), "title": title, "fold": fold(title), "kind_id": k, "state": "done", "user_id": user, "agent_id": agent, "by_user": manager, "rank": float64(n) * 1024, "created_at": begin - 7200, "updated_at": end, "started_at": begin, "closed_at": end})
			t.insert("history", Row{"workspace_id": ws, "issue_id": id, "user_id": manager, "what": "written", "created_at": begin - 7200})
			t.insert("stints", Row{"workspace_id": ws, "issue_id": id, "user_id": user, "agent_id": agent, "keeper_id": map[bool]int64{true: editor}[agent > 0], "job": "work", "started_at": begin, "tick": 0, "open": 0, "ended_at": end - secs/5, "secs": secs - secs/5, "how": "delivered"})
			dn := int64(1)
			if back {
				t.insert("deliveries", Row{"workspace_id": ws, "issue_id": id, "n": 1, "user_id": user, "agent_id": agent, "text": "First try.", "items": "[]", "state": "returned", "checker_user": checker, "correction": "Say which machine", "created_at": begin + secs/2, "checked_at": begin + secs*3/5})
				dn = 2
			}
			d := t.insert("deliveries", Row{"workspace_id": ws, "issue_id": id, "n": dn, "user_id": user, "agent_id": agent, "text": "Done.", "items": "[]", "state": "passed", "checker_user": checker, "created_at": end - secs/5, "checked_at": end})
			t.insert("history", Row{"workspace_id": ws, "issue_id": id, "user_id": checker, "what": "done", "text": "checked the delivery and closed the issue", "created_at": end})
			if agent > 0 {
				t.insert("costs", Row{"workspace_id": ws, "agent_id": agent, "issue_id": id, "amount": 31 + n%17*3, "what": "Computing time (an example)", "month": time.Unix(end, 0).In(z).Format("2006-01"), "created_at": end})
				if k == kind["Sum"] {
					t.insert("skill_issues", Row{"skill_id": skill, "issue_id": id, "delivery_id": d, "n": dn, "what": "used", "created_at": end})
				}
			}
		}
		titles := []string{"Order of the school choir", "Menus for the harbour inn", "Labels for the honey jars", "Posters for the summer play", "Cards for the bookshop", "Programmes for the concert", "Order of the chess club", "Tickets for the ferry"}
		people := []string{"Clean the rollers of the small press", "Replace the lamp above the cutting table", "Call the paper mill about the late delivery", "Print the sample book again", "Write the text about recycled paper", "Correct the prices of the postcards", "Take new pictures of the shop", "Repair the folding machine"}
		for n := int64(0); n < 34; n++ {
			days := 1 + n*58/34
			if n%2 == 0 {
				old(n, shop, kind["Sum"], titles[n/2%8], 0, agents["Abacus"], manager, days, 40+n*13%200, false)
			} else {
				u, c, p := editor, manager, web
				if n%4 == 1 {
					u, c, p = manager, owner, shop
				}
				old(n, p, kind["Task"], people[n/2%8], u, 0, c, days, 3600*(3+n*7%60), n%5 == 0)
			}
		}

		// the present
		add := func(project int64, k, title, body, state string, prio int64, by int64, labels ...string) (Row, error) {
			d := draft{Project: project, Kind: kind[k], Title: title, Body: body, State: state, Priority: prio}
			for _, l := range labels {
				d.Labels = append(d.Labels, label[l])
			}
			if project == shop {
				d.Cycle = cycle
			}
			return s.create(t, ws, d, who{user: by})
		}
		var made []Row
		for _, x := range []struct {
			p              int64
			k, title, body string
			state          string
			prio, by       int64
			labels         []string
		}{
			{shop, "Task", "Print and pack everything for the spring fair", "The stand opens on the second Saturday. We need the order lists, the price cards and the new posters.\n\n- Price cards in two sizes\n- Posters, 40 pieces\n- Boxes with labels", "backlog", 1, manager, []string{"Before the fair"}},
			{shop, "Sum", "Add up the order of the garden show", "Please add up the order and write the total.\n\n250 x 0.35 Postcard, spring\n18 x 6.50 Calendar, rest\n40 x 1.99 Sealing wax, red", "ready", 2, manager, []string{"Customer"}},
			{shop, "Sum", "Add up the order of the town library", "Please add up the order and write the total.\n\n1200 x 0.04 Reader card\n60 x ? Shelf sign\n4 x 18.75 Poster, large", "ready", 2, editor, []string{"Customer"}},
			{shop, "List", "Clean up the list of paper sorts", "- Laid paper, cream\n- Bamboo paper\n- Cotton  paper, 300 g\n- Laid paper, cream\n- Kraft paper", "ready", 3, manager, []string{"Paper"}},
			{shop, "List", "Clean up the list of the fair visitors", "- Harbour inn\n- Town  library\n- Chess club\n- Bookshop on the corner\n- Chess club", "ready", 3, manager, []string{"Before the fair"}},
			{shop, "Task", "Cut the price cards in two sizes", "85 x 55 mm and 148 x 105 mm, on cream paper.\n\n@Elena Editor please take the paper from the lower shelf.", "ready", 2, manager, []string{"Before the fair"}},
			{shop, "Task", "Order 40 poster tubes", "The last ones were too short for the large format.", "ready", 3, editor, []string{"Before the fair", "Small"}},
			{shop, "Fix", "The folding machine creases the last sheet", "Only with paper above 200 g. It began on Tuesday.", "ready", 1, editor, nil},
			{web, "Task", "Write the page about the fair", "Date, stand number, and what we show there.", "ready", 2, manager, []string{"Website"}},
			{web, "Fix", "The order form forgets the second address", "It happens when the form is sent with an empty name.", "backlog", 2, editor, []string{"Website", "Customer"}},
			{web, "Task", "New pictures for the postcards", "Daylight, no flash. The spring series first.", "backlog", 4, manager, []string{"Website"}},
			{web, "Note", "The colours on the website look paler than in print", "No need to act. A customer asked, and this is the answer we gave: screens shine, paper does not.", "backlog", 4, editor, nil},
			{pay, "Task", "Check the hours of the fair weekend", "Extra hours count one and a half times.", "ready", 2, owner, nil},
		} {
			i, err := add(x.p, x.k, x.title, x.body, x.state, x.prio, x.by, x.labels...)
			if err != nil {
				return err
			}
			made = append(made, i)
		}
		fair := made[0]
		for _, n := range []int{1, 4, 5, 6} {
			if err := s.setParent(t, t.issue(made[n].I("id")), fair.I("id"), who{user: manager}); err != nil {
				return err
			}
		}
		if err := s.wait(t, t.issue(made[8].I("id")), t.issue(made[6].I("id")), who{user: manager}); err != nil {
			return err
		}
		as := func(n int, u int64) error {
			return s.assign(t, t.issue(made[n].I("id")), u, 0, "", who{user: manager})
		}
		for _, x := range []struct {
			n int
			u int64
		}{{5, editor}, {6, editor}, {7, manager}, {12, manager}} {
			if err := as(x.n, x.u); err != nil {
				return err
			}
		}
		if err := s.start(t, t.issue(made[5].I("id")), who{user: editor}); err != nil {
			return err
		}
		if err := s.start(t, t.issue(made[7].I("id")), who{user: manager}); err != nil {
			return err
		}
		if err := s.start(t, t.issue(made[6].I("id")), who{user: editor}); err != nil {
			return err
		}
		if err := s.deliver(t, t.issue(made[6].I("id")), who{user: editor}, "40 tubes, 105 cm long, are ordered. They come on Thursday.", []string{"The order is in the folder “Suppliers”", "Mahin and the workshop know the day"}, nil); err != nil {
			return err
		}
		if _, err := s.comment(t, t.issue(made[7].I("id")), who{user: editor}, "", "I tried it with 170 g and it was fine. With 220 g each third sheet has a crease."); err != nil {
			return err
		}
		t.insert("views", Row{"workspace_id": ws, "user_id": manager, "name": "For the fair", "page": "board", "query": "label=" + itoa(label["Before the fair"]), "shared": 1})
		t.insert("views", Row{"workspace_id": ws, "user_id": manager, "name": "Customers wait", "page": "list", "query": "label=" + itoa(label["Customer"]) + "&state=open", "shared": 1})
		return t.err
	})
}

// demoFile writes the local file of a connector, exactly as a person would do it.
func demoFile(a *platform.App, role, key string, kinds []string, once int64) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	_, port, err := net.SplitHostPort(a.Cfg.Addr)
	if err != nil {
		return err
	}
	dir := filepath.Join(demoDir(a), role)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f := hitch.File{Board: "http://127.0.0.1:" + port, Key: "agent.key", State: "state", AtOnce: int(once)}
	job := "work"
	if role == "check" {
		job = "check"
	}
	for _, k := range kinds {
		f.Jobs = append(f.Jobs, hitch.Job{Kind: k, Job: job, Command: []string{exe, crew.AgentArg, role}, Minutes: 1})
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "agent.key"), []byte(key+"\n"), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "hitch.json"), b, 0o600)
}

func nap(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// playDemo keeps the connectors of the example agents running, each one as a program of its own.
func (s *service) playDemo(ctx context.Context) {
	exe, err := os.Executable()
	if err != nil {
		slog.Warn("the example agents cannot start")
		return
	}
	for _, role := range []string{"sums", "lists", "check"} {
		go func() {
			file := filepath.Join(demoDir(s.a), role, "hitch.json")
			for ctx.Err() == nil {
				if _, err := os.Stat(file); err != nil {
					nap(ctx, 300*time.Millisecond)
					continue
				}
				s.freshen(exe, file)
				if s.child(ctx, exe, file) == 1 {
					return // its key was taken away
				}
				nap(ctx, 3*time.Second)
			}
		}()
	}
}

// freshen writes the present place of the program and the port into the file. “go run” builds
// the program in another folder each time.
func (s *service) freshen(exe, file string) {
	b, err := os.ReadFile(file)
	var f hitch.File
	_, port, err2 := net.SplitHostPort(s.a.Cfg.Addr)
	if err != nil || err2 != nil || json.Unmarshal(b, &f) != nil {
		return
	}
	f.Board = "http://127.0.0.1:" + port
	for i := range f.Jobs {
		f.Jobs[i].Command[0] = exe
	}
	if b, err = json.MarshalIndent(f, "", "  "); err == nil {
		_ = os.WriteFile(file, b, 0o600)
	}
}

func (s *service) child(ctx context.Context, exe, file string) int {
	c := exec.CommandContext(ctx, exe, crew.HitchArg, file)
	c.Env = []string{"TZ=UTC", "PATH=" + os.Getenv("PATH")} // nothing else of the server
	if root := os.Getenv("SystemRoot"); root != "" {
		c.Env = append(c.Env, "SystemRoot="+root)
	}
	c.Stderr = os.Stderr
	if _, err := c.StdinPipe(); err != nil || c.Start() != nil {
		slog.Warn("a connector of the demo does not start", "file", filepath.Base(filepath.Dir(file)))
		return 2
	}
	_ = c.Wait() // the pipe stays open, and closes also when the server is killed
	return c.ProcessState.ExitCode()
}
