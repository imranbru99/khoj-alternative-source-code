package app

import (
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/imranbru99/khoj-alternative-source-code/internal/notes"
	"github.com/imranbru99/khoj-alternative-source-code/internal/platform"
)

func num(c *ctx, k string) int64 { return Row{"n": c.F(k)}.I("n") }

func at(id any) string { return fmt.Sprintf("/app/notes/%v", id) }

// view renders links to the notes of the reader.
func (s *service) view(b *book, p string) notes.View {
	return notes.View{Dir: path.Dir(p), Tag: func(t string) string { return "/app/notes?tag=" + url.QueryEscape(t) }, Note: func(t string) (string, bool) {
		if f := b.find(t); f.ID > 0 {
			return at(f.ID), true
		}
		return "/app/new?title=" + url.QueryEscape(t), false
	}}
}

// textOf reads a text from a form and keeps the line ends of the note it replaces.
func textOf(c *ctx, old string) string {
	t := strings.ReplaceAll(c.R.FormValue("body"), "\r\n", "\n")
	if strings.Contains(old, "\r\n") {
		t = strings.ReplaceAll(t, "\n", "\r\n")
	}
	return t
}

// clash turns a conflict into a message for pages that hold no text of the person.
func clash(err error) error {
	var c *conflict
	if errors.As(err, &c) {
		return platform.UserError("Nothing was changed, because " + c.Error() + ". Reload the page and try again.")
	}
	return err
}

type dayGroup struct {
	Label, Date string
	Notes       []Row
}

// onDay lists the notes that belong to a date: by their own date, or else by the day they were written.
func (s *service) onDay(w who, t time.Time) ([]Row, error) {
	from := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	return s.a.DB.All("SELECT id,title,path,body FROM notes WHERE workspace_id=? AND user_id=? AND deleted_at=0 AND (day=? OR (day='' AND created_at>=? AND created_at<?)) ORDER BY path LIMIT 40", w.ws, w.uid, t.Format("2006-01-02"), from.Unix(), from.AddDate(0, 0, 1).Unix())
}

