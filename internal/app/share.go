package app

import (
	"net/http"

	"github.com/imranbru99/khoj-alternative-source-code/internal/notes"
	"github.com/imranbru99/khoj-alternative-source-code/internal/platform"
)

// A shared note shows its own text only. Links to other notes become plain words, so that no private title or address leaks.
const sharedSQL = "FROM notes n JOIN users u ON u.id=n.user_id AND u.status='active' JOIN members m ON m.user_id=n.user_id AND m.workspace_id=n.workspace_id JOIN workspaces w ON w.id=n.workspace_id AND w.status='active' WHERE n.deleted_at=0 "

func (s *service) shareRoutes() {
	a := s.a
	a.Member("POST /app/notes/{id}/access", "viewer", func(c *ctx) error {
		n, err := s.note(me(c), c.ID("id"))
		if err != nil {
			return err
		}
		to, access, link := at(n.I("id")), c.F("access"), ""
		msg := map[string]string{"private": "Only you can read this note now.", "team": "Everyone in the workspace can read this note.", "link": "Anyone with the link can read this note."}[access]
		switch access {
		case "private", "team":
		case "link":
			if !c.Can("editor") {
				return platform.UserError("Your role does not allow public links. Ask an owner or manager, or share with the workspace.")
			}
			if link = n.S("link"); link == "" {
				link = platform.Token(16)
			}
		default:
			return platform.UserError("Choose who can read this note.")
		}
		if _, err := a.DB.Run("UPDATE notes SET access=?,link=? WHERE id=?", access, link, n.I("id")); err != nil {
			return err
		}
		if access != "private" {
			c.Audit("note.share", access+": "+n.S("title"))
		}
		return c.Go(to, msg)
	})
	a.Member("GET /app/shared", "viewer", func(c *ctx) error {
		rs, err := a.DB.All("SELECT n.id,n.title,n.access,n.link,n.updated_at,n.user_id,u.name AS person "+sharedSQL+"AND n.workspace_id=? AND n.access<>'private' ORDER BY n.updated_at DESC LIMIT 300", c.WSID())
		if err != nil {
			return err
		}
		return c.Render("shared", Row{"Title": "Shared", "Rows": rs, "Me": c.UID(), "Base": a.Cfg.BaseURL})
	})
	a.Member("GET /app/shared/{id}", "viewer", func(c *ctx) error {
		n, err := a.DB.One("SELECT n.*,u.name AS person "+sharedSQL+"AND n.id=? AND n.workspace_id=? AND n.access<>'private'", c.ID("id"), c.WSID())
		if err != nil {
			return err
		}
		if n == nil {
			return platform.ErrNotFound
		}
		return c.Render("sharednote", Row{"Title": n.S("title"), "N": n, "Html": notes.HTML(n.S("path"), n.S("body"), notes.View{}), "Mine": n.I("user_id") == c.UID(), "Base": a.Cfg.BaseURL})
	})
	a.Member("POST /app/shared/{id}/withdraw", "viewer", func(c *ctx) error {
		n, err := a.DB.One("SELECT * FROM notes WHERE id=? AND workspace_id=? AND access<>'private' AND deleted_at=0", c.ID("id"), c.WSID())
		if err != nil {
			return err
		}
		if n == nil {
			return platform.ErrNotFound
		}
		if n.I("user_id") != c.UID() && !c.Can("manager") {
			return platform.ErrForbidden
		}
		if _, err := a.DB.Run("UPDATE notes SET access='private',link='' WHERE id=?", n.I("id")); err != nil {
			return err
		}
		c.Audit("note.withdraw", n.S("title"))
		if n.I("user_id") != c.UID() {
			a.Notify(n.I("user_id"), "A manager made your note private again", at(n.I("id")))
		}
		return c.Go("/app/shared", "The note is private again.")
	})
	a.Public("GET /n/{link}", func(c *ctx) error {
		n, err := a.DB.One("SELECT n.title,n.path,n.body,n.updated_at "+sharedSQL+"AND n.link=? AND n.link<>'' AND n.access='link'", c.R.PathValue("link"))
		if err != nil {
			return err
		}
		if n == nil {
			return platform.ErrNotFound
		}
		c.W.Header().Set("X-Robots-Tag", "noindex")
		c.W.Header().Set("Referrer-Policy", "no-referrer")
		c.W.Header().Set("Cache-Control", "no-store")
		c.W.WriteHeader(http.StatusOK)
		return c.Render("public", Row{"Title": n.S("title"), "N": n, "Html": notes.HTML(n.S("path"), n.S("body"), notes.View{})})
	})
}
