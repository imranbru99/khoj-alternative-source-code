package app

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/imranbru99/khoj-alternative-source-code/internal/agent"
	"github.com/imranbru99/khoj-alternative-source-code/internal/notes"
	"github.com/imranbru99/khoj-alternative-source-code/internal/platform"
)

// next returns the first planned time after now, in the time zone of the person.
func next(every string, weekday int64, clock string, now time.Time) time.Time {
	t, err := time.Parse("15:04", clock)
	if err != nil {
		t = time.Date(0, 1, 1, 8, 0, 0, 0, time.UTC)
	}
	for i := 0; i < 40; i++ {
		d := time.Date(now.Year(), now.Month(), now.Day()+i, t.Hour(), t.Minute(), 0, 0, now.Location())
		if !d.After(now) || (every == "week" && int64(d.Weekday()) != weekday) || (every == "month" && d.Day() != 1) {
			continue
		}
		return d
	}
	return now.AddDate(0, 0, 1)
}

// runWatch works on one standing question that is due.
func (s *service) runWatch(bg context.Context) {
	q, err := s.a.DB.One("SELECT q.* FROM watches q JOIN workspaces w ON w.id=q.workspace_id AND w.status='active' JOIN users u ON u.id=q.user_id AND u.status='active' JOIN members m ON m.workspace_id=q.workspace_id AND m.user_id=q.user_id WHERE q.paused=0 AND q.next_at<=? ORDER BY q.next_at LIMIT 1", platform.Now())
	if err != nil {
		slog.Error("standing questions", "err", err)
		return
	}
	if q == nil {
		return
	}
	at := next(q.S("every"), q.I("weekday"), q.S("at"), time.Now().In(s.zone(q.I("user_id"))))
	// only one loop gets the job, because the time is moved in the same step
	if n, err := s.a.DB.Changed("UPDATE watches SET next_at=? WHERE id=? AND next_at=?", at.Unix(), q.I("id"), q.I("next_at")); err != nil || n == 0 {
		return
	}
	if _, err := s.watch(bg, q); err != nil {
		slog.Error("standing question", "id", q.I("id"), "err", err)
	}
}

