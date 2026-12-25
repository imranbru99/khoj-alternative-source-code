package app

import (
	"context"
	"fmt"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/imranbru99/khoj-alternative-source-code/internal/agent"
	"github.com/imranbru99/khoj-alternative-source-code/internal/notes"
	"github.com/imranbru99/khoj-alternative-source-code/internal/platform"
)

type (
	// Row is a database record.
	Row = platform.Row
	ctx = platform.Ctx
)

// The revision of a note is the id of its newest version, so a number is never used twice, even after a delete.
const schema = `
CREATE TABLE IF NOT EXISTS notes(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, path TEXT NOT NULL, pkey TEXT NOT NULL, title TEXT NOT NULL, body TEXT NOT NULL, hash TEXT NOT NULL, rev INTEGER NOT NULL DEFAULT 0, day TEXT NOT NULL DEFAULT '', access TEXT NOT NULL DEFAULT 'private', link TEXT NOT NULL DEFAULT '', conflict_of INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, deleted_at INTEGER NOT NULL DEFAULT 0);
CREATE UNIQUE INDEX IF NOT EXISTS ix_notes_path ON notes(workspace_id,user_id,pkey) WHERE deleted_at=0;
CREATE INDEX IF NOT EXISTS ix_notes_new ON notes(workspace_id,user_id,updated_at);
CREATE UNIQUE INDEX IF NOT EXISTS ix_notes_link ON notes(link) WHERE link<>'';
CREATE TABLE IF NOT EXISTS versions(id INTEGER PRIMARY KEY AUTOINCREMENT, note_id INTEGER NOT NULL REFERENCES notes(id) ON DELETE CASCADE, path TEXT NOT NULL, title TEXT NOT NULL, body TEXT NOT NULL, via TEXT NOT NULL, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_versions ON versions(note_id,id);
CREATE TABLE IF NOT EXISTS names(note_id INTEGER NOT NULL REFERENCES notes(id) ON DELETE CASCADE, name TEXT NOT NULL, rank INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_names ON names(note_id);
CREATE TABLE IF NOT EXISTS links(note_id INTEGER NOT NULL REFERENCES notes(id) ON DELETE CASCADE, target TEXT NOT NULL, text TEXT NOT NULL, line INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_links ON links(note_id);
CREATE INDEX IF NOT EXISTS ix_links_target ON links(target);
CREATE TABLE IF NOT EXISTS tags(note_id INTEGER NOT NULL REFERENCES notes(id) ON DELETE CASCADE, tag TEXT NOT NULL, PRIMARY KEY(note_id,tag));
CREATE TABLE IF NOT EXISTS chunks(id INTEGER PRIMARY KEY AUTOINCREMENT, note_id INTEGER NOT NULL REFERENCES notes(id) ON DELETE CASCADE, workspace_id INTEGER NOT NULL, user_id INTEGER NOT NULL, line INTEGER NOT NULL, head TEXT NOT NULL, text TEXT NOT NULL, hash TEXT NOT NULL, vec BLOB, vec_by TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS ix_chunks ON chunks(note_id);
CREATE INDEX IF NOT EXISTS ix_chunks_own ON chunks(workspace_id,user_id,vec_by);
CREATE VIRTUAL TABLE IF NOT EXISTS chunkidx USING fts5(text, title, tokenize='porter unicode61 remove_diacritics 2');
INSERT INTO chunkidx(chunkidx,rank) VALUES('secure-delete',1);
CREATE TRIGGER IF NOT EXISTS chunks_gone AFTER DELETE ON chunks BEGIN DELETE FROM chunkidx WHERE rowid=old.id; END;
CREATE TABLE IF NOT EXISTS prefs(workspace_id INTEGER NOT NULL, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, daily TEXT NOT NULL DEFAULT 'Daily', format TEXT NOT NULL DEFAULT 'md', template_id INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(workspace_id,user_id));
CREATE TABLE IF NOT EXISTS devices(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, name TEXT NOT NULL, prefix TEXT NOT NULL, hash TEXT NOT NULL UNIQUE, scope TEXT NOT NULL, folder TEXT NOT NULL DEFAULT '', last_seen INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS answers(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, question TEXT NOT NULL, folder TEXT NOT NULL DEFAULT '', text TEXT NOT NULL, sources TEXT NOT NULL, engine TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_answers ON answers(workspace_id,user_id,id);
CREATE TABLE IF NOT EXISTS watches(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, question TEXT NOT NULL, folder TEXT NOT NULL DEFAULT '', every TEXT NOT NULL, weekday INTEGER NOT NULL DEFAULT 1, at TEXT NOT NULL, mail INTEGER NOT NULL DEFAULT 0, paused INTEGER NOT NULL DEFAULT 0, next_at INTEGER NOT NULL, last_at INTEGER NOT NULL DEFAULT 0, last_note TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_watches ON watches(paused,next_at);
CREATE TABLE IF NOT EXISTS seen(watch_id INTEGER NOT NULL REFERENCES watches(id) ON DELETE CASCADE, hash TEXT NOT NULL, PRIMARY KEY(watch_id,hash));
CREATE TABLE IF NOT EXISTS findings(id INTEGER PRIMARY KEY AUTOINCREMENT, watch_id INTEGER NOT NULL REFERENCES watches(id) ON DELETE CASCADE, n INTEGER NOT NULL, text TEXT NOT NULL, sources TEXT NOT NULL, engine TEXT NOT NULL DEFAULT '', first INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_findings ON findings(watch_id,id);
CREATE TABLE IF NOT EXISTS meaning(workspace_id INTEGER PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE, base TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '', key TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '', retry_at INTEGER NOT NULL DEFAULT 0);
`