// back collects what was written on the same date before.
func (s *service) back(w who, t time.Time) ([]dayGroup, error) {
	out := []dayGroup{}
	add := func(label string, d time.Time) error {
		ns, err := s.onDay(w, d)
		if err != nil || len(ns) == 0 {
			return err
		}
		for _, n := range ns {
			n["Peek"] = peek(n)
		}
		out = append(out, dayGroup{label, d.Format("2006-01-02"), ns})
		return nil
	}
	if err := add("A week before", t.AddDate(0, 0, -7)); err != nil {
		return nil, err
	}
	if m := t.AddDate(0, -1, 0); m.Day() == t.Day() {
		if err := add("A month before", m); err != nil {
			return nil, err
		}
	}
	for y := 1; y <= 20; y++ {
		d := t.AddDate(-y, 0, 0)
		if d.Day() != t.Day() {
			continue
		}
		if err := add(plural(int64(y), "year before", "years before"), d); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// peek is the beginning of a note without its title.
func peek(n Row) string {
	for _, c := range notes.Chunks(n.S("path"), n.S("body")) {
		if t := notes.Flat(c.Text); t != "" {
			return platform.Trunc(150, t)
		}
	}
	return ""
}

func (s *service) today(c *ctx) (string, Row, error) {
	w, db := me(c), s.a.DB
	now := time.Now().In(s.zone(w.uid))
	d := Row{"Title": "Today", "Date": now.Format("Monday, 2 January"), "Day": now.Format("2006-01-02")}
	b, err := s.book(w)
	if err != nil {
		return "", nil, err
	}
	name, _ := s.daily(w, now)
	n, err := s.byPath(w, name)
	if err != nil {
		return "", nil, err
	}
	if n != nil {
		d["Daily"], d["Html"] = n, notes.HTML(name, n.S("body"), s.view(b, name))
	}
	if d["Back"], err = s.back(w, now); err != nil {
		return "", nil, err
	}
	if d["Recent"], err = db.All("SELECT id,title,path,updated_at FROM notes WHERE workspace_id=? AND user_id=? AND deleted_at=0 ORDER BY updated_at DESC,id DESC LIMIT 8", w.ws, w.uid); err != nil {
		return "", nil, err
	}
	if d["Clashes"], err = db.All("SELECT id,title,path FROM notes WHERE workspace_id=? AND user_id=? AND deleted_at=0 AND conflict_of>0 ORDER BY id DESC LIMIT 5", w.ws, w.uid); err != nil {
		return "", nil, err
	}
	if d["Found"], err = db.All("SELECT f.id,f.n,f.created_at,w.id AS watch,w.question FROM findings f JOIN watches w ON w.id=f.watch_id WHERE w.workspace_id=? AND w.user_id=? AND f.created_at>? AND f.id=(SELECT MAX(id) FROM findings WHERE watch_id=w.id) ORDER BY f.id DESC LIMIT 4", w.ws, w.uid, platform.Now()-10*86400); err != nil {
		return "", nil, err
	}
	if d["Missing"], err = s.missing(w, b, 6); err != nil {
		return "", nil, err
	}
	d["Count"] = db.Int("SELECT COUNT(*) FROM notes WHERE workspace_id=? AND user_id=? AND deleted_at=0", w.ws, w.uid)
	d["Links"] = db.Int("SELECT COUNT(*) FROM links l JOIN notes n ON n.id=l.note_id WHERE n.workspace_id=? AND n.user_id=?", w.ws, w.uid)
	return "dash", d, nil
}

// missing lists links to notes that do not exist yet.
func (s *service) missing(w who, b *book, limit int) ([]Row, error) {
	rs, err := s.a.DB.All("SELECT l.target,MIN(l.text) AS text,COUNT(DISTINCT l.note_id) AS n,MIN(n.id) AS note,MIN(n.title) AS title FROM links l JOIN notes n ON n.id=l.note_id WHERE n.workspace_id=? AND n.user_id=? GROUP BY l.target ORDER BY n DESC,l.target", w.ws, w.uid)
	if err != nil {
		return nil, err
	}
	out := []Row{}
	for _, r := range rs {
		if b.find(r.S("target")).ID == 0 && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, nil
}

type folder struct {
	Path, Name string
	Pad, N     int
}

// folders builds the tree of a person with the number of notes below every folder.
func (s *service) folders(w who) ([]folder, error) {
	rs, err := s.a.DB.All("SELECT path FROM notes WHERE workspace_id=? AND user_id=? AND deleted_at=0", w.ws, w.uid)
	if err != nil {
		return nil, err
	}
	n, name := map[string]int{}, map[string]string{}
	for _, r := range rs {
		for d := path.Dir(r.S("path")); d != "."; d = path.Dir(d) {
			n[notes.Key(d)]++
			name[notes.Key(d)] = d
		}
	}
	out := []folder{}
	for k, d := range name {
		out = append(out, folder{d, path.Base(d), strings.Count(d, "/"), n[k]})
	}
	slices.SortFunc(out, func(a, b folder) int {
		return cmp.Compare(strings.ReplaceAll(notes.Key(a.Path), "/", "\x00"), strings.ReplaceAll(notes.Key(b.Path), "/", "\x00"))
	})
	return out, nil
}

func (s *service) list(c *ctx) error {
	w, f, q := me(c), filter{strings.Trim(c.F("folder"), "/"), strings.ToLower(c.F("tag"))}, clipRunes(c.F("q"), 500)
	d := Row{"Title": "Notes", "Q": q, "Folder": f.Folder, "Tag": f.Tag}
	var err error
	if d["Folders"], err = s.folders(w); err != nil {
		return err
	}
	if d["Tags"], err = s.a.DB.All("SELECT t.tag,COUNT(*) AS n FROM tags t JOIN notes n ON n.id=t.note_id WHERE n.workspace_id=? AND n.user_id=? AND n.deleted_at=0 GROUP BY t.tag ORDER BY n DESC,t.tag LIMIT 60", w.ws, w.uid); err != nil {
		return err
	}
	d["Trash"] = s.a.DB.Int("SELECT COUNT(*) FROM notes WHERE workspace_id=? AND user_id=? AND deleted_at>0", w.ws, w.uid)
	if q != "" {
		hs, trouble, err := s.find(c.R.Context(), w, q, f, 80, true)
		if err != nil {
			return err
		}
		ts, seen, out := s.terms(w.ws, q, true), map[int64]bool{}, []Row{}
		for _, h := range hs {
			if !seen[h.Note] && len(out) < 40 {
				seen[h.Note] = true
				out = append(out, Row{"id": h.Note, "title": h.Title, "path": h.Path, "head": h.Head, "Text": marked(h.Text, ts, 260), "Words": h.Words, "Meaning": h.Meaning})
			}
		}
		d["Hits"], d["Trouble"] = out, trouble
		e, _ := s.embedder(w.ws)
		d["ByMeaning"] = e.ready()
		return c.Render("notes", d)
	}
	cond, args := f.sql()
	page := max(1, num(c, "page"))
	rs, err := s.a.DB.All("SELECT n.id,n.title,n.path,n.access,n.updated_at,n.conflict_of FROM notes n WHERE n.workspace_id=? AND n.user_id=? AND n.deleted_at=0"+cond+" ORDER BY n.updated_at DESC,n.id DESC LIMIT 61 OFFSET ?", append(append([]any{w.ws, w.uid}, args...), (page-1)*60)...)
	if err != nil {
		return err
	}
	if len(rs) > 60 {
		rs, d["Next"] = rs[:60], page+1
	}
	d["Rows"], d["Page"] = rs, page
	return c.Render("notes", d)
}

func (s *service) show(c *ctx) error {
	w := me(c)
	n, err := s.note(w, c.ID("id"))
	if err != nil {
		return err
	}
	b, err := s.book(w)
	if err != nil {
		return err
	}
	p := n.S("path")
	in, err := s.a.DB.All("SELECT l.note_id,l.target,l.line,x.title,x.path,x.body FROM links l JOIN notes x ON x.id=l.note_id WHERE x.workspace_id=?1 AND x.user_id=?2 AND x.deleted_at=0 AND l.note_id<>?3 AND l.target IN (SELECT name FROM names WHERE note_id=?3) ORDER BY x.updated_at DESC,l.line LIMIT 400", w.ws, w.uid, n.I("id"))
	if err != nil {
		return err
	}
	back, seen := []mention{}, map[int64]bool{}
	for _, l := range in {
		if k := l.I("note_id"); !seen[k] && b.find(l.S("target")).ID == n.I("id") {
			seen[k] = true
			back = append(back, mention{k, l.S("title"), l.S("path"), int(l.I("line")), lineOf(l.S("body"), int(l.I("line")))})
		}
	}
	ms, err := s.mentions(w, b, n, seen, 12)
	if err != nil {
		return err
	}
	rel, err := s.related(w, n, 6)
	if err != nil {
		return err
	}
	tags, err := s.a.DB.All("SELECT tag FROM tags WHERE note_id=? ORDER BY tag", n.I("id"))
	if err != nil {
		return err
	}
	return c.Render("note", Row{"Title": n.S("title"), "N": n, "Html": notes.HTML(p, n.S("body"), s.view(b, p)), "Back": back, "Mentions": ms, "Related": rel, "Tags": tags, "Dir": strings.TrimPrefix(path.Dir(p), "."), "Base": s.a.Cfg.BaseURL, "Versions": s.a.DB.Int("SELECT COUNT(*) FROM versions WHERE note_id=?", n.I("id"))})
}

func (s *service) editor(c *ctx, d Row) error {
	d["Max"] = notes.MaxSize
	return c.Render("edit", d)
}

func (s *service) noteRoutes() {
	a := s.a
	a.Member("GET /app/notes", "viewer", s.list)
	a.Member("GET /app/notes/{id}", "viewer", s.show)
	a.Member("GET /app/notes/{id}/edit", "viewer", func(c *ctx) error {
		n, err := s.note(me(c), c.ID("id"))
		if err != nil {
			return err
		}
		return s.editor(c, Row{"Title": n.S("title"), "N": n, "Body": n.S("body"), "File": n.S("path")})
	})
	a.Member("POST /app/notes/{id}", "viewer", func(c *ctx) error {
		w := me(c)
		n, err := s.a.DB.One("SELECT * FROM notes WHERE id=? AND workspace_id=? AND user_id=?", c.ID("id"), w.ws, w.uid)
		if err != nil {
			return err
		}
		if n == nil {
			return platform.ErrNotFound
		}
		body := textOf(c, n.S("body"))
		_, err = s.put(w, put{Path: n.S("path"), Base: num(c, "rev"), Body: body, Via: "Web"})
		var cf *conflict
		if errors.As(err, &cf) { // the text in the form must not be lost
			k, err := s.keep(w, n.S("path"), body, "web", "Web, saved over a newer version")
			if err != nil {
				return err
			}
			if cf.Note == nil {
				return c.Go(at(k.I("id")), "This note was deleted or renamed while you were writing. Your text is kept here.")
			}
			return c.Go(fmt.Sprintf("/app/conflicts/%d", k.I("id")), "This note was changed while you were writing. Both texts are kept. Choose below.")
		}
		if err != nil {
			return err
		}
		return c.Go(at(n.I("id")), "Saved.")
	})
	a.Member("GET /app/new", "viewer", func(c *ctx) error {
		w := me(c)
		ts, err := a.DB.All("SELECT id,name,about FROM templates WHERE workspace_id=? ORDER BY name LIMIT 100", w.ws)
		if err != nil {
			return err
		}
		title := notes.SafeName(path.Base("/" + strings.TrimSuffix(c.F("title"), "/")))
		dir := strings.Trim(c.F("folder"), "/")
		if i := strings.LastIndexByte(c.F("title"), '/'); i > 0 {
			dir = strings.Trim(c.F("title")[:i], "/")
		}
		d := Row{"Title": "New note", "Templates": ts, "Body": "", "New": true}
		if title != "" {
			r := []rune(title)
			title = strings.ToUpper(string(r[:1])) + string(r[1:])
			d["Body"] = "# " + title + "\n\n"
		} else {
			title = "Untitled"
		}
		ext := ".md"
		if t := num(c, "template"); t > 0 {
			tp, err := a.Record("templates", w.ws, t)
			if err != nil {
				return err
			}
			now := time.Now().In(s.zone(w.uid))
			if title == "Untitled" && tp.S("folder") == s.prefs(w).S("daily") {
				title = now.Format("2006-01-02")
			}
			d["Body"], d["Template"] = fill(tp.S("body"), title, now), t
			if dir == "" {
				dir = tp.S("folder")
			}
			if tp.S("format") == "org" {
				ext = ".org"
			}
		}
		if notes.CheckFolder(dir) != nil {
			dir = ""
		}
		if d["File"], err = s.free(w, path.Join(dir, title+ext), "2"); err != nil {
			return err
		}
		d["Asked"] = c.F("title")
		return s.editor(c, d)
	})
	a.Member("POST /app/new", "viewer", func(c *ctx) error {
		p := strings.TrimPrefix(c.F("path"), "/")
		if p != "" && !notes.IsNote(p) {
			p += ".md"
		}
		n, err := s.put(me(c), put{Path: p, Body: textOf(c, ""), Via: "Web"})
		var cf *conflict
		if errors.As(err, &cf) {
			return platform.UserError("There is already a note at this path. Go back and choose another name.")
		}
		if err != nil {
			return err
		}
		return c.Go(at(n.I("id")), "Note created.")
	})
	a.Member("POST /app/notes/{id}/move", "viewer", func(c *ctx) error {
		w := me(c)
		n, err := s.note(w, c.ID("id"))
		if err != nil {
			return err
		}
		to := strings.TrimPrefix(c.F("path"), "/")
		if to != "" && !notes.IsNote(to) {
			to += path.Ext(n.S("path"))
		}
		_, k, err := s.move(w, n.S("path"), to, num(c, "rev"), "Renamed", c.F("relink") != "")
		if err != nil {
			return clash(err)
		}
		msg := "Renamed."
		if k > 0 {
			msg = "Renamed. Links were updated in " + plural(int64(k), "note.", "notes.")
		}
		return c.Go(at(n.I("id")), msg)
	})
	a.Member("POST /app/notes/{id}/delete", "viewer", func(c *ctx) error {
		n, err := s.note(me(c), c.ID("id"))
		if err != nil {
			return err
		}
		if err := s.remove(me(c), n.S("path"), num(c, "rev")); err != nil {
			return clash(err)
		}
		return c.Go("/app/notes", "Moved to the trash. You can restore it there for 60 days.")
	})
	a.Member("GET /app/notes/{id}/history", "viewer", func(c *ctx) error {
		n, err := s.note(me(c), c.ID("id"))
		if err != nil {
			return err
		}
		vs, err := a.DB.All("SELECT id,path,via,created_at,LENGTH(body) AS size FROM versions WHERE note_id=? ORDER BY id DESC LIMIT 200", n.I("id"))
		if err != nil {
			return err
		}
		v := num(c, "v")
		if v == 0 {
			v = n.I("rev")
		}
		now, err := a.DB.One("SELECT * FROM versions WHERE id=? AND note_id=?", v, n.I("id"))
		if err != nil {
			return err
		}
		if now == nil {
			return platform.ErrNotFound
		}
		old, err := a.DB.One("SELECT * FROM versions WHERE id<? AND note_id=? ORDER BY id DESC LIMIT 1", v, n.I("id"))
		if err != nil {
			return err
		}
		return c.Render("history", Row{"Title": n.S("title"), "N": n, "Versions": vs, "V": now, "First": old == nil, "Diff": Diff(old.S("body"), now.S("body"))})
	})
	a.Member("POST /app/notes/{id}/restore", "viewer", func(c *ctx) error {
		w := me(c)
		n, err := s.note(w, c.ID("id"))
		if err != nil {
			return err
		}
		v, err := a.DB.One("SELECT * FROM versions WHERE id=? AND note_id=?", num(c, "v"), n.I("id"))
		if err != nil {
			return err
		}
		if v == nil {
			return platform.ErrNotFound
		}
		if _, err := s.put(w, put{Path: n.S("path"), Base: num(c, "rev"), Body: v.S("body"), Via: "Older version restored"}); err != nil {
			return clash(err)
		}
		return c.Go(at(n.I("id")), "Restored. The text from before is still in the history.")
	})
	a.Member("POST /app/notes/{id}/link", "viewer", func(c *ctx) error {
		w := me(c)
		n, err := s.note(w, c.ID("id"))
		if err != nil {
			return err
		}
		o, err := s.note(w, num(c, "from"))
		if err != nil {
			return err
		}
		b, err := s.book(w)
		if err != nil {
			return err
		}
		rs, err := a.DB.All("SELECT name FROM names WHERE note_id=? AND rank>0", n.I("id"))
		if err != nil {
			return err
		}
		own := []string{}
		for _, r := range rs {
			if b.find(r.S("name")).ID == n.I("id") {
				own = append(own, r.S("name"))
			}
		}
		body := o.S("body")
		from, to, _ := notes.Mention(notes.Parse(o.S("path"), body).Mask, own)
		if from < 0 || o.I("id") == n.I("id") {
			return platform.UserError("The mention is not there any more.")
		}
		text, target := body[from:to], path.Base(notes.Stem(n.S("path")))
		if b.find(notes.Norm(target)).ID != n.I("id") {
			target = notes.Stem(n.S("path"))
		}
		link := "[[" + target + "|" + text + "]]"
		if notes.IsOrg(o.S("path")) {
			link = "[[" + target + "][" + text + "]]"
		} else if text == target {
			link = "[[" + target + "]]"
		}
		if _, err := s.put(w, put{Path: o.S("path"), Base: o.I("rev"), Body: body[:from] + link + body[to:], Via: "Mention linked"}); err != nil {
			return clash(err)
		}
		return c.Go(at(n.I("id")), "Linked in “"+platform.Trunc(60, o.S("title"))+"”.")
	})
	a.Member("GET /app/names", "viewer", func(c *ctx) error {
		w, q := me(c), clipRunes(notes.Name(c.F("q")), 80)
		rs, err := a.DB.All("SELECT n.title,n.path FROM notes n WHERE n.workspace_id=?1 AND n.user_id=?2 AND n.deleted_at=0 AND EXISTS(SELECT 1 FROM names m WHERE m.note_id=n.id AND instr(m.name,?3)>0) ORDER BY instr(LOWER(n.title),?3)=1 DESC,n.updated_at DESC LIMIT 8", w.ws, w.uid, q)
		if err != nil {
			return err
		}
		for _, r := range rs {
			r["name"] = path.Base(notes.Stem(r.S("path")))
		}
		return c.JSON(200, Row{"data": rs})
	})
	a.Member("POST /app/capture", "viewer", func(c *ctx) error {
		if _, err := s.capture(me(c), c.F("text"), "Quick note"); err != nil {
			return err
		}
		return c.Go("/app", "Added to today.")
	})
	a.Member("GET /app/day/{date}", "viewer", func(c *ctx) error {
		w := me(c)
		t, err := time.ParseInLocation("2006-01-02", c.R.PathValue("date"), s.zone(w.uid))
		if err != nil || t.Year() < 1900 || t.Year() > 2200 {
			return platform.ErrNotFound
		}
		d := Row{"Title": t.Format("Monday, 2 January 2006"), "Date": t.Format("2006-01-02"), "Before": t.AddDate(0, 0, -1).Format("2006-01-02"), "After": t.AddDate(0, 0, 1).Format("2006-01-02")}
		b, err := s.book(w)
		if err != nil {
			return err
		}
		name, _ := s.daily(w, t)
		n, err := s.byPath(w, name)
		if err != nil {
			return err
		}
		if n != nil {
			d["Daily"], d["Html"] = n, notes.HTML(name, n.S("body"), s.view(b, name))
		}
		ns, err := s.onDay(w, t)
		if err != nil {
			return err
		}
		others := []Row{}
		for _, x := range ns {
			if x.I("id") != n.I("id") {
				x["Peek"] = peek(x)
				others = append(others, x)
			}
		}
		d["Others"] = others
		if d["Back"], err = s.back(w, t); err != nil {
			return err
		}
		if d["Mentions"], err = a.DB.All("SELECT DISTINCT n.id,n.title,n.path FROM links l JOIN notes n ON n.id=l.note_id WHERE n.workspace_id=? AND n.user_id=? AND n.deleted_at=0 AND l.target=? AND n.id<>? LIMIT 30", w.ws, w.uid, t.Format("2006-01-02"), n.I("id")); err != nil {
			return err
		}
		return c.Render("day", d)
	})
	a.Member("POST /app/day/{date}", "viewer", func(c *ctx) error {
		w := me(c)
		t, err := time.ParseInLocation("2006-01-02", c.R.PathValue("date"), s.zone(w.uid))
		if err != nil || t.Year() < 1900 || t.Year() > 2200 {
			return platform.ErrNotFound
		}
		name, body := s.daily(w, t)
		n, err := s.byPath(w, name)
		if err != nil {
			return err
		}
		if n == nil {
			if n, err = s.put(w, put{Path: name, Body: body, Via: "Web"}); err != nil {
				return clash(err)
			}
		}
		return c.Go(at(n.I("id"))+"/edit", "")
	})
	a.Member("GET /app/map", "viewer", s.chart)
	a.Member("GET /app/trash", "viewer", func(c *ctx) error {
		w := me(c)
		rs, err := a.DB.All("SELECT id,title,path,deleted_at FROM notes WHERE workspace_id=? AND user_id=? AND deleted_at>0 ORDER BY deleted_at DESC,id DESC LIMIT 300", w.ws, w.uid)
		if err != nil {
			return err
		}
		return c.Render("trash", Row{"Title": "Trash", "Rows": rs})
	})
	a.Member("POST /app/trash/{id}", "viewer", func(c *ctx) error {
		w := me(c)
		if c.F("forever") != "" {
			n, err := a.DB.Changed("DELETE FROM notes WHERE id=? AND workspace_id=? AND user_id=? AND deleted_at>0", c.ID("id"), w.ws, w.uid)
			if err != nil {
				return err
			}
			if n == 0 {
				return platform.ErrNotFound
			}
			return c.Go("/app/trash", "Deleted for good.")
		}
		n, err := s.restore(w, c.ID("id"))
		if err != nil {
			return err
		}
		return c.Go(at(n.I("id")), "Restored.")
	})
	a.Member("GET /app/conflicts/{id}", "viewer", func(c *ctx) error {
		k, n, err := s.pair(c)
		if err != nil {
			return err
		}
		return c.Render("conflict", Row{"Title": "Two texts for one note", "Copy": k, "N": n, "Diff": Diff(n.S("body"), k.S("body"))})
	})
	a.Member("POST /app/conflicts/{id}", "viewer", func(c *ctx) error {
		w := me(c)
		k, n, err := s.pair(c)
		if err != nil {
			return err
		}
		if k.I("rev") != num(c, "copy_rev") || n.I("rev") != num(c, "rev") {
			return platform.UserError("One of the two texts was changed in the meantime. Look at them again.")
		}
		switch c.F("do") {
		case "both":
			if _, err := a.DB.Run("UPDATE notes SET conflict_of=0 WHERE id=?", k.I("id")); err != nil {
				return err
			}
			return c.Go(at(k.I("id")), "Both notes stay.")
		case "copy", "edit":
			body := k.S("body")
			if c.F("do") == "edit" {
				body = textOf(c, n.S("body"))
			}
			if _, err := s.put(w, put{Path: n.S("path"), Base: n.I("rev"), Body: body, Via: "Conflict settled"}); err != nil {
				return clash(err)
			}
		case "first":
		default:
			return platform.UserError("Choose what to keep.")
		}
		if err := s.remove(w, k.S("path"), k.I("rev")); err != nil {
			return clash(err)
		}
		return c.Go(at(n.I("id")), "Settled. The other text is in the trash and in the history.")
	})
}

// pair loads a conflict copy and the note it belongs to.
func (s *service) pair(c *ctx) (Row, Row, error) {
	k, err := s.note(me(c), c.ID("id"))
	if err != nil {
		return nil, nil, err
	}
	n, err := s.note(me(c), k.I("conflict_of"))
	return k, n, err
}

// Diff compares two texts line by line. Every row has a kind: same, add or cut.
func Diff(a, b string) []Row {
	x, y := strings.Split(strings.ReplaceAll(a, "\r", ""), "\n"), strings.Split(strings.ReplaceAll(b, "\r", ""), "\n")
	if a == "" {
		x = nil
	}
	if b == "" {
		y = nil
	}
	out := []Row{}
	add := func(k, s string) { out = append(out, Row{"kind": k, "text": s}) }
	head, tail := 0, 0
	for head < len(x) && head < len(y) && x[head] == y[head] {
		head++
	}
	for tail < len(x)-head && tail < len(y)-head && x[len(x)-1-tail] == y[len(y)-1-tail] {
		tail++
	}
	for _, l := range x[:head] {
		add("same", l)
	}
	end := x[len(x)-tail:]
	x, y = x[head:len(x)-tail], y[head:len(y)-tail]
	if len(x) > 1500 || len(y) > 1500 {
		for _, l := range x {
			add("cut", l)
		}
		for _, l := range y {
			add("add", l)
		}
	} else {
		w := len(y) + 1
		t := make([]int32, (len(x)+1)*w)
		for i := len(x) - 1; i >= 0; i-- {
			for j := len(y) - 1; j >= 0; j-- {
				if x[i] == y[j] {
					t[i*w+j] = t[(i+1)*w+j+1] + 1
				} else {
					t[i*w+j] = max(t[(i+1)*w+j], t[i*w+j+1])
				}
			}
		}
		i, j := 0, 0
		for i < len(x) || j < len(y) {
			switch {
			case i < len(x) && j < len(y) && x[i] == y[j]:
				add("same", x[i])
				i, j = i+1, j+1
			case j == len(y) || (i < len(x) && t[(i+1)*w+j] >= t[i*w+j+1]):
				add("cut", x[i])
				i++
			default:
				add("add", y[j])
				j++
			}
		}
	}
	for _, l := range end {
		add("same", l)
	}
	return fold(out)
}

// fold leaves out long unchanged parts.
func fold(rows []Row) []Row {
	const around = 3
	near := make([]bool, len(rows))
	changed := false
	for i, r := range rows {
		if r.S("kind") != "same" {
			changed = true
			for j := max(0, i-around); j <= min(len(rows)-1, i+around); j++ {
				near[j] = true
			}
		}
	}
	if !changed {
		return rows[:min(len(rows), 60)]
	}
	out, skipped := []Row{}, int64(0)
	flush := func() {
		if skipped > 0 {
			out = append(out, Row{"kind": "gap", "text": plural(skipped, "unchanged line", "unchanged lines")})
			skipped = 0
		}
	}
	for i, r := range rows {
		if near[i] {
			flush()
			out = append(out, r)
		} else {
			skipped++
		}
	}
	flush()
	return out
}
