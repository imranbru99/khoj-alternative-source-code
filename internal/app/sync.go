package app

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/imranbru99/khoj-alternative-source-code/internal/notes"
	"github.com/imranbru99/khoj-alternative-source-code/internal/platform"
)

// The scopes of a device key. A key opens the notes of one person and nothing else.
var scopes = map[string][]string{
	"sync":    {"read", "write", "capture"},
	"read":    {"read"},
	"capture": {"capture"},
}

var errScope = errors.New("scope")

// device serves a route for device keys. It has its own keys, because these open private notes.
func (s *service) device(pattern, need string, h func(c *ctx, d Row) error) {
	s.a.Mux.HandleFunc(pattern, func(rw http.ResponseWriter, r *http.Request) {
		c := &ctx{W: rw, R: r, App: s.a}
		rw.Header().Set("Cache-Control", "no-store")
		key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		var d Row
		if ok && strings.HasPrefix(key, "dk_") {
			d, _ = s.a.DB.One("SELECT d.*,m.role FROM devices d JOIN users u ON u.id=d.user_id AND u.status='active' JOIN members m ON m.user_id=d.user_id AND m.workspace_id=d.workspace_id WHERE d.hash=?", platform.Hash(key))
		}
		if d == nil {
			_ = c.JSON(401, Row{"error": "missing or invalid device key"})
			return
		}
		if !s.a.Allow("device:"+d.S("id"), 1200, time.Minute) {
			rw.Header().Set("Retry-After", "30")
			_ = c.JSON(429, Row{"error": "rate limit reached: 1200 requests per minute"})
			return
		}
		c.WS, _ = s.a.DB.One("SELECT * FROM workspaces WHERE id=?", d.I("workspace_id"))
		c.User, _ = s.a.DB.One("SELECT * FROM users WHERE id=?", d.I("user_id"))
		c.Role = d.S("role")
		if c.User == nil || c.WS == nil || c.WS.S("status") != "active" {
			_ = c.JSON(403, Row{"error": "workspace is not active"})
			return
		}
		if !slices.Contains(scopes[d.S("scope")], need) {
			_ = c.JSON(403, Row{"error": "this key may not do that"})
			return
		}
		if d.I("last_seen") < platform.Now()-20 {
			_, _ = s.a.DB.Run("UPDATE devices SET last_seen=? WHERE id=?", platform.Now(), d.I("id"))
		}
		err := h(c, d)
		var ue platform.UserError
		var cf *conflict
		switch {
		case err == nil:
		case errors.As(err, &cf):
			out := Row{"error": cf.Error(), "reason": cf.Reason}
			if cf.Note != nil && inside(d, cf.Note.S("path")) {
				out["path"], out["rev"], out["hash"] = cf.Note.S("path"), cf.Note.I("rev"), cf.Note.S("hash")
			}
			_ = c.JSON(409, out)
		case errors.As(err, &ue):
			_ = c.JSON(422, Row{"error": ue.Error()})
		case errors.Is(err, platform.ErrNotFound):
			_ = c.JSON(404, Row{"error": "not found"})
		case errors.Is(err, errScope):
			_ = c.JSON(403, Row{"error": "this key is limited to the folder " + d.S("folder")})
		default:
			slog.Error("device request", "path", r.URL.Path, "err", err)
			_ = c.JSON(500, Row{"error": "internal error"})
		}
	})
}

// inside tells whether the key may see a path.
func inside(d Row, p string) bool {
	return d.S("folder") == "" || strings.HasPrefix(notes.Key(p), notes.Key(d.S("folder"))+"/")
}

func short(n Row) Row {
	return Row{"path": n.S("path"), "rev": n.I("rev"), "hash": n.S("hash"), "updated_at": n.I("updated_at")}
}

func decode(c *ctx, v any) error {
	if json.NewDecoder(c.R.Body).Decode(v) != nil {
		return platform.UserError("Send a JSON object.")
	}
	return nil
}

