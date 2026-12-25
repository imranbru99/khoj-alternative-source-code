// Package app contains the product modules.
package app

import "github.com/imranbru99/khoj-alternative-source-code/internal/platform"

// Brand is the product description used on every page.
var Brand = platform.Brand{
	Name: "Postil", Tagline: "Notes that remember each other",
	Description: "Postil is a self-hosted second brain over a folder of plain notes. Link Markdown and Org files, see what belongs together, search by words and meaning, ask questions with references and keep every device in step.",
	Repo:        "https://github.com/imranbru99/khoj-alternative-source-code",
	Features: []platform.Feature{
		{Icon: "share", Title: "Links in both directions", Text: "Write [[a name]] and both notes know about each other. The margin also shows where a title is mentioned without a link, and one click links it."},
		{Icon: "folder", Title: "Your folder stays yours", Text: "Notes are plain Markdown and Org files. A small sync command keeps a folder on your computer and the server in step, and never drops a text."},
		{Icon: "search", Title: "Search by words and meaning", Text: "Good word search out of the box, with your own list of words that mean the same. Connect an embeddings endpoint and it also finds what you said differently."},
		{Icon: "chat", Title: "Answers with references", Text: "Ask your notes. Every statement points to the passage it came from. Without a language model you get the best passages instead of a guess."},
		{Icon: "clock", Title: "Standing questions", Text: "Let a question run every day, week or month. You hear only about passages that are new since the last time."},
		{Icon: "bolt", Title: "On this day", Text: "Daily notes with one line of capture, and a look at what you wrote a week, a month or years before."},
		{Icon: "shield", Title: "Private to each person", Text: "Owners, managers and support staff cannot open your notes in the app. Share one note with the workspace or by link when you want to."},
		{Icon: "layers", Title: "Every version kept", Text: "Compare and restore older texts, take deleted notes back out of the trash and export everything as a folder."},
	},
	FAQ: []platform.QA{
		{Q: "Do I need a language model?", A: "No. Links, mentions, related notes, search, sync, standing questions and “on this day” work without one. A connected model writes answers from your passages instead of only quoting them."},
		{Q: "What happens when I edit the same note in two places?", A: "Both texts are kept. The version from the server stays under its name, and the other one is saved next to it as a conflict copy. You compare them in the browser and decide."},
		{Q: "Who can read my notes?", A: "Only you, inside the app. Whoever runs the server can reach the database. If a model or an embeddings endpoint is connected, it receives the passages it works on."},
		{Q: "Which files does the sync command touch?", A: "Files that end in .md, .markdown or .org in the folder you choose. Hidden files, links to other places and everything else are left alone."},
		{Q: "Can I use Postil with Obsidian, Logseq or Emacs?", A: "Yes. They work on the same folder of files. Links, tags, headers and aliases in the common forms are understood. Plugins and their special syntax are not."},
		{Q: "Is Postil the same as Khoj?", A: "No. It is an independent project with its own code and has no connection to Khoj."},
	},
	Plans: []platform.Plan{
		{Key: "free", Name: "Notebook", Blurb: "For trying it with your own notes.", Limits: map[string]int64{"questions": 200, "notes": 1000, "seats": 2}, Perks: []string{"1,000 notes", "200 questions a month", "Sync on 20 devices per person", "2 seats"}},
		{Key: "shelf", Name: "Shelf", Blurb: "For years of notes, or a small group.", Price: 900, Limits: map[string]int64{"questions": 5000, "notes": 25000, "seats": 10}, Perks: []string{"25,000 notes", "5,000 questions a month", "10 seats"}},
		{Key: "archive", Name: "Archive", Blurb: "For research groups and companies.", Price: 7900, Limits: map[string]int64{"questions": -1, "notes": -1, "seats": -1}, Perks: []string{"Unlimited notes", "Unlimited questions", "Unlimited seats"}},
	},
	Nav: []platform.NavItem{
		{Href: "/app/notes", Label: "Notes", Icon: "file", Min: "viewer"}, {Href: "/app/ask", Label: "Ask", Icon: "chat", Min: "viewer"}, {Href: "/app/watches", Label: "Standing questions", Icon: "clock", Min: "viewer"}, {Href: "/app/map", Label: "Map", Icon: "share", Min: "viewer"}, {Href: "/app/sync", Label: "Sync", Icon: "folder", Min: "viewer"}, {Href: "/app/shared", Label: "Shared", Icon: "users", Min: "viewer"}, {Href: "/app/templates", Label: "Templates", Icon: "layers", Min: "viewer"}, {Href: "/app/vocabulary", Label: "Vocabulary", Icon: "book", Min: "viewer"},
	},
	Metrics: map[string]string{"questions": "questions"},
	Post: platform.Post{Title: "Write the link before the note", Summary: "How a pile of notes becomes something you can walk through.",
		Body: "Folders ask where a note belongs. Links ask what it has to do with something else, and that question is easier to answer while you write.\n\nPut double square brackets around a name as soon as you mention it, even if the note behind it does not exist yet. When the same empty name turns up for the third time, you know what to write next.\n\nDo not tidy up old notes for their own sake. Repair a note when you pass through it. In Postil your notes stay ordinary files, so nothing is lost if you change your mind about the tool."},
	About:     []string{"A postil is a note in the margin of a page. For centuries, readers wrote them to connect one text with another.", "We think your notes should be ordinary files that outlive any app, that software should show where an answer comes from, and that nothing you wrote should ever be lost by a machine."},
	DocsIntro: "Connect a folder or a script to your own notes with a device key, and manage shared templates and vocabulary with a workspace key.",
}
