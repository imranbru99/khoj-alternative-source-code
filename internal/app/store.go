package app

import (
	"database/sql"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/imranbru99/khoj-alternative-source-code/internal/notes"
	"github.com/imranbru99/khoj-alternative-source-code/internal/platform"
)

// who is a person in a workspace. Every read and write of notes is limited to one.
type who struct{ ws, uid int64 }

func me(c *ctx) who { return who{c.WSID(), c.UID()} }

// put describes one save. Base is the revision the writer has seen, 0 for a new note.
type put struct {
	Path, Body, Via, ConflictOf string
	Base, Created               int64
}

// conflict says that somebody else was faster. Note is the current state, or nil when it is gone.
type conflict struct {
	Reason string // changed, missing or exists
	Note   Row
}

func (c *conflict) Error() string {
	switch c.Reason {
	case "missing":
		return "this note was deleted or renamed in the meantime"
	case "exists":
		return "a note with this path exists already"
	}
	return "this note was changed in the meantime"
}

func (s *service) byPath(w who, p string) (Row, error) {
	return s.a.DB.One("SELECT * FROM notes WHERE workspace_id=? AND user_id=? AND pkey=? AND deleted_at=0", w.ws, w.uid, notes.Key(p))
}

// note loads a note of the person. Notes of others do not exist here.
func (s *service) note(w who, id int64) (Row, error) {
	n, err := s.a.DB.One("SELECT * FROM notes WHERE id=? AND workspace_id=? AND user_id=? AND deleted_at=0", id, w.ws, w.uid)
	if err == nil && n == nil {
		err = platform.ErrNotFound
	}
	return n, err
}