type service struct {
	a      *platform.App
	mu     sync.Mutex
	busy   map[int64]bool // workspaces whose passages are being embedded
	shared embedder       // embeddings endpoint of the server
}

// Setup registers modules, pages and background work.
func Setup(bg context.Context, a *platform.App) error {
	s := &service{a: a, busy: map[int64]bool{}, shared: embedder{Base: os.Getenv("EMBED_BASE_URL"), Name: os.Getenv("EMBED_MODEL"), Key: os.Getenv("EMBED_API_KEY"), Private: true}}
	for _, m := range s.modules() {
		if err := a.AddResource(m); err != nil {
			return err
		}
	}
	if _, err := a.DB.Exec(schema); err != nil {
		return err
	}
	s.noteRoutes()
	s.shareRoutes()
	s.askRoutes()
	s.watchRoutes()
	s.deviceRoutes()
	s.dataRoutes()
	a.Dashboard = s.today
	a.Starter = s.starter
	// Separate loops, so that one slow workspace does not hold up the others.
	for range 3 {
		a.Every(bg, 2*time.Second, s.embedNext)
	}
	for range 3 {
		a.Every(bg, 5*time.Second, s.runWatch)
	}
	a.Every(bg, time.Hour, func(context.Context) {
		_, _ = a.DB.Run("DELETE FROM notes WHERE deleted_at>0 AND deleted_at<?", platform.Now()-60*86400)
	})
	return nil
}

func (s *service) modules() []*platform.Resource {
	return []*platform.Resource{
		{Key: "templates", Title: "Templates", Singular: "template", Order: "name", Desc: "Starting texts for new notes. Everyone in the workspace can use them. {{date}}, {{weekday}}, {{time}} and {{title}} are filled in.", Fields: []platform.Field{
			{Name: "name", Label: "Name", Type: "text", Required: true, List: true},
			{Name: "about", Label: "When to use it", Type: "text", List: true},
			{Name: "format", Label: "Format", Type: "select", Options: []string{"markdown", "org"}, Default: "markdown", List: true},
			{Name: "folder", Label: "Folder for new notes", Type: "text", List: true, Help: "For example Meetings."},
			{Name: "body", Label: "Text", Type: "textarea", Required: true},
		}, Check: func(_ *ctx, r Row) error {
			if err := notes.CheckFolder(r.S("folder")); err != nil {
				return platform.UserError("Folder: " + err.Error() + ".")
			}
			return nil
		}},
		{Key: "vocabulary", Title: "Vocabulary", Singular: "word", Order: "word", Desc: "Words that mean the same in your notes. A search for one also finds the others, without any language model.", Fields: []platform.Field{
			{Name: "word", Label: "Word", Type: "text", Required: true, List: true},
			{Name: "same", Label: "Also called, separated by commas", Type: "text", Required: true, List: true},
			{Name: "meaning", Label: "Meaning", Type: "text", List: true},
		}},
	}
}

func (s *service) zone(uid int64) *time.Location {
	u, _ := s.a.DB.One("SELECT timezone FROM users WHERE id=?", uid)
	if l, err := time.LoadLocation(u.S("timezone")); err == nil {
		return l
	}
	return time.UTC
}

func (s *service) model(ws Row, tokens int64) agent.Model {
	t := .2
	if ws.S("llm_base") != "" && ws.S("llm_model") != "" {
		return agent.Model{Base: ws.S("llm_base"), Name: ws.S("llm_model"), Key: s.a.Open(ws.S("llm_key")), AllowPrivate: s.a.Cfg.AllowPrivateNet, Temperature: &t, MaxTokens: tokens}
	}
	return agent.Model{Base: s.a.Cfg.LLMBase, Name: s.a.Cfg.LLMModel, Key: s.a.Cfg.LLMKey, AllowPrivate: true, Temperature: &t, MaxTokens: tokens}
}