func (s *service) deviceRoutes() {
	a := s.a
	a.Member("GET /app/sync", "viewer", func(c *ctx) error { return s.syncPage(c, "") })
	a.Member("POST /app/sync", "viewer", func(c *ctx) error {
		name, scope, folder := c.F("name"), c.F("scope"), strings.Trim(c.F("folder"), "/")
		if name == "" || scopes[scope] == nil {
			return platform.UserError("Name the device and choose what its key may do.")
		}
		if err := notes.CheckFolder(folder); err != nil {
			return platform.UserError("Folder: " + err.Error() + ".")
		}
		if a.DB.Int("SELECT COUNT(*) FROM devices WHERE user_id=? AND workspace_id=?", c.UID(), c.WSID()) >= 20 {
			return platform.UserError("You can connect up to 20 devices.")
		}
		key := "dk_" + platform.Token(24)
		if _, err := a.DB.Insert("devices", Row{"workspace_id": c.WSID(), "user_id": c.UID(), "name": platform.Trunc(40, name), "prefix": key[:10], "hash": platform.Hash(key), "scope": scope, "folder": folder, "created_at": platform.Now()}); err != nil {
			return err
		}
		return s.syncPage(c, key)
	})
	a.Member("POST /app/sync/{id}/revoke", "viewer", func(c *ctx) error {
		n, err := a.DB.Changed("DELETE FROM devices WHERE id=? AND workspace_id=? AND user_id=?", c.ID("id"), c.WSID(), c.UID())
		if err != nil {
			return err
		}
		if n == 0 {
			return platform.ErrNotFound
		}
		return c.Go("/app/sync", "The key does not work any more. Files on the device stay.")
	})
	a.Member("POST /app/sync/daily", "viewer", func(c *ctx) error {
		dir, format, tp := strings.Trim(c.F("daily"), "/"), c.F("format"), num(c, "template_id")
		if err := notes.CheckFolder(dir); err != nil {
			return platform.UserError("Folder: " + err.Error() + ".")
		}
		if format != "md" && format != "org" {
			return platform.UserError("Choose a format.")
		}
		if tp > 0 {
			t, err := a.Record("templates", c.WSID(), tp)
			if err != nil {
				return err
			}
			if (t.S("format") == "org") != (format == "org") {
				return platform.UserError("The template has another format than the daily note.")
			}
		}
		if _, err := a.DB.Exec("INSERT INTO prefs(workspace_id,user_id,daily,format,template_id) VALUES(?1,?2,?3,?4,?5) ON CONFLICT(workspace_id,user_id) DO UPDATE SET daily=?3,format=?4,template_id=?5", c.WSID(), c.UID(), dir, format, tp); err != nil {
			return err
		}
		return c.Go("/app/sync", "Saved. Daily notes from now on use these settings.")
	})
	of := func(d Row) who { return who{d.I("workspace_id"), d.I("user_id")} }
	s.device("GET /api/v1/sync/me", "read", func(c *ctx, d Row) error {
		return c.JSON(200, Row{"person": c.User.S("name"), "workspace": c.WS.S("name"), "device": d.S("name"), "write": d.S("scope") == "sync", "folder": d.S("folder"), "account": fmt.Sprintf("%d-%d", d.I("workspace_id"), d.I("user_id")), "max_size": notes.MaxSize})
	})
	s.device("GET /api/v1/sync/notes", "read", func(c *ctx, d Row) error {
		w := of(d)
		sum, err := a.DB.One("SELECT COUNT(*) AS n,COALESCE(MAX(rev),0) AS top,COALESCE(SUM(rev),0) AS total FROM notes WHERE workspace_id=? AND user_id=? AND deleted_at=0", w.ws, w.uid)
		if err != nil {
			return err
		}
		tag := `"` + notes.Hash(sum.S("n") + "-" + sum.S("top") + "-" + sum.S("total") + "-" + d.S("folder"))[:24] + `"`
		c.W.Header().Set("ETag", tag)
		if c.R.Header.Get("If-None-Match") == tag {
			c.W.WriteHeader(http.StatusNotModified)
			return nil
		}
		rs, err := a.DB.All("SELECT path,rev,hash,updated_at FROM notes WHERE workspace_id=? AND user_id=? AND deleted_at=0 ORDER BY pkey", w.ws, w.uid)
		if err != nil {
			return err
		}
		out := []Row{}
		for _, r := range rs {
			if inside(d, r.S("path")) {
				out = append(out, r)
			}
		}
		return c.JSON(200, Row{"notes": out})
	})
	s.device("GET /api/v1/sync/note", "read", func(c *ctx, d Row) error {
		p := c.R.URL.Query().Get("path")
		if !inside(d, p) {
			return errScope
		}
		n, err := s.byPath(of(d), p)
		if err != nil {
			return err
		}
		if n == nil {
			return platform.ErrNotFound
		}
		out := short(n)
		out["body"] = n.S("body")
		return c.JSON(200, out)
	})
	s.device("PUT /api/v1/sync/note", "write", func(c *ctx, d Row) error {
		var in struct {
			Path       string
			Base       int64
			Body       *string
			ConflictOf string `json:"conflict_of"`
			Modified   int64
		}
		if err := decode(c, &in); err != nil {
			return err
		}
		if in.Body == nil || in.Base < 0 {
			return platform.UserError("Send path, base and body.")
		}
		if err := notes.CheckPath(in.Path); err != nil {
			return platform.UserError("This path cannot be used: " + err.Error() + ".")
		}
		if !inside(d, in.Path) {
			return errScope
		}
		n, err := s.put(of(d), put{Path: in.Path, Base: in.Base, Body: *in.Body, Via: "Sync, " + d.S("name"), ConflictOf: in.ConflictOf, Created: in.Modified})
		if err != nil {
			return err
		}
		return c.JSON(200, short(n))
	})
	s.device("DELETE /api/v1/sync/note", "write", func(c *ctx, d Row) error {
		p := c.R.URL.Query().Get("path")
		if !inside(d, p) {
			return errScope
		}
		base := Row{"n": c.R.URL.Query().Get("base")}.I("n")
		if base < 1 {
			return platform.UserError("Send the revision you have seen as base.")
		}
		if err := s.remove(of(d), p, base); err != nil {
			return err
		}
		return c.JSON(200, Row{"deleted": p})
	})
	s.device("POST /api/v1/sync/move", "write", func(c *ctx, d Row) error {
		var in struct {
			From, To string
			Base     int64
		}
		if err := decode(c, &in); err != nil {
			return err
		}
		if !inside(d, in.From) || !inside(d, in.To) {
			return errScope
		}
		n, _, err := s.move(of(d), in.From, in.To, in.Base, "Renamed, "+d.S("name"), false)
		if err != nil {
			return err
		}
		return c.JSON(200, short(n))
	})
	s.device("GET /api/v1/sync/search", "read", func(c *ctx, d Row) error {
		q := c.R.URL.Query().Get("q")
		if strings.TrimSpace(q) == "" || len(q) > 2000 {
			return platform.UserError("Send your search as q.")
		}
		hs, trouble, err := s.find(c.R.Context(), of(d), q, filter{Folder: d.S("folder"), Tag: c.R.URL.Query().Get("tag")}, 20, false)
		if err != nil {
			return err
		}
		return c.JSON(200, Row{"passages": s.sources(hs), "trouble": trouble})
	})
	s.device("POST /api/v1/sync/ask", "read", func(c *ctx, d Row) error {
		var in struct{ Question string }
		if err := decode(c, &in); err != nil {
			return err
		}
		r, err := s.answer(c.R.Context(), c, of(d), in.Question, d.S("folder"), func(string, any) {})
		if err != nil {
			return err
		}
		return c.JSON(200, Row{"answer": r.S("text"), "passages": unpack(r.S("sources")), "model": r.S("engine")})
	})
	s.device("POST /api/v1/sync/capture", "capture", func(c *ctx, d Row) error {
		var in struct{ Text string }
		if err := decode(c, &in); err != nil {
			return err
		}
		if name, _ := s.daily(of(d), time.Now().In(s.zone(d.I("user_id")))); !inside(d, name) {
			return errScope
		}
		n, err := s.capture(of(d), in.Text, "Captured, "+d.S("name"))
		if err != nil {
			return clash(err)
		}
		return c.JSON(200, Row{"path": n.S("path")}) // the key may not read, so it does not get the text
	})
}