func one(tx *sql.Tx, q string, args ...any) (id, rev int64, p, hash, body string, err error) {
	err = tx.QueryRow("SELECT id,rev,path,hash,body FROM notes WHERE "+q, args...).Scan(&id, &rev, &p, &hash, &body)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

// room checks the plan. Conflict copies may go a little over it, because they keep text that would be lost.
func (s *service) room(tx *sql.Tx, w who, extra int64) error {
	ws, err := s.a.DB.One("SELECT * FROM workspaces WHERE id=?", w.ws)
	if err != nil {
		return err
	}
	lim, ok := s.a.PlanOf(ws).Limits["notes"]
	if !ok || lim < 0 {
		return nil
	}
	var n int64
	if err := tx.QueryRow("SELECT COUNT(*) FROM notes WHERE workspace_id=? AND deleted_at=0", w.ws).Scan(&n); err != nil {
		return err
	}
	if n >= lim+extra {
		return platform.UserError(fmt.Sprintf("The plan of this workspace includes %d notes. Upgrade or remove some.", lim))
	}
	return nil
}

// put saves a note when nobody changed it since Base. Otherwise it returns a conflict and changes nothing.
func (s *service) put(w who, in put) (Row, error) {
	if err := notes.CheckPath(in.Path); err != nil {
		return nil, platform.UserError("This path cannot be used: " + err.Error() + ".")
	}
	if err := notes.CheckBody(in.Body); err != nil {
		return nil, platform.UserError("This text cannot be saved: " + err.Error() + ".")
	}
	tx, err := s.a.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	id, rev, had, hash, _, err := one(tx, "workspace_id=? AND user_id=? AND pkey=? AND deleted_at=0", w.ws, w.uid, notes.Key(in.Path))
	if err != nil {
		return nil, err
	}
	h, now := notes.Hash(in.Body), platform.Now()
	clash := ""
	switch {
	case id == 0 && in.Base != 0:
		clash = "missing"
	case id != 0 && h == hash && had == in.Path: // the same text is never a conflict
		_ = tx.Rollback()
		return s.note(w, id)
	case id != 0 && in.Base == 0:
		clash = "exists"
	case id != 0 && in.Base != rev:
		clash = "changed"
	}
	if clash != "" {
		_ = tx.Rollback()
		n, err := s.byPath(w, in.Path)
		if err != nil {
			return nil, err
		}
		return nil, &conflict{clash, n}
	}
	if id == 0 {
		extra := int64(0)
		if in.ConflictOf != "" {
			extra = 50
		}
		if err := s.room(tx, w, extra); err != nil {
			return nil, err
		}
		made := now
		if in.Created > 0 && in.Created < now {
			made = in.Created
		}
		var of int64
		if in.ConflictOf != "" {
			if of, _, _, _, _, err = one(tx, "workspace_id=? AND user_id=? AND pkey=? AND deleted_at=0", w.ws, w.uid, notes.Key(in.ConflictOf)); err != nil {
				return nil, err
			}
		}
		res, err := tx.Exec("INSERT INTO notes(workspace_id,user_id,path,pkey,title,body,hash,conflict_of,created_at,updated_at) VALUES(?,?,?,?,'','','',?,?,?)", w.ws, w.uid, in.Path, notes.Key(in.Path), of, made, made)
		if err != nil {
			return nil, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return nil, err
		}
		now = made
	} else {
		in.Path = had // the spelling of an existing path is changed by moving only
	}
	if err := s.write(tx, w, id, in.Path, in.Body, in.Via, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.note(w, id)
}

// write stores text, version and everything that is derived from the text.
func (s *service) write(tx *sql.Tx, w who, id int64, p, body, via string, now int64) error {
	d := notes.Parse(p, body)
	res, err := tx.Exec("INSERT INTO versions(note_id,path,title,body,via,created_at) VALUES(?,?,?,?,?,?)", id, p, d.Title, body, platform.Trunc(60, via), platform.Now())
	if err != nil {
		return err
	}
	rev, err := res.LastInsertId()
	if err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE notes SET path=?,pkey=?,title=?,body=?,hash=?,rev=?,day=?,updated_at=? WHERE id=?", p, notes.Key(p), d.Title, body, notes.Hash(body), rev, d.Day, now, id); err != nil {
		return err
	}
	type vec struct {
		v  []byte
		by string
	}
	old := map[string]vec{} // unchanged passages keep their embedding
	rows, err := tx.Query("SELECT hash,vec,vec_by FROM chunks WHERE note_id=? AND vec_by<>''", id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var h string
		var v vec
		if err := rows.Scan(&h, &v.v, &v.by); err != nil {
			_ = rows.Close()
			return err
		}
		old[h] = v
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if err := unlist(tx, id); err != nil {
		return err
	}
	names := [][2]any{{notes.Name(notes.Stem(p)), 0}, {notes.Name(path.Base(notes.Stem(p))), 1}, {notes.Name(d.Title), 2}}
	for _, x := range d.Aliases {
		names = append(names, [2]any{notes.Name(x), 3})
	}
	for _, n := range names {
		if _, err := tx.Exec("INSERT INTO names(note_id,name,rank) VALUES(?,?,?)", id, n[0], n[1]); err != nil {
			return err
		}
	}
	for _, l := range d.Links {
		if _, err := tx.Exec("INSERT INTO links(note_id,target,text,line) VALUES(?,?,?,?)", id, l.Target, l.Text, l.Line); err != nil {
			return err
		}
	}
	for _, t := range d.Tags {
		if _, err := tx.Exec("INSERT OR IGNORE INTO tags(note_id,tag) VALUES(?,?)", id, t); err != nil {
			return err
		}
	}
	for _, c := range notes.Chunks(p, body) {
		h := notes.Hash(c.Head + "\n" + c.Text)
		res, err := tx.Exec("INSERT INTO chunks(note_id,workspace_id,user_id,line,head,text,hash,vec,vec_by) VALUES(?,?,?,?,?,?,?,?,?)", id, w.ws, w.uid, c.Line, c.Head, c.Text, h, old[h].v, old[h].by)
		if err != nil {
			return err
		}
		n, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO chunkidx(rowid,text,title) VALUES(?,?,?)", n, c.Text, d.Title+" "+c.Head+" "+strings.Join(d.Aliases, " ")+" "+strings.Join(d.Tags, " ")); err != nil {
			return err
		}
	}
	return nil
}

// unlist removes a note from links, tags and search.
func unlist(tx *sql.Tx, id int64) error {
	for _, t := range []string{"names", "links", "tags", "chunks"} {
		if _, err := tx.Exec("DELETE FROM "+t+" WHERE note_id=?", id); err != nil {
			return err
		}
	}
	return nil
}

// remove moves a note to the trash when nobody changed it since base. A base below zero skips the check.
func (s *service) remove(w who, p string, base int64) error {
	tx, err := s.a.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	id, rev, _, _, _, err := one(tx, "workspace_id=? AND user_id=? AND pkey=? AND deleted_at=0", w.ws, w.uid, notes.Key(p))
	if err != nil || id == 0 {
		return err // it is gone already, which is what was asked for
	}
	if base >= 0 && rev != base {
		_ = tx.Rollback()
		n, err := s.byPath(w, p)
		if err != nil {
			return err
		}
		return &conflict{"changed", n}
	}
	if _, err := tx.Exec("UPDATE notes SET deleted_at=?,access='private',link='' WHERE id=?", platform.Now(), id); err != nil {
		return err
	}
	if err := unlist(tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

// restore brings a note back from the trash. When the path is taken, it gets a new one.
func (s *service) restore(w who, id int64) (Row, error) {
	n, err := s.a.DB.One("SELECT * FROM notes WHERE id=? AND workspace_id=? AND user_id=? AND deleted_at>0", id, w.ws, w.uid)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return nil, platform.ErrNotFound
	}
	p, err := s.free(w, n.S("path"), "restored")
	if err != nil {
		return nil, err
	}
	tx, err := s.a.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.room(tx, w, 0); err != nil {
		return nil, err
	}
	res, err := tx.Exec("UPDATE notes SET deleted_at=0,path=?,pkey=? WHERE id=? AND deleted_at>0", p, notes.Key(p), id)
	if err != nil {
		return nil, err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return nil, platform.ErrNotFound
	}
	if err := s.write(tx, w, id, p, n.S("body"), "Restored from the trash", platform.Now()); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.note(w, id)
}

// free finds an unused path close to the wanted one.
func (s *service) free(w who, p, word string) (string, error) {
	for i := 0; i < 500; i++ {
		q := p
		if i > 0 {
			q = fmt.Sprintf("%s (%s %d)%s", notes.Stem(p), word, i, path.Ext(p))
			if i == 1 {
				q = fmt.Sprintf("%s (%s)%s", notes.Stem(p), word, path.Ext(p))
			}
		}
		n, err := s.byPath(w, q)
		if err != nil || n == nil {
			return q, err
		}
	}
	return "", platform.UserError("There are too many notes with this name.")
}

// move renames a note. History and sharing stay. With relink, links in other notes follow.
func (s *service) move(w who, from, to string, base int64, via string, relink bool) (Row, int, error) {
	if err := notes.CheckPath(to); err != nil {
		return nil, 0, platform.UserError("This path cannot be used: " + err.Error() + ".")
	}
	var before *book
	if relink {
		var err error
		if before, err = s.book(w); err != nil {
			return nil, 0, err
		}
	}
	tx, err := s.a.DB.Begin()
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	id, rev, had, _, body, err := one(tx, "workspace_id=? AND user_id=? AND pkey=? AND deleted_at=0", w.ws, w.uid, notes.Key(from))
	if err != nil {
		return nil, 0, err
	}
	if id == 0 {
		return nil, 0, &conflict{"missing", nil}
	}
	other, _, _, _, _, err := one(tx, "workspace_id=? AND user_id=? AND pkey=? AND deleted_at=0 AND id<>?", w.ws, w.uid, notes.Key(to), id)
	if err != nil {
		return nil, 0, err
	}
	if clash := map[bool]string{true: "exists"}[other != 0]; clash != "" || rev != base {
		if clash == "" {
			clash, to = "changed", from
		}
		_ = tx.Rollback()
		n, err := s.byPath(w, to)
		if err != nil {
			return nil, 0, err
		}
		return nil, 0, &conflict{clash, n}
	}
	if had == to {
		_ = tx.Rollback()
		n, err := s.note(w, id)
		return n, 0, err
	}
	if err := s.write(tx, w, id, to, body, via, platform.Now()); err != nil {
		return nil, 0, err
	}
	if err := tx.Commit(); err != nil {
		return nil, 0, err
	}
	changed := 0
	if relink {
		after, err := s.book(w)
		if err != nil {
			return nil, 0, err
		}
		in, err := s.a.DB.All("SELECT DISTINCT l.note_id,l.target FROM links l JOIN notes n ON n.id=l.note_id WHERE n.workspace_id=? AND n.user_id=? AND n.deleted_at=0", w.ws, w.uid)
		if err != nil {
			return nil, 0, err
		}
		stale := map[int64]map[string]bool{}
		for _, l := range in {
			if t := l.S("target"); before.find(t).ID == id && after.find(t).ID != id {
				if stale[l.I("note_id")] == nil {
					stale[l.I("note_id")] = map[string]bool{}
				}
				stale[l.I("note_id")][t] = true
			}
		}
		for nid, old := range stale {
			for try := 0; try < 5; try++ {
				n, err := s.note(w, nid)
				if err != nil {
					break
				}
				_, err = s.put(w, put{Path: n.S("path"), Base: n.I("rev"), Body: notes.Relink(n.S("path"), n.S("body"), old, to), Via: "Link updated"})
				if _, clash := err.(*conflict); clash {
					continue
				}
				if err != nil {
					return nil, changed, err
				}
				changed++
				break
			}
		}
	}
	n, err := s.note(w, id)
	return n, changed, err
}

// keep stores a text as a conflict copy next to the note it belongs to, so that nothing is lost.
func (s *service) keep(w who, p, body, by, via string) (Row, error) {
	for i := 1; i < 50; i++ {
		n, err := s.put(w, put{Path: notes.ConflictPath(p, by, time.Now().In(s.zone(w.uid)), i), Body: body, Via: via, ConflictOf: p})
		if _, clash := err.(*conflict); clash {
			continue
		}
		return n, err
	}
	return nil, platform.UserError("There are too many conflict copies of this note.")
}

type found struct {
	ID          int64
	Path, Title string
	rank        int64
}

// book knows which note a link leads to.
type book struct{ by map[string]found }

func (s *service) book(w who) (*book, error) {
	rs, err := s.a.DB.All("SELECT m.name,m.rank,n.id,n.path,n.title FROM names m JOIN notes n ON n.id=m.note_id WHERE n.workspace_id=? AND n.user_id=? AND n.deleted_at=0", w.ws, w.uid)
	if err != nil {
		return nil, err
	}
	b := &book{make(map[string]found, len(rs))}
	for _, r := range rs {
		f, k := found{r.I("id"), r.S("path"), r.S("title"), r.I("rank")}, r.S("name")
		o, ok := b.by[k]
		if !ok || f.rank < o.rank || (f.rank == o.rank && (len(f.Path) < len(o.Path) || (len(f.Path) == len(o.Path) && f.Path < o.Path))) {
			b.by[k] = f
		}
	}
	return b, nil
}

func (b *book) find(target string) found { return b.by[target] }