// watch looks for passages that were not delivered before and stores a finding when there are any.
func (s *service) watch(bg context.Context, q Row) (int, error) {
	x, cancel := context.WithTimeout(bg, 3*time.Minute)
	defer cancel()
	key := -q.I("id") // the same map as the embeddings, which use positive numbers
	s.mu.Lock()
	taken := s.busy[key]
	s.busy[key] = true
	s.mu.Unlock()
	if taken {
		return 0, platform.UserError("This question is running already.")
	}
	defer func() {
		s.mu.Lock()
		delete(s.busy, key)
		s.mu.Unlock()
	}()
	w, id := who{q.I("workspace_id"), q.I("user_id")}, q.I("id")
	hs, trouble, err := s.find(x, w, q.S("question"), filter{Folder: q.S("folder")}, 400, false)
	if err != nil {
		return 0, err
	}
	first := q.I("last_at") == 0
	fresh := []hit{}
	for _, h := range hs {
		if s.a.DB.Int("SELECT COUNT(*) FROM seen WHERE watch_id=? AND hash=?", id, h.Hash) == 0 {
			fresh = append(fresh, h)
		}
	}
	note := "Nothing new"
	if trouble != "" {
		note += ", search by meaning did not answer"
	}
	if len(fresh) > 0 {
		show := fresh[:min(12, len(fresh))]
		ss := s.sources(show)
		text, engine := "", ""
		ws, err := s.a.DB.One("SELECT * FROM workspaces WHERE id=?", w.ws)
		if err != nil {
			return 0, err
		}
		if m := s.model(ws, 900); m.Ready() && s.a.Spend(w.ws, "questions", 1) == nil {
			out, _, err := m.Chat(x, []agent.Message{{Role: "system", Content: "A person asks the same question of their own notes regularly. You get only the passages that are new or changed since the last time. Say in a few sentences what they add to the question. " + rules}, {Role: "user", Content: "New passages:\n" + numbered(ss) + "\nStanding question: " + q.S("question")}}, nil)
			if text = strings.TrimSpace(out.Content); err != nil || text == "" {
				slog.Warn("model failed", "err", err)
				text = ""
			} else {
				engine = m.Name
			}
		}
		if text == "" {
			lead := plural(int64(len(fresh)), "passage is", "passages are") + " new or changed since last time:"
			if first {
				lead = "This is what your notes say today. From now on you get only what is new:"
			}
			text = quote(lead, ss, 6)
		}
		if len(fresh) > len(show) {
			text += fmt.Sprintf("\n\n*%d more passages match. They count as delivered.*", len(fresh)-len(show))
		}
		tx, err := s.a.DB.Begin()
		if err != nil {
			return 0, err
		}
		defer func() { _ = tx.Rollback() }()
		if _, err := tx.Exec("INSERT INTO findings(watch_id,n,text,sources,engine,first,created_at) VALUES(?,?,?,?,?,?,?)", id, len(fresh), text, pack(ss), engine, first, platform.Now()); err != nil {
			return 0, err
		}
		for _, h := range fresh {
			if _, err := tx.Exec("INSERT OR IGNORE INTO seen(watch_id,hash) VALUES(?,?)", id, h.Hash); err != nil {
				return 0, err
			}
		}
		if err := tx.Commit(); err != nil {
			return 0, err
		}
		note = plural(int64(len(fresh)), "new passage", "new passages")
		href := fmt.Sprintf("/app/watches/%d", id)
		s.a.Notify(w.uid, note+" for “"+platform.Trunc(60, q.S("question"))+"”", href)
		if q.B("mail") {
			// staff can read the mail log, so the mail names neither the question nor a note
			if u, err := s.a.DB.One("SELECT email FROM users WHERE id=?", w.uid); err == nil && u != nil {
				s.a.Mail(u.S("email"), "Your standing question has news", "One of your standing questions found "+note+" in your notes.\n\nOpen it: "+s.a.Cfg.BaseURL+href+"\n")
			}
		}
	}
	_, err = s.a.DB.Run("UPDATE watches SET last_at=?,last_note=? WHERE id=?", platform.Now(), note, id)
	return len(fresh), err
}