func (s *service) prefs(w who) Row {
	p, _ := s.a.DB.One("SELECT * FROM prefs WHERE workspace_id=? AND user_id=?", w.ws, w.uid)
	if p == nil {
		p = Row{"daily": "Daily", "format": "md", "template_id": int64(0)}
	}
	return p
}

// fill replaces the placeholders of a template.
func fill(body, title string, t time.Time) string {
	return strings.NewReplacer("{{date}}", t.Format("2006-01-02"), "{{weekday}}", t.Format("Monday"), "{{time}}", t.Format("15:04"), "{{title}}", title).Replace(strings.ReplaceAll(body, "\r", ""))
}

// daily returns the path and the first text of the daily note of a date.
func (s *service) daily(w who, t time.Time) (string, string) {
	p := s.prefs(w)
	day := t.Format("2006-01-02")
	name := path.Join(p.S("daily"), day+"."+p.S("format"))
	if tp, err := s.a.DB.One("SELECT * FROM templates WHERE id=? AND workspace_id=?", p.I("template_id"), w.ws); err == nil && tp != nil && (tp.S("format") == "org") == (p.S("format") == "org") {
		return name, fill(tp.S("body"), day, t)
	}
	if p.S("format") == "org" {
		return name, "#+title: " + day + "\n\n* " + t.Format("Monday, 2 January") + "\n\n"
	}
	return name, "# " + t.Format("Monday, 2 January") + "\n\n"
}

// capture adds a line to the daily note of today, also while it is being saved from elsewhere.
func (s *service) capture(w who, text, via string) (Row, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r", ""))
	if text == "" || len(text) > 20000 {
		return nil, platform.UserError("Write between 1 and 20,000 characters.")
	}
	now := time.Now().In(s.zone(w.uid))
	name, start := s.daily(w, now)
	line := "- " + now.Format("15:04") + " " + strings.ReplaceAll(text, "\n", "\n  ") + "\n"
	for try := 0; ; try++ {
		n, err := s.byPath(w, name)
		if err != nil {
			return nil, err
		}
		body, rev := start, int64(0)
		if n != nil {
			body, rev = n.S("body"), n.I("rev")
		}
		if body != "" && !strings.HasSuffix(body, "\n") {
			body += "\n"
		}
		out, err := s.put(w, put{Path: name, Base: rev, Body: body + line, Via: via})
		if _, clash := err.(*conflict); clash && try < 20 {
			continue
		}
		return out, err
	}
}

var starterTemplates = []Row{
	{"name": "Daily note", "about": "One page for each day", "format": "markdown", "folder": "Daily", "body": "# {{weekday}}, {{date}}\n\n## On my mind\n\n"},
	{"name": "Meeting", "about": "Who, what was decided, what is open", "format": "markdown", "folder": "Meetings", "body": "---\ntags: [meeting]\ndate: {{date}}\n---\n# {{title}}\n\nWith: \n\n## Decided\n\n- \n\n## Open\n\n- [ ] \n"},
	{"name": "Reading note", "about": "What a text says and what you think of it", "format": "markdown", "folder": "Reading", "body": "---\ntags: [reading]\ndate: {{date}}\n---\n# {{title}}\n\nBy: \n\n## What it says\n\n## What I think\n\n## Related\n\n- [[ ]]\n"},
	{"name": "Project (Org)", "about": "Goal, steps and log as an Org file", "format": "org", "folder": "Projects", "body": "#+title: {{title}}\n#+filetags: :project:\n\n* Goal\n\n* Steps\n** TODO First step\n\n* Log\n- {{date}} Started\n"},
}

func (s *service) starter(ws, owner int64) error {
	for _, r := range starterTemplates {
		x := Row{"workspace_id": ws, "created_by": owner, "created_at": platform.Now()}
		for k, v := range r {
			x[k] = v
		}
		if _, err := s.a.DB.Insert("templates", x); err != nil {
			return err
		}
	}
	_, err := s.a.DB.Insert("vocabulary", Row{"workspace_id": ws, "created_by": owner, "created_at": platform.Now(), "word": "meeting", "same": "call, catch-up", "meaning": "Any planned talk"})
	if err != nil {
		return err
	}
	w := who{ws, owner}
	_, err = s.put(w, put{Path: "Welcome.md", Body: welcome, Via: "Postil"})
	return err
}

const welcome = `# Welcome

This is a note. It is plain text, and it stays that way.

- Write two square brackets to link to another note, for example [[Ideas]]. The link is dotted because that note does not exist yet. Click it to start it.
- Add tags such as #start anywhere in the text.
- The margin on the right shows who links here, where this title is mentioned without a link, and which notes are related.

Open **Sync** to connect a folder on your computer. Only you can read your notes until you share one.
`

func plural(n int64, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
