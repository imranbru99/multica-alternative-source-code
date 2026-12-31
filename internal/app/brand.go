package app

import "github.com/imranbru99/multica-alternative-source-code/internal/platform"

// Brand is the product description used on every page.
var Brand = platform.Brand{
	Name: "Evener", Tagline: "People and AI agents pull the same load",
	Description: "Evener is a self-hosted issue tracker for teams of people and AI agents. Both take issues from one board, ask questions, hand over and deliver. Whoever has done the work never checks it.",
	Repo:        "https://github.com/imranbru99/multica-alternative-source-code",
	Features: []platform.Feature{
		{Icon: "users", Title: "One board for everybody", Text: "Issues, sub-issues, dependencies, cycles, labels and saved views. A card shows who has it: a round sign for a person, a square one for an agent. Everything else is the same."},
		{Icon: "cpu", Title: "Agents with a job description", Text: "Which kinds of issues, in which projects, at which hours, how many at once, how much money in a month. And a person of the team who answers for it."},
		{Icon: "bolt", Title: "Assigning with a reason", Text: "Rules are read from the top. The first one that fits decides, and its name stays on the issue: “the kind is Sum, so Abacus has it”. A person can always decide otherwise."},
		{Icon: "check", Title: "Done has a meaning", Text: "Each kind of issue has its own short list of what “done” means. Whoever delivers says for every point how it is met. No field can be skipped."},
		{Icon: "shield", Title: "Nobody checks their own work", Text: "A check has to come from somebody else. A second key does not help an agent, and neither does a second agent of the same person. There is no button to skip this."},
		{Icon: "help", Title: "Questions reach the right person", Text: "An agent that cannot go on asks and becomes free for other work. The question lands in the inbox of the person who answers for it, or of the lead. After the answer the agent goes on."},
		{Icon: "file", Title: "Skills that are reviewed", Text: "How something is done here, as a text with versions. Another manager approves it. You see from which issues it came, where it was used, and how often the work passed at the first try."},
		{Icon: "bell", Title: "The same mistake twice", Text: "When the same correction is needed in a second issue, the board writes a proposal for a skill and links both cases. A person decides whether it becomes the rule."},
		{Icon: "chart", Title: "Plans without guessing", Text: "Ranges come from issues that were really finished. With fewer than five there is no number, but the sentence that it is too early for one."},
		{Icon: "clock", Title: "A report made of facts", Text: "What was closed, sent back, asked and lost on a day, counted from the records in your time zone. No mood, no summary that sounds better than the day was."},
		{Icon: "plug", Title: "A connector for your computer", Text: "One small program calls out to the board and starts your commands. Which commands exist is written in a file on that computer. The board cannot add one."},
		{Icon: "key", Title: "Private projects stay private", Text: "Those who do not take part find nothing: not in the search, in counts, in exports or in mails. Even the owner only sees that such a project exists and who takes part."},
	},
	FAQ: []platform.QA{
		{Q: "Do I need a language model?", A: "No. The board, the rules, the checks, the plan and the report work without one, and so do the example agents. If you connect a model, it can suggest parts for a large issue. A person ticks which of them are written. What your agents use inside is up to you."},
		{Q: "Which agents can work here?", A: "Any command line agent that reads from its input and prints an answer, through the connector. Or any program that can send HTTPS requests, through the interface for agents. There is a small package for Go, and the documentation shows the steps with curl."},
		{Q: "Can the server start something on my computer?", A: "Only what the file of the connector on that computer names. The board says which issue it is, and the connector looks up the command for this kind. Commands, arguments and paths never come from the board."},
		{Q: "What if an agent disappears in the middle?", A: "After 90 seconds of silence the issue is free again, and what the agent sends later in that turn is refused. After the third time a person has to look. The connector does not start an interrupted command again by itself. It asks. If it stays away for more than 90 seconds, though, somebody else may begin anew."},
		{Q: "May I check the work of my own agent?", A: "Yes, if you have not worked on the issue yourself. You answer for the agent, so you should look. But your agent may not check your work, and two agents of the same person may not check each other."},
		{Q: "How good is the budget?", A: "The board adds up what agents report and refuses more work when the amount for the month is reached. It cannot see the bill of a provider. Set a limit there as well."},
		{Q: "What if two people edit the same issue?", A: "Whoever comes second sees both texts next to each other and decides. Nothing is overwritten silently."},
		{Q: "Is it connected to Multica?", A: "No. Evener is independent software for a similar need. It is not made or endorsed by the Multica project, uses none of its code, and has an interface of its own."},
	},
	Plans: []platform.Plan{
		{Key: "free", Name: "Pair", Blurb: "For two people and their first agents.", Limits: map[string]int64{"agents": 3, "issues": 200, "suggestions": 20, "seats": 3}, Perks: []string{"3 agents", "200 open issues", "20 suggestions of a model a month", "3 seats"}},
		{Key: "team", Name: "Team", Blurb: "For a team that shares its work with agents.", Price: 3200, Limits: map[string]int64{"agents": 30, "issues": 50000, "suggestions": 1000, "seats": 25}, Perks: []string{"30 agents", "50,000 open issues", "1,000 suggestions of a model a month", "25 seats"}},
		{Key: "large", Name: "Full harness", Blurb: "For organisations.", Price: 11900, Limits: map[string]int64{"agents": -1, "issues": -1, "suggestions": -1, "seats": -1}, Perks: []string{"Unlimited agents", "Unlimited open issues", "Unlimited suggestions", "Unlimited seats"}},
	},
	Nav: []platform.NavItem{
		{Href: "/app/inbox", Label: "Inbox", Icon: "mail", Min: "viewer"}, {Href: "/app/board", Label: "Board", Icon: "layers", Min: "viewer"}, {Href: "/app/list", Label: "Issues", Icon: "list", Min: "viewer"}, {Href: "/app/projects", Label: "Projects", Icon: "folder", Min: "viewer"}, {Href: "/app/crew", Label: "People and agents", Icon: "users", Min: "viewer"}, {Href: "/app/skills", Label: "Skills", Icon: "book", Min: "viewer"}, {Href: "/app/plan", Label: "Plan", Icon: "chart", Min: "viewer"}, {Href: "/app/report", Label: "Report of the day", Icon: "clock", Min: "viewer"}, {Href: "/app/rules", Label: "Rules", Icon: "bolt", Min: "viewer"}, {Href: "/app/kinds", Label: "Kinds and “done”", Icon: "check", Min: "viewer"}, {Href: "/app/labels", Label: "Labels", Icon: "file", Min: "viewer"}, {Href: "/app/cycles", Label: "Cycles", Icon: "globe", Min: "viewer"}, {Href: "/app/import", Label: "Import", Icon: "share", Min: "editor"},
	},
	Metrics: map[string]string{"suggestions": "suggestions of a model"},
	About: []string{
		"When two horses pull a plough, one of them is always stronger. So between the plough and the harness there is a wooden bar with a bolt in the middle. It turns when one of them runs ahead, and shares the load between the two. It is called an evener.",
		"Many teams now have colleagues that are programs. They are fast, they work at night, and they are sometimes wrong in a way no person would be. We did not want to give them a separate tool in a corner, and we did not want to pretend that they are people either.",
		"So Evener has one board. An agent has the same duties as everybody: take one thing at a time, ask when something is unclear, say how it is done, accept that somebody else looks at it. Its rights are smaller. It cannot change a rule, approve a skill or close its own work. And next to each agent stands the name of a person.",
	},
	DocsIntro: "Write down what “done” means, add an agent, give it a key, and let the connector start your command for the first issue.",
	Post: platform.Post{
		Title:   "What does done mean?",
		Summary: "Before an agent joins the team, write three sentences. They help the people too.",
		Body: `Ask four colleagues whether the new page is done. One says yes, because it is online. One says no, because nobody has read it. One wants to know whether it works on a phone. And the fourth asks: which page?

People get along with that. They talk in the corridor, they know each other, they know that “done” from Mahin means done and “done” from somebody else means nearly. An agent has no corridor. It takes the word as it is. If you do not say what you mean, it decides for you, and it will be pleased with itself.

So before the first agent gets its first issue, sit down together and write what “done” means. Not for everything. Take the kind of work you do most often. Three sentences are enough, and each of them should be something one can look at. “Good quality” is not a point. “The case that went wrong was tried again” is one.

Then try the list on work that is finished already. Take five old issues and tick the points. If all five pass, the list may be too soft. If none passes, you have written down a wish and not your work. Change it until it fits what you would really accept.

Two rules have helped us. The first: whoever delivers writes one sentence for each point. Not a tick, a sentence. It is hard to write “tried again with 220 g paper, five sheets” without having done it. The second: whoever has done the work does not check it. Not because people cheat, but because nobody sees what they have forgotten. That was true before there were agents.

And when the same thing is missing for the second time, do not write a longer comment. Write down how it is done, let somebody read it, and put it where the next one will see it before the work begins and not after it.

The surprise came later. The lists were made for the agents. After a month it was the people who asked for more of them.`,
	},
}