func (s *service) syncPage(c *ctx, key string) error {
	w := me(c)
	ds, err := s.a.DB.All("SELECT * FROM devices WHERE workspace_id=? AND user_id=? ORDER BY id DESC", w.ws, w.uid)
	if err != nil {
		return err
	}
	cs, err := s.a.DB.All("SELECT k.id,k.title,k.path,k.created_at,n.path AS first FROM notes k LEFT JOIN notes n ON n.id=k.conflict_of WHERE k.workspace_id=? AND k.user_id=? AND k.deleted_at=0 AND k.conflict_of>0 ORDER BY k.id DESC LIMIT 100", w.ws, w.uid)
	if err != nil {
		return err
	}
	ts, err := s.a.DB.All("SELECT id,name,format FROM templates WHERE workspace_id=? ORDER BY name LIMIT 200", w.ws)
	if err != nil {
		return err
	}
	return c.Render("sync", Row{"Title": "Sync", "Devices": ds, "Clashes": cs, "Key": key, "Base": s.a.Cfg.BaseURL, "Prefs": s.prefs(w), "Templates": ts})
}

// dataRoutes covers import, export, deletion and the search by meaning.
func (s *service) dataRoutes() {
	a := s.a
	a.Member("GET /app/data", "viewer", func(c *ctx) error {
		w := me(c)
		return c.Render("data", Row{"Title": "Your data", "Count": a.DB.Int("SELECT COUNT(*) FROM notes WHERE workspace_id=? AND user_id=? AND deleted_at=0", w.ws, w.uid)})
	})
	a.Member("POST /app/data/export", "viewer", func(c *ctx) error {
		w := me(c)
		rows, err := a.DB.Query("SELECT path,body,updated_at FROM notes WHERE workspace_id=? AND user_id=? AND deleted_at=0 ORDER BY pkey", w.ws, w.uid)
		if err != nil {
			return err
		}
		defer rows.Close()
		c.W.Header().Set("Content-Type", "application/zip")
		c.W.Header().Set("Content-Disposition", `attachment; filename="notes.zip"`)
		z := zip.NewWriter(c.W)
		for rows.Next() {
			var p, body string
			var at int64
			if err := rows.Scan(&p, &body, &at); err != nil {
				return err
			}
			f, err := z.CreateHeader(&zip.FileHeader{Name: p, Method: zip.Deflate, Modified: time.Unix(at, 0)})
			if err != nil {
				return err
			}
			if _, err := io.WriteString(f, body); err != nil {
				return nil // the reader went away
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return z.Close()
	})
	a.Member("POST /app/data/import", "viewer", s.importFiles)
	a.Member("POST /app/data/delete", "viewer", func(c *ctx) error {
		w := me(c)
		if c.F("confirm") != "delete my notes" {
			return platform.UserError("Type “delete my notes” to confirm.")
		}
		for _, t := range []string{"notes", "answers", "watches", "devices", "prefs"} {
			if _, err := a.DB.Run("DELETE FROM "+t+" WHERE workspace_id=? AND user_id=?", w.ws, w.uid); err != nil {
				return err
			}
		}
		return c.Go("/app/data", "All your notes, versions, answers, questions and device keys in this workspace are deleted.")
	})
	a.Member("GET /app/meaning", "manager", func(c *ctx) error {
		e, m := s.embedder(c.WSID())
		all := a.DB.Int("SELECT COUNT(*) FROM chunks WHERE workspace_id=?", c.WSID())
		done := int64(0)
		if e.ready() {
			done = a.DB.Int("SELECT COUNT(*) FROM chunks WHERE workspace_id=? AND vec_by=?", c.WSID(), e.id())
		}
		return c.Render("meaning", Row{"Title": "Search by meaning", "M": m, "HasKey": m.S("key") != "", "Ready": e.ready(), "Shared": s.shared.ready(), "All": all, "Done": done, "Private": a.Cfg.AllowPrivateNet})
	})
	a.Member("POST /app/meaning", "manager", func(c *ctx) error {
		base, model := strings.TrimRight(c.F("base"), "/"), c.F("model")
		if base != "" && !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
			return platform.UserError("The endpoint starts with http:// or https://.")
		}
		if (base == "") != (model == "") {
			return platform.UserError("Fill in endpoint and model, or leave both empty.")
		}
		_, old := s.embedder(c.WSID())
		key := old.S("key")
		if c.F("key") != "" {
			key = a.Seal(c.F("key"))
		} else if c.F("clear") != "" || base == "" || base != old.S("base") { // a stored key is never sent to a new address
			key = ""
		}
		if base != "" {
			e := embedder{base, model, a.Open(key), a.Cfg.AllowPrivateNet}
			if _, err := e.vectors(c.R.Context(), []string{"test"}); err != nil {
				return platform.UserError("Not saved: " + err.Error() + ".")
			}
		}
		if _, err := a.DB.Exec("INSERT INTO meaning(workspace_id,base,model,key) VALUES(?1,?2,?3,?4) ON CONFLICT(workspace_id) DO UPDATE SET base=?2,model=?3,key=?4,error='',retry_at=0", c.WSID(), base, model, key); err != nil {
			return err
		}
		c.Audit("meaning.save", model)
		if base == "" {
			return c.Go("/app/meaning", "Saved.")
		}
		return c.Go("/app/meaning", "Connected. Your notes are being prepared now.")
	})
}

const maxUnpacked = 40 << 20

func (s *service) importFiles(c *ctx) error {
	if err := c.R.ParseMultipartForm(6 << 20); err != nil {
		return platform.UserError("The upload is too large. Send up to 5 MB at once, or use the sync command.")
	}
	type file struct {
		name, body string
		at         int64
	}
	in, skipped, size := []file{}, 0, 0
	add := func(name string, r io.Reader, at time.Time) error {
		name = strings.TrimPrefix(strings.ReplaceAll(name, `\`, "/"), "./")
		if !notes.IsNote(name) {
			skipped++
			return nil
		}
		b, err := io.ReadAll(io.LimitReader(r, notes.MaxSize+1))
		if err != nil {
			return platform.UserError("The archive could not be read. It may be damaged.")
		}
		if size += len(b); size > maxUnpacked {
			return platform.UserError("The archive is too large. Use the sync command for big folders.")
		}
		if notes.CheckPath(name) != nil || notes.CheckBody(string(b)) != nil {
			skipped++
			return nil
		}
		f := file{name, string(b), 0}
		if at.Year() > 1990 {
			f.at = at.Unix()
		}
		in = append(in, f)
		return nil
	}
	for _, h := range c.R.MultipartForm.File["file"] {
		f, err := h.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(f)
		_ = f.Close()
		if err != nil {
			return err
		}
		if !strings.EqualFold(path.Ext(h.Filename), ".zip") {
			if err := add(path.Base(strings.ReplaceAll(h.Filename, `\`, "/")), bytes.NewReader(b), time.Time{}); err != nil {
				return err
			}
			continue
		}
		z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return platform.UserError("The archive could not be read. It may be damaged.")
		}
		if len(z.File) > 20000 {
			return platform.UserError("The archive has too many files.")
		}
		for _, zf := range z.File {
			if zf.FileInfo().IsDir() || !zf.Mode().IsRegular() {
				continue
			}
			r, err := zf.Open()
			if err != nil {
				skipped++
				continue
			}
			err = add(zf.Name, r, zf.Modified)
			_ = r.Close()
			if err != nil {
				return err
			}
		}
	}
	if len(in) == 0 {
		return platform.UserError("No notes were found. Choose .md, .markdown or .org files, or a .zip with them.")
	}
	w, made, same, both := me(c), int64(0), int64(0), int64(0)
	for _, f := range in {
		old, err := s.byPath(w, f.name)
		if err != nil {
			return err
		}
		if old != nil && old.S("body") == f.body {
			same++
			continue
		}
		p := f.name
		if old != nil { // an import never writes over a note
			if p, err = s.free(w, p, "imported"); err != nil {
				return err
			}
			both++
		}
		if _, err := s.put(w, put{Path: p, Body: f.body, Via: "Import", Created: f.at}); err != nil {
			var ue platform.UserError
			if errors.As(err, &ue) {
				return platform.UserError(fmt.Sprintf("%d notes were imported, then: %s", made, ue.Error()))
			}
			return clash(err)
		}
		made++
	}
	msg := plural(made, "note imported.", "notes imported.")
	if both > 0 {
		msg += fmt.Sprintf(" %d of them got a new name, because the name was taken.", both)
	}
	if same > 0 {
		msg += " " + plural(same, "was", "were") + " there already."
	}
	if skipped > 0 {
		msg += " " + plural(int64(skipped), "file was", "files were") + " left out."
	}
	return c.Go("/app/notes", msg)
}
