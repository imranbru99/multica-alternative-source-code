// Package crew holds the example agents of the demo. They work with fixed rules and need no
// language model. Each one is an ordinary command: it reads a turn from its standard input
// and prints an answer. The connector of this repository starts them, like any other command.
package crew

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/imranbru99/multica-alternative-source-code/evener"
	"github.com/imranbru99/multica-alternative-source-code/internal/hitch"
)

const (
	AgentArg = "demo-agent" // runs one example agent for one turn
	HitchArg = "demo-hitch" // runs the connector until its input is closed
)

// Main runs what the first word asks for.
func Main(args []string) int {
	if len(args) != 2 {
		return 2
	}
	if args[0] == HitchArg {
		f, err := hitch.Load(args[1])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		ctx, stop := context.WithCancel(context.Background())
		go func() { _, _ = io.Copy(io.Discard, os.Stdin); stop() }()
		if err := hitch.Run(ctx, f, io.Discard); err != nil && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, "demo connector:", err)
			return 1
		}
		return 0
	}
	var t evener.Turn
	if json.NewDecoder(os.Stdin).Decode(&t) != nil || t.Issue == nil {
		return 2
	}
	_ = json.NewEncoder(os.Stdout).Encode(Answer(args[1], &t))
	return 0
}

type reply = map[string]any

// Answer is what an example agent says to a turn.
func Answer(role string, t *evener.Turn) reply {
	switch {
	case t.Job == "check":
		return review(t.Issue)
	case role == "sums":
		return sums(t.Issue)
	case role == "lists":
		return list(t.Issue)
	}
	return reply{"do": "put_back", "text": "I do not know how to do this."}
}

var row = regexp.MustCompile(`^[-*\s]*(\d{1,6}) x (\d{1,7}(?:\.\d{1,2})?|\?) (.+)$`)

// add calculates in whole cents, so nothing is lost by rounding.
func add(i *evener.Issue) (total *big.Int, rows int, missing string) {
	total = new(big.Int)
	for _, l := range strings.Split(i.Body, "\n") {
		m := row.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			continue
		}
		price := m[2]
		if price == "?" {
			price = answered(i, m[3])
		}
		if price == "" {
			return nil, 0, m[3]
		}
		a, b, _ := strings.Cut(price, ".")
		cents, _ := new(big.Int).SetString(a+(b + "00")[:2], 10)
		n, _ := new(big.Int).SetString(m[1], 10)
		total.Add(total, cents.Mul(cents, n))
		rows++
	}
	return total, rows, ""
}

var price = regexp.MustCompile(`\d{1,7}(\.\d{1,2})?`)

func answered(i *evener.Issue, what string) string {
	for _, q := range slices.Backward(i.Questions) {
		if strings.Contains(q.Question, "“"+what+"”") && q.Answer != "" {
			return price.FindString(q.Answer)
		}
	}
	return ""
}

func money(c *big.Int) string {
	s := fmt.Sprintf("%03s", c.String())
	return s[:len(s)-2] + "." + s[len(s)-2:]
}

func evidence(i *evener.Issue, by map[string]string, other string) []string {
	out := []string{}
	for _, p := range i.DoneWhen {
		e := other
		for word, v := range by {
			if strings.Contains(strings.ToLower(p), word) {
				e = v
			}
		}
		out = append(out, e)
	}
	return out
}

func knows(i *evener.Issue, word string) (bool, []int64) {
	for _, k := range i.Skills {
		if strings.Contains(strings.ToLower(k.Text), word) {
			return true, []int64{k.ID}
		}
	}
	return false, []int64{}
}

func sums(i *evener.Issue) reply {
	total, n, missing := add(i)
	if missing != "" {
		return reply{"do": "ask", "text": "What does one “" + missing + "” cost? There is no price on the line."}
	}
	if n == 0 {
		return reply{"do": "block", "text": "I find no lines of the form “3 x 12.50 Paper”."}
	}
	unit := ""
	ok, used := knows(i, "currency")
	if ok {
		unit = " EUR"
	}
	return reply{"do": "deliver", "text": fmt.Sprintf("%d lines added up in whole cents.\n\nTotal: %s%s", n, money(total), unit), "skills": used,
		"evidence": evidence(i, map[string]string{"line": fmt.Sprintf("%d lines read, none skipped", n), "total": "Total: " + money(total)}, "Done with fixed rules"),
		"costs":    []reply{{"amount": "0.0042", "for": "Computing time (an example)"}}}
}

func items(body string) []string {
	out := []string{}
	for _, l := range strings.Split(body, "\n") {
		if l, ok := strings.CutPrefix(strings.TrimSpace(l), "- "); ok {
			out = append(out, l)
		}
	}
	return out
}

const spaces = "Remove double spaces"

// list sorts entries and removes those that appear twice. It forgets double spaces until
// somebody corrects it, or until a skill tells it.
func list(i *evener.Issue) reply {
	in := items(i.Body)
	if len(in) == 0 {
		return reply{"do": "block", "text": "I find no list. Each entry begins with “- ”."}
	}
	know, used := knows(i, "double spaces")
	for _, d := range i.Deliveries {
		know = know || strings.Contains(strings.ToLower(d.Correction), "double spaces")
	}
	out := []string{}
	for _, l := range in {
		if know {
			l = strings.Join(strings.Fields(l), " ")
		}
		out = append(out, l)
	}
	slices.Sort(out)
	out = slices.Compact(out)
	return reply{"do": "deliver", "text": "- " + strings.Join(out, "\n- "), "skills": used,
		"evidence": evidence(i, map[string]string{"twice": fmt.Sprintf("%d entries came in, %d are left", len(in), len(out)), "order": "Sorted by letter"}, "Done with fixed rules"),
		"costs":    []reply{{"amount": "0.0018", "for": "Computing time (an example)"}}}
}

// review does the work once more in its own way and compares.
func review(i *evener.Issue) reply {
	if len(i.Deliveries) == 0 {
		return reply{"do": "put_back", "text": "There is no delivery."}
	}
	d := i.Deliveries[len(i.Deliveries)-1]
	bad, looked := "", ""
	switch i.Kind {
	case "Sum":
		total, n, _ := add(i)
		looked = fmt.Sprintf("Added up %d lines once more.", n)
		if total == nil || !strings.Contains(d.Text+"\n", "Total: "+money(total)) {
			bad = "The total is wrong"
		}
	case "List":
		got := items(d.Text)
		looked = fmt.Sprintf("Read %d entries.", len(got))
		if !slices.IsSorted(got) {
			bad = "Put the entries in order"
		} else if len(slices.Compact(slices.Clone(got))) != len(got) {
			bad = "Remove entries that appear twice"
		} else if strings.Contains(d.Text, "  ") {
			bad = spaces
		}
	default:
		return reply{"do": "put_back", "text": "I cannot judge this kind of work. A person should look."}
	}
	marks := []bool{}
	for range d.Points {
		marks = append(marks, bad == "")
	}
	return reply{"do": "check", "delivery": d.N, "pass": bad == "", "marks": marks, "text": looked, "correction": bad, "costs": []reply{{"amount": "0.0007", "for": "Computing time (an example)"}}}
}
