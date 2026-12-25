package app

import (
	"context"
	"errors"
	"testing"

	"github.com/imranbru99/khoj-alternative-source-code/internal/platform"
	"github.com/imranbru99/khoj-alternative-source-code/web"
)

func setup(t *testing.T) (*service, who) {
	t.Helper()
	a, err := platform.New(platform.Config{DataDir: t.TempDir(), BaseURL: "http://localhost", AllowPrivateNet: true}, Brand, web.FS)
	if err != nil {
		t.Fatal(err)
	}
	if err := Setup(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.DB.Close() })
	u, err := a.CreateUser("Ann", "ann@x.test", "long-password-1", "user")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := a.CreateWorkspace("W", u)
	if err != nil {
		t.Fatal(err)
	}
	s := &service{a: a, busy: map[int64]bool{}}
	return s, who{ws, u}
}

func (s *service) must(t *testing.T, w who, p, body string) Row {
	t.Helper()
	n, _ := s.byPath(w, p)
	n, err := s.put(w, put{Path: p, Body: body, Base: n.I("rev"), Via: "test"})
	if err != nil {
		t.Fatal(p, err)
	}
	return n
}

func TestStore(t *testing.T) {
	s, w := setup(t)
	n := s.must(t, w, "A/one.md", "# One\n[[Two]]")
	reason := func(err error) string {
		var c *conflict
		if errors.As(err, &c) {
			return c.Reason
		}
		return "none"
	}
	if _, err := s.put(w, put{Path: "a/ONE.md", Body: "x"}); reason(err) != "exists" {
		t.Error(err)
	}
	if _, err := s.put(w, put{Path: "A/one.md", Body: "x", Base: 999}); reason(err) != "changed" {
		t.Error(err)
	}
	if _, err := s.put(w, put{Path: "new.md", Body: "x", Base: 5}); reason(err) != "missing" {
		t.Error(err)
	}
	if m, err := s.put(w, put{Path: "A/one.md", Body: "# One\n[[Two]]", Base: 999}); err != nil || m.I("rev") != n.I("rev") {
		t.Error("the same text must not be a conflict", err)
	}
	if err := s.remove(w, "A/one.md", n.I("rev")-1); reason(err) != "changed" {
		t.Error(err)
	}
	if err := s.remove(w, "A/one.md", n.I("rev")); err != nil {
		t.Error(err)
	}
	m := s.must(t, w, "A/one.md", "again")
	if m.I("rev") <= n.I("rev") {
		t.Error("a revision was used twice")
	}
	r, err := s.restore(w, n.I("id"))
	if err != nil || r.S("path") != "A/one (restored).md" || r.S("body") != "# One\n[[Two]]" {
		t.Error(r, err)
	}
	if _, err := s.note(who{w.ws, w.uid + 1}, r.I("id")); err != platform.ErrNotFound {
		t.Error("another person can read it")
	}
}

func TestMoveRelinks(t *testing.T) {
	s, w := setup(t)
	n := s.must(t, w, "Bread.md", "---\naliases: [Loaf]\n---\ntext")
	s.must(t, w, "x.md", "[[bread]] and [[Loaf]] and [m](Bread.md)")
	s.must(t, w, "d/y.org", "[[file:../Bread.md][b]] [[Bread]]")
	if _, k, err := s.move(w, "Bread.md", "Food/Rye loaf.md", n.I("rev"), "test", true); err != nil || k != 2 {
		t.Fatal(k, err)
	}
	x, _ := s.byPath(w, "x.md")
	if x.S("body") != "[[Rye loaf]] and [[Loaf]] and [m](Food/Rye%20loaf.md)" {
		t.Error(x.S("body"))
	}
	y, _ := s.byPath(w, "d/y.org")
	if y.S("body") != "[[file:../Food/Rye loaf.md][b]] [[Rye loaf]]" {
		t.Error("org:", y.S("body"))
	}
	b, _ := s.book(w)
	if b.find("rye loaf").ID != n.I("id") || b.find("bread").ID != 0 {
		t.Error("names")
	}
}

func TestFind(t *testing.T) {
	s, w := setup(t)
	s.must(t, w, "Levain.md", "# Levain\nFeed the starter every morning with rye flour.")
	s.must(t, w, "Garden.md", "# Garden\nTomatoes need sun and water every morning.")
	s.must(t, w, "Trip.md", "# Trip\nThe train to Porto leaves in the morning.")
	u2, _ := s.a.CreateUser("Bob", "bob@x.test", "long-password-1", "user")
	s.must(t, who{w.ws, u2}, "Secret.md", "Feed the starter, says Bob")
	get := func(q string, f filter) string {
		hs, _, err := s.find(context.Background(), w, q, f, 10, false)
		if err != nil {
			t.Fatal(err)
		}
		o := ""
		for _, h := range hs {
			o += h.Title + ";"
		}
		return o
	}
	for q, want := range map[string]string{"when do I feed the starter?": "Levain;", "feeding": "Levain;", "zebra": "", "sourdough": "", `"to Porto"`: "Trip;", `"Porto to"`: "", "* OR ) NEAR(": ""} {
		if got := get(q, filter{}); got != want {
			t.Errorf("%s: %s, want %s", q, got, want)
		}
	}
	if _, err := s.a.DB.Insert("vocabulary", Row{"workspace_id": w.ws, "word": "Sourdough", "same": "levain, starter", "created_at": 1}); err != nil {
		t.Fatal(err)
	}
	if got := get("sourdough", filter{}); got != "Levain;" {
		t.Error(got)
	}
	if got := get("sourdough", filter{Folder: "nowhere"}); got != "" {
		t.Error(got)
	}
}

func TestDiff(t *testing.T) {
	o := ""
	for _, r := range Diff("a\nb\nc", "a\nx\nc\nd") {
		o += r.S("kind")[:1] + r.S("text") + " "
	}
	if o != "sa cb ax sc ad " {
		t.Error(o)
	}
	if d := Diff("", "a"); len(d) != 1 || d[0].S("kind") != "add" {
		t.Error(d)
	}
}
