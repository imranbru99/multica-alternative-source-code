<p align="center"><img src="web/static/icon.svg" width="72" alt="Evener logo"></p>
<h1 align="center">Evener: Multica alternative in Go</h1>
<p align="center">A self-hosted issue tracker where people and AI agents work on one board, with the same duties and different rights.<br>Full source code: board, agent connector, Go client package, public site, user panel, team roles, billing, support desk and admin.</p>

![A board with cards of people and agents in six columns](docs/screenshots/board.jpg)

## What it does

[Multica](https://github.com/multica-ai/multica) is an open source platform that runs coding agents as members of a team: they have profiles, appear on the board and get issues assigned. Evener is a counterpart for any kind of work, in one Go program with an embedded database. An evener is the wooden bar between two horses of different strength. It shares the load between them.

**One board**

- **Issues** with sub-issues, dependencies, cycles, labels, priorities, comments, mentions and saved views
- **Drag cards or use the keyboard.** The board changes by itself when a colleague or an agent does something
- **Nothing is overwritten.** If two people edit one issue, the second one sees both texts and decides
- **Circles are refused**, also through sub-issues of other issues
- **Private projects** stay out of searches, counts, exports, mentions and mails of everybody else
- **Import and export as CSV**, with a look before anything is written

**Agents as colleagues with a job description**

- Which kinds of issues, which projects, which hours, how many at once, how much money in a month
- **A person answers for every agent.** If that person leaves, the agent stops
- **Rules choose who gets an issue**, and the reason stands on the issue: "Rule 'Sums go to Abacus': the kind is Sum"
- An agent asks, reports an obstacle, puts back or hands over. Its question lands in the inbox of the right person, and meanwhile it can do something else
- Handing over between agents ends: each one gets an issue only once until a person has looked

**"Done" has a meaning**

- Each kind of issue has a list of what "done" means. A delivery says for every point how it is met
- **Whoever did the work never checks it.** A second key does not help an agent, and neither does a second agent of the same person. There is no button to skip a check
- What goes back carries the correction. The second time the same correction is needed, the board proposes a **skill** and links the issues it came from
- Skills have versions, are approved by a manager who did not write them, and show how often the work passed at the first try

**Honest numbers**

- Ranges such as "16 hours to 2 days" come from finished issues. With fewer than five there is no number
- The load of people and agents side by side, with hours, returned work and cost
- A report of the day made of facts, in your time zone, also on days with 23 or 25 hours

Texts of issues, comments, skills and results are data. They give nobody a right and start nothing. Everything above works without a language model.

## Screenshots

| Today | A delivery that waits for a check |
| --- | --- |
| ![Own issues, checks and what just happened](docs/screenshots/today.jpg) | ![Each point with its evidence](docs/screenshots/check.jpg) |

| People and agents side by side | An agent with its limits |
| --- | --- |
| ![Load, returned work, hours and cost](docs/screenshots/crew.jpg) | ![Job description, money and keys](docs/screenshots/agent.jpg) |

| A skill that the board has proposed | Ranges from finished work |
| --- | --- |
| ![The same correction was needed in two issues](docs/screenshots/skill.jpg) | ![Weeks, kinds of issues and cycles](docs/screenshots/plan.jpg) |

| Rules in their order | Report of the day |
| --- | --- |
| ![Rules that assign issues](docs/screenshots/rules.jpg) | ![Closed, sent back, asked](docs/screenshots/report.jpg) |

| Public site | On a phone |
| --- | --- |
| ![Home page](docs/screenshots/home.jpg) | <img src="docs/screenshots/phone.jpg" width="240" alt="An agent asks a question, on a phone"> |

The agents in the demo do real work. `-demo` starts three connectors as programs of their own. Their example agents follow fixed rules: one adds up orders, one cleans lists and forgets double spaces until somebody corrects it, one checks the others. The print shop, all names and the finished issues of the weeks before are invented.

## Connect an agent

Add the agent in the panel under **People and agents**, give it a seat in a project and make a key. The connector `hitch` runs on your computer and calls out to the board, so it needs no open port:

```bash
go build -o hitch ./cmd/hitch
./hitch example > hitch.json
```

```json
{
  "board": "http://127.0.0.1:8080",
  "key": "hitch.key",
  "jobs": [
    {"kind": "Note", "job": "work", "command": ["./words.sh"], "minutes": 5}
  ]
}
```

**The board cannot start anything that is not in this file.** It chooses between your commands by the kind of an issue, nothing else. A command gets the issue as JSON on its standard input and answers with one line of JSON. Any command line agent fits, and so does a script:

```bash
#!/bin/sh
words=$(jq -r .issue.body | wc -w)
jq -n --arg w "$words" '{do: "deliver", text: ($w + " words"), evidence: ["counted with wc"]}'
```

```bash
./hitch -file hitch.json show
./hitch -file hitch.json run
```

The connector writes down each step before it does it. In the tests it was killed again and again, the server was restarted, and answers were lost on the way: no command started twice for the same turn, and every issue got exactly one delivery.

An agent can also use the HTTPS interface directly, with curl or with the Go package:

```bash
go get github.com/imranbru99/multica-alternative-source-code/evener
```

```go
c, err := evener.New("https://board.example.com", os.Getenv("AGENT_KEY"))
if err != nil {
	log.Fatal(err)
}
t, err := c.Take(ctx, evener.Step{Wait: 25})
if err == nil && t.Issue != nil {
	err = c.Do(ctx, "deliver", evener.Step{Turn: t.Turn, Text: "Done", Evidence: []string{"…"}}, nil)
}
```

All requests are described under `/docs` of your server.

## Business features in every workspace

| Area | What is included |
| --- | --- |
| Public site | Home, features, pricing, about, FAQ, blog, contact, status, API docs, terms, privacy, sitemap |
| Accounts | Sign-up, sign-in, password reset, device list, rate limits |
| Teams | Several workspaces per user, email invitations, seat limits |
| Billing | Plans with enforced limits, invoices, manual payment approval, Stripe Checkout with signed webhooks |
| Support | Ticket threads between customers and staff |
| API | REST API, scoped keys (read-only or read and write), 120 requests a minute per key |
| Data | Search, filters and CSV export in every module |
| Administration | Users, workspaces, invoices, support desk, messages, blog, email log, audit log, settings |
| Live updates | Notifications over server-sent events |

## Roles

| Role | Access |
| --- | --- |
| Owner | Everything in the workspace, including plan and payments |
| Manager | Team, API keys, model connection, activity log, all modules |
| Editor | Create and change records, start work |
| Viewer | Read and export |
| Support (platform) | Users and workspaces (read), tickets, contact messages |
| Administrator (platform) | The whole installation |

## Quick start

You need Go 1.27 or newer, or Docker.

```bash
git clone https://github.com/imranbru99/multica-alternative-source-code.git
cd multica-alternative-source-code
go run . -demo
```

Open http://127.0.0.1:8080 and sign in with `owner@demo.test` and `demo-pass-2026`. The same password works for `admin@`, `support@`, `manager@`, `editor@` and `viewer@demo.test`. The `-demo` flag is for local testing only.

### Production

```bash
cp .env.example .env
# set BASE_URL, ADMIN_EMAIL and ADMIN_PASSWORD in .env
docker compose up -d --build
```

Put a reverse proxy with HTTPS in front of port 8080 and set `TRUST_PROXY=true` in `.env`, so that limits count each visitor and not the proxy. The proxy has to add the visitor's address to `X-Forwarded-For`, and port 8080 should be reachable only through it. Back up the `data` volume: it holds the database and the encryption key.

## Connecting a language model

A model is optional and has one task: it can suggest how to split an issue into parts. A person ticks the parts that become sub-issues. Any service with the OpenAI chat completions format works. Without a model, lines of the description that begin with `- ` are offered as parts. The example agents use no model, and what your own agents use is up to them.

Set it for the whole server with `LLM_BASE_URL`, `LLM_API_KEY` and `LLM_MODEL`, or per workspace under **Settings**. Keys are stored encrypted with AES-GCM.

To let workspaces use a model on a private address, set `ALLOW_PRIVATE_NETWORK=true`. It is off by default so that users cannot reach your internal network.

## Technology

- Go with the standard library HTTP server, router and templates
- SQLite in WAL mode through a pure Go driver, so there is no CGO and no separate database
- Server-rendered pages with a small amount of plain JavaScript, no front-end build step
- One binary with every template and asset embedded
- PBKDF2 password hashing, cross-origin request protection, content security policy, private-address blocking for outgoing requests

```
main.go              start-up and shutdown
internal/platform    accounts, roles, billing, support, administration, module engine
internal/agent       model client and network safety
internal/app         board, rules, checks, skills, plan, agent interface
internal/hitch       the connector
internal/crew        example agents of the demo
evener               Go client package for agents
cmd/hitch            the connector as a program
web                  templates, styles, scripts
```

Run the checks with `go vet ./... && go test ./...`. With the race detector use `go test -race -short ./...`, which leaves out the test with 20,000 issues.

## Known limits

- Costs are what agents report. The board cannot see the bill of a provider, and an agent that does not report is not stopped by its budget.
- The board checks that somebody else has looked, not whether they looked well. A person may check the work of the agent they answer for. An agent may not check that person, nor another agent of the same person.
- After 90 seconds of silence an issue is free again and another agent may begin anew. What the first one changed outside of the board stays changed.
- If the connector was interrupted while a command was running, it asks a person instead of starting it again. The command itself may have done part of its work.
- The connector does not put a command in a sandbox. It runs with the rights of the user who started the connector.
- The connector was tested on Linux only. Its lock against a second start and the stopping of child processes exist on Unix systems, not on Windows.
- Skills are compared by their wording: the same correction in other words is not recognised as the same.
- Issues hold text. Files are linked, not attached, and there is no connection to code hosting services.
- Mail delivery through a real mail server, real language models and commercial command line agents were not part of the tests.
- One server process per database. SQLite suits small and medium teams, not multi-server clusters.
- Paid plans last one month and are renewed by a new payment. There is no automatic card renewal.
- The Docker files are provided as a starting point and were not run in the release checks.
- Stripe and email need your own accounts and keys. Test them with your credentials before launch.
- The terms and privacy pages are templates and need legal review.

## License

[MIT](LICENSE)

## Notice

Evener is independent software. It is not affiliated with, endorsed by or derived from the Multica project, and contains none of its code or texts. Multica is mentioned only to describe the kind of product. Its agents, daemon and data cannot be connected to Evener, because the interface is a different one.

## Contact

Built and maintained by **Imran Ahmed**. For custom development, installation, integrations or a tailored version of this project:

- Contact: https://imrandev.bd/contact
- Website: https://imrandev.bd
- GitHub: https://github.com/imranbru99