func (s *service) watchRoutes() {
	a := s.a
	own := func(c *ctx) (Row, error) {
		r, err := a.DB.One("SELECT * FROM watches WHERE id=? AND workspace_id=? AND user_id=?", c.ID("id"), c.WSID(), c.UID())
		if err == nil && r == nil {
			err = platform.ErrNotFound
		}
		return r, err
	}
	read := func(c *ctx) (Row, error) {
		r := Row{"question": c.F("question"), "folder": c.F("folder"), "every": c.F("every"), "weekday": num(c, "weekday"), "at": c.F("at"), "mail": c.F("mail") != ""}
		if q := r.S("question"); q == "" || len(q) > 1000 {
			return nil, platform.UserError("Write a question of up to 1,000 characters.")
		}
		if len(s.terms(c.WSID(), r.S("question"), false)) == 0 {
			return nil, platform.UserError("Use at least one word that can appear in your notes.")
		}
		if err := notes.CheckFolder(r.S("folder")); err != nil {
			return nil, platform.UserError("Choose one of your folders.")
		}
		if e := r.S("every"); e != "day" && e != "week" && e != "month" {
			return nil, platform.UserError("Choose how often to ask.")
		}
		if _, err := time.Parse("15:04", r.S("at")); err != nil || r.I("weekday") < 0 || r.I("weekday") > 6 {
			return nil, platform.UserError("Choose a time such as 08:00.")
		}
		r["next_at"] = next(r.S("every"), r.I("weekday"), r.S("at"), time.Now().In(s.zone(c.UID()))).Unix()
		return r, nil
	}
	a.Member("GET /app/watches", "viewer", func(c *ctx) error {
		w := me(c)
		rs, err := a.DB.All("SELECT q.*,(SELECT COUNT(*) FROM findings f WHERE f.watch_id=q.id) AS found FROM watches q WHERE q.workspace_id=? AND q.user_id=? ORDER BY q.id DESC", w.ws, w.uid)
		if err != nil {
			return err
		}
		fs, err := s.folders(w)
		if err != nil {
			return err
		}
		return c.Render("watches", Row{"Title": "Standing questions", "Rows": rs, "Folders": fs, "Ask": c.F("question"), "Mail": a.Cfg.SMTPHost != "", "Zone": s.zone(w.uid).String()})
	})
	a.Member("POST /app/watches", "viewer", func(c *ctx) error {
		r, err := read(c)
		if err != nil {
			return err
		}
		if a.DB.Int("SELECT COUNT(*) FROM watches WHERE workspace_id=? AND user_id=?", c.WSID(), c.UID()) >= 50 {
			return platform.UserError("You can keep up to 50 standing questions.")
		}
		r["workspace_id"], r["user_id"], r["created_at"] = c.WSID(), c.UID(), platform.Now()
		id, err := a.DB.Insert("watches", r)
		if err != nil {
			return err
		}
		return c.Go(fmt.Sprintf("/app/watches/%d", id), "Saved. Run it now to see what your notes say today.")
	})
	a.Member("GET /app/watches/{id}", "viewer", func(c *ctx) error {
		q, err := own(c)
		if err != nil {
			return err
		}
		fs, err := a.DB.All("SELECT * FROM findings WHERE watch_id=? ORDER BY id DESC LIMIT 60", q.I("id"))
		if err != nil {
			return err
		}
		pick := fs
		if n := num(c, "finding"); n > 0 {
			pick = nil
			for _, f := range fs {
				if f.I("id") == n {
					pick = []Row{f}
				}
			}
			if pick == nil {
				return platform.ErrNotFound
			}
		}
		d := Row{"Title": "Standing question", "Q": q, "All": fs, "Zone": s.zone(c.UID()).String(), "Next": time.Unix(q.I("next_at"), 0).In(s.zone(c.UID())).Format("Monday, 2 January, 15:04")}
		if len(pick) > 0 {
			d["F"], d["Html"] = pick[0], s.block(me(c), pick[0])
		}
		if d["Folders"], err = s.folders(me(c)); err != nil {
			return err
		}
		return c.Render("watch", d)
	})
	a.Member("POST /app/watches/{id}", "viewer", func(c *ctx) error {
		q, err := own(c)
		if err != nil {
			return err
		}
		to := "/app/watches/" + q.S("id")
		switch c.F("do") {
		case "delete":
			if _, err := a.DB.Run("DELETE FROM watches WHERE id=?", q.I("id")); err != nil {
				return err
			}
			return c.Go("/app/watches", "Deleted.")
		case "pause":
			if _, err := a.DB.Run("UPDATE watches SET paused=1-paused,next_at=? WHERE id=?", next(q.S("every"), q.I("weekday"), q.S("at"), time.Now().In(s.zone(c.UID()))).Unix(), q.I("id")); err != nil {
				return err
			}
			return c.Go(to, "")
		case "run":
			if !a.Allow(fmt.Sprintf("watch:%d", c.UID()), 20, time.Hour) {
				return platform.UserError("You can run questions by hand 20 times an hour.")
			}
			n, err := s.watch(c.R.Context(), q)
			if err != nil {
				return err
			}
			if n == 0 {
				return c.Go(to, "Nothing new since last time.")
			}
			return c.Go(to, plural(int64(n), "new passage.", "new passages."))
		}
		r, err := read(c)
		if err != nil {
			return err
		}
		if _, err := a.DB.Exec("UPDATE watches SET question=?,folder=?,every=?,weekday=?,at=?,mail=?,next_at=? WHERE id=?", r["question"], r["folder"], r["every"], r["weekday"], r["at"], r["mail"], r["next_at"], q.I("id")); err != nil {
			return err
		}
		return c.Go(to, "Saved.")
	})
}
