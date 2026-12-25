package syncer

import (
	"context"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/imranbru99/khoj-alternative-source-code/internal/app"
	"github.com/imranbru99/khoj-alternative-source-code/internal/notes"
	"github.com/imranbru99/khoj-alternative-source-code/internal/platform"
	"github.com/imranbru99/khoj-alternative-source-code/web"
)

type bench struct {
	t   *testing.T
	a   *platform.App
	url string
	ws  int64
	uid int64
	n   int
	mid atomic.Pointer[func(http.ResponseWriter, *http.Request) bool] // may answer instead of the server
}

type device struct {
	*Syncer
	b   *bench
	dir string
}

func setup(t *testing.T) *bench {
	t.Helper()
	a, err := platform.New(platform.Config{DataDir: t.TempDir(), BaseURL: "http://localhost"}, app.Brand, web.FS)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Setup(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	b := &bench{t: t, a: a}
	h := a.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mid := b.mid.Load(); mid != nil && *mid != nil && (*mid)(w, r) {
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { srv.Close(); _ = a.DB.Close() })
	b.url = srv.URL
	a.Starter = nil
	if b.uid, err = a.CreateUser("Ann", "ann@x.test", "long-password-1", "user"); err != nil {
		t.Fatal(err)
	}
	if b.ws, err = a.CreateWorkspace("W", b.uid); err != nil {
		t.Fatal(err)
	}
	if _, err := a.DB.Run("UPDATE workspaces SET plan='archive',plan_until=? WHERE id=?", time.Now().Unix()+1e6, b.ws); err != nil {
		t.Fatal(err)
	}
	return b
}

func (b *bench) device(scope, folder string) *device {
	b.t.Helper()
	b.n++
	key := "dk_" + platform.Token(24)
	if _, err := b.a.DB.Insert("devices", platform.Row{"workspace_id": b.ws, "user_id": b.uid, "name": fmt.Sprintf("dev%d", b.n), "prefix": "x", "hash": platform.Hash(key), "scope": scope, "folder": folder, "created_at": 1}); err != nil {
		b.t.Fatal(err)
	}
	c, err := NewClient(b.url, key, false)
	if err != nil {
		b.t.Fatal(err)
	}
	c.Pause = time.Millisecond
	d := &device{b: b, dir: b.t.TempDir()}
	if d.Syncer, err = Open(d.dir, c); err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { _ = d.Close() })
	return d
}

func (d *device) write(p, body string) {
	d.b.t.Helper()
	f := filepath.Join(d.dir, filepath.FromSlash(p))
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		d.b.t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
		d.b.t.Fatal(err)
	}
}

func (d *device) read(p string) string {
	b, err := os.ReadFile(filepath.Join(d.dir, filepath.FromSlash(p)))
	if err != nil {
		return "-"
	}
	return string(b)
}

func (d *device) rm(p string) {
	d.b.t.Helper()
	if err := os.Remove(filepath.Join(d.dir, filepath.FromSlash(p))); err != nil {
		d.b.t.Fatal(err)
	}
}

func (d *device) sync() Report {
	d.b.t.Helper()
	r, err := d.Run(context.Background())
	if err != nil {
		d.b.t.Fatal(err)
	}
	return r
}

// files returns all visible files as path=text.
func (d *device) files() map[string]string {
	out := map[string]string{}
	_ = filepath.WalkDir(d.dir, func(p string, e fs.DirEntry, err error) error {
		if e.IsDir() && strings.HasPrefix(e.Name(), ".") {
			return filepath.SkipDir
		}
		if !e.IsDir() {
			r, _ := filepath.Rel(d.dir, p)
			out[filepath.ToSlash(r)] = d.read(r)
		}
		return nil
	})
	return out
}

func (b *bench) live() map[string]string {
	out := map[string]string{}
	rs, err := b.a.DB.All("SELECT path,body FROM notes WHERE user_id=? AND deleted_at=0", b.uid)
	if err != nil {
		b.t.Fatal(err)
	}
	for _, r := range rs {
		out[r.S("path")] = r.S("body")
	}
	return out
}

func same(t *testing.T, a, b map[string]string) {
	t.Helper()
	if fmt.Sprint(a) != fmt.Sprint(b) {
		t.Fatalf("not in step\n%v\n%v", a, b)
	}
}

func conflictOf(m map[string]string) (string, string) {
	for p, v := range m {
		if strings.Contains(p, "(conflict") {
			return p, v
		}
	}
	return "", ""
}

func TestBasics(t *testing.T) {
	b := setup(t)
	d, e := b.device("sync", ""), b.device("sync", "")
	d.write("a.md", "one\r\n")
	d.write("Sub/ü.org", "* two")
	d.write("pic.png", "x")
	d.write(".hidden/z.md", "no")
	if r := d.sync(); r.Up != 2 || len(r.Problems) != 0 {
		t.Fatalf("%+v", r)
	}
	if r := e.sync(); r.Down != 2 {
		t.Fatalf("%+v", r)
	}
	if e.read("a.md") != "one\r\n" || e.read("Sub/ü.org") != "* two" {
		t.Fatal(e.files())
	}
	if r := e.sync(); r.Changed() {
		t.Fatalf("a second run must do nothing: %+v", r)
	}
	// change, delete, rename
	e.write("a.md", "one more")
	e.sync()
	d.sync()
	if d.read("a.md") != "one more" {
		t.Fatal(d.files())
	}
	id := b.a.DB.Int("SELECT id FROM notes WHERE path='a.md'")
	d.rm("a.md")
	d.write("New/b.md", "one more")
	if r := d.sync(); r.Moved != 1 || r.Up != 0 || r.DeletedThere != 0 {
		t.Fatalf("%+v", r)
	}
	if b.a.DB.Int("SELECT id FROM notes WHERE path='New/b.md'") != id {
		t.Fatal("the renamed note lost its history")
	}
	e.sync()
	if e.read("a.md") != "-" || e.read("New/b.md") != "one more" {
		t.Fatal(e.files())
	}
	d.rm("Sub/ü.org")
	d.sync()
	if r := e.sync(); r.DeletedHere != 1 || e.read("Sub/ü.org") != "-" {
		t.Fatalf("%+v %v", r, e.files())
	}
	if b.a.DB.Int("SELECT COUNT(*) FROM notes WHERE deleted_at>0 AND body='* two'") != 1 {
		t.Fatal("not in the trash of the server")
	}
}

func TestConflicts(t *testing.T) {
	b := setup(t)
	d, e := b.device("sync", ""), b.device("sync", "")
	d.write("n.md", "base")
	d.sync()
	e.sync()
	// both change
	d.write("n.md", "from d")
	e.write("n.md", "from e")
	d.sync()
	if r := e.sync(); r.Conflicts != 1 {
		t.Fatalf("%+v", r)
	}
	d.sync()
	same(t, d.files(), e.files())
	same(t, d.files(), b.live())
	if _, v := conflictOf(d.files()); d.read("n.md") != "from d" || v != "from e" || len(d.files()) != 2 {
		t.Fatal(d.files())
	}
	if b.a.DB.Int("SELECT COUNT(*) FROM notes k JOIN notes n ON n.id=k.conflict_of WHERE n.path='n.md'") != 1 {
		t.Fatal("the copy is not marked")
	}
	// the same change on both sides is no conflict
	d.write("n.md", "equal")
	e.write("n.md", "equal")
	d.sync()
	if r := e.sync(); r.Conflicts != 0 || r.Changed() {
		t.Fatalf("%+v", r)
	}
	// deleted here, changed there: the text wins
	d.rm("n.md")
	e.write("n.md", "alive")
	e.sync()
	d.sync()
	if d.read("n.md") != "alive" {
		t.Fatal(d.files())
	}
	// changed here, deleted there: the text wins as well
	d.write("n.md", "still alive")
	e.rm("n.md")
	e.sync()
	d.sync()
	e.sync()
	if e.read("n.md") != "still alive" {
		t.Fatal(e.files())
	}
	// two new files with one name
	d.write("x.md", "x1")
	e.write("x.md", "x2")
	d.sync()
	e.sync()
	d.sync()
	same(t, d.files(), e.files())
	if len(d.files()) != 4 {
		t.Fatal(d.files())
	}
	// deleted on both sides
	d.rm("x.md")
	e.rm("x.md")
	d.sync()
	if r := e.sync(); r.Conflicts != 0 || e.read("x.md") != "-" {
		t.Fatalf("%+v", r)
	}
	// deleted, and a new one with the same name on the other side
	d.rm("n.md")
	d.sync()
	d.write("n.md", "newborn")
	d.sync()
	e.write("n.md", "older friend")
	if r := e.sync(); r.Conflicts != 1 || e.read("n.md") != "newborn" {
		t.Fatalf("%+v %v", r, e.files())
	}
}

// Editors that save in the middle of a run must never lose their text.
func TestRaces(t *testing.T) {
	for _, at := range []string{"download", "aside", "replace", "conflict"} {
		for _, how := range []string{"write", "exchange"} {
			b := setup(t)
			d, e := b.device("sync", ""), b.device("sync", "")
			d.write("n.md", "base")
			d.sync()
			e.sync()
			d.write("n.md", "from the server")
			d.sync()
			if at == "conflict" {
				e.write("n.md", "first local")
			}
			done := false
			e.hook = func(w string) {
				if w != at || done {
					return
				}
				done = true
				if how == "write" {
					e.write("n.md", "typed meanwhile")
				} else { // many editors write a new file and rename it
					e.write("tmp~", "typed meanwhile")
					_ = os.Rename(filepath.Join(e.dir, "tmp~"), filepath.Join(e.dir, "n.md"))
				}
			}
			e.sync()
			e.sync()
			d.sync()
			if !done {
				t.Fatal("the hook did not run", at)
			}
			same(t, d.files(), e.files())
			all := fmt.Sprint(e.files())
			for _, want := range []string{"typed meanwhile", "from the server"} {
				if !strings.Contains(all, want) {
					t.Errorf("%s, %s: %q is lost: %v", at, how, want, all)
				}
			}
			if at == "conflict" && !strings.Contains(all, "first local") {
				t.Errorf("%s: first text lost: %v", how, all)
			}
		}
	}
}

func TestGuards(t *testing.T) {
	b := setup(t)
	d, e := b.device("sync", ""), b.device("sync", "")
	for i := range 12 {
		d.write(fmt.Sprintf("F/%d.md", i), fmt.Sprint("text ", i))
	}
	d.sync()
	e.sync()
	// an emptied folder does not empty the server
	for i := range 12 {
		d.rm(fmt.Sprintf("F/%d.md", i))
	}
	if r := d.sync(); r.Held != 12 || r.DeletedThere != 0 || len(b.live()) != 12 {
		t.Fatalf("%+v", r)
	}
	// an emptied server does not empty the folder
	if _, err := b.a.DB.Exec("UPDATE notes SET deleted_at=1"); err != nil {
		t.Fatal(err)
	}
	if r := e.sync(); r.Held != 12 || len(e.files()) != 12 {
		t.Fatalf("%+v", r)
	}
	e.AllowDeletes = true
	if r := e.sync(); r.DeletedHere != 12 || len(e.files()) != 0 {
		t.Fatalf("%+v", r)
	}
	n := 0
	_ = filepath.WalkDir(filepath.Join(e.dir, Dir, "trash"), func(p string, x fs.DirEntry, err error) error {
		if err == nil && !x.IsDir() {
			n++
		}
		return nil
	})
	if n != 12 {
		t.Fatal("the local trash holds", n)
	}
	// renaming a whole folder on the other side is not a mass deletion
	b2 := setup(t)
	d, e = b2.device("sync", ""), b2.device("sync", "")
	for i := range 12 {
		d.write(fmt.Sprintf("F/%d.md", i), fmt.Sprint("text ", i))
	}
	d.sync()
	e.sync()
	if err := os.Rename(filepath.Join(d.dir, "F"), filepath.Join(d.dir, "G")); err != nil {
		t.Fatal(err)
	}
	if r := d.sync(); r.Moved != 12 || r.Held != 0 {
		t.Fatalf("%+v", r)
	}
	if r := e.sync(); r.Held != 0 || r.DeletedHere != 12 {
		t.Fatalf("%+v", r)
	}
	same(t, d.files(), e.files())
}

func TestHostileServer(t *testing.T) {
	outside := t.TempDir()
	list, body := "", ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/me"):
			fmt.Fprint(w, `{"account":"1-1","write":true,"device":"../../x"}`)
		case strings.HasSuffix(r.URL.Path, "/notes"):
			fmt.Fprint(w, list)
		default:
			fmt.Fprint(w, body)
		}
	}))
	defer srv.Close()
	dir := filepath.Join(outside, "notes")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	c, _ := NewClient(srv.URL, "dk_x", false)
	c.Pause = time.Millisecond
	s, err := Open(dir, c)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, p := range []string{"../evil.md", "/etc/evil.md", "a/../../evil.md", `..\\evil.md`, ".postil/config.md", ".bashrc", "C:/evil.md", "x/.git/a.md", "a\\u0000.md", "evil.sh"} {
		list = `{"notes":[{"path":"` + p + `","rev":1,"hash":"` + notes.Hash("evil") + `"}]}`
		body = `{"path":"` + p + `","rev":1,"hash":"` + notes.Hash("evil") + `","body":"evil"}`
		r, err := s.Run(context.Background())
		if err != nil || r.Down != 0 || len(r.Problems) != 1 {
			t.Errorf("%s: %+v %v", p, r, err)
		}
	}
	// a good path in the list, another one in the answer
	list = `{"notes":[{"path":"ok.md","rev":1,"hash":"` + notes.Hash("evil") + `"}]}`
	body = `{"path":"../evil.md","rev":1,"hash":"` + notes.Hash("evil") + `","body":"evil"}`
	if r, _ := s.Run(context.Background()); r.Down != 0 {
		t.Error("wrong path taken")
	}
	body = `{"path":"ok.md","rev":1,"hash":"` + notes.Hash("evil") + `","body":"other"}`
	if r, _ := s.Run(context.Background()); r.Down != 0 {
		t.Error("damaged text taken")
	}
	// a link that leads out of the folder
	if err := os.Symlink(outside, filepath.Join(dir, "out")); err != nil {
		t.Skip("no symbolic links here")
	}
	list = `{"notes":[{"path":"out/evil.md","rev":1,"hash":"` + notes.Hash("evil") + `"}]}`
	body = `{"path":"out/evil.md","rev":1,"hash":"` + notes.Hash("evil") + `","body":"evil"}`
	if r, _ := s.Run(context.Background()); r.Down != 0 {
		t.Error("wrote through a link")
	}
	es, _ := os.ReadDir(outside)
	if len(es) != 1 {
		t.Error("files outside the folder:", es)
	}
}

func TestLocalSpecials(t *testing.T) {
	b := setup(t)
	d := b.device("sync", "")
	d.write("ok.md", "ok")
	d.write("bad\\name.md", "x")
	d.write("big.md", strings.Repeat("a", notes.MaxSize+1))
	d.write("bin.md", "a\x00b")
	d.write("latin.md", "caf\xe9")
	r := d.sync()
	if r.Up != 1 || len(r.Problems) != 4 {
		t.Fatalf("%+v", r)
	}
	// a synced note that becomes unreadable is not deleted on the server
	d.write("ok.md", "a\x00b")
	if r := d.sync(); r.DeletedThere != 0 || len(b.live()) != 1 {
		t.Fatalf("%+v", r)
	}
	d.write("ok.md", "ok")
	// a folder without permission stops the run
	if os.Getuid() != 0 {
		d.write("Shut/s.md", "s")
		d.sync()
		if err := os.Chmod(filepath.Join(d.dir, "Shut"), 0); err != nil {
			t.Fatal(err)
		}
		_, err := d.Run(context.Background())
		_ = os.Chmod(filepath.Join(d.dir, "Shut"), 0o755)
		if err == nil || len(b.live()) != 2 {
			t.Fatal("unreadable folder counted as deleted", err)
		}
	}
	// a note replaced by a link to somewhere else is neither read nor deleted
	secret := filepath.Join(t.TempDir(), "secret.md")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	d.rm("ok.md")
	if err := os.Symlink(secret, filepath.Join(d.dir, "ok.md")); err != nil {
		t.Skip("no symbolic links here")
	}
	d.sync()
	if v := b.live()["ok.md"]; v != "ok" {
		t.Fatal("link followed or deleted:", v)
	}
	// names that differ in case only
	d.write("Case.md", "1")
	d.write("case.md", "2")
	if len(d.files()) > 0 && d.read("Case.md") == "1" {
		if r := d.sync(); len(r.Problems) == 0 {
			t.Fatal("no word about the two names")
		}
	}
}

func TestCaseRename(t *testing.T) {
	b := setup(t)
	d, e := b.device("sync", ""), b.device("sync", "")
	d.write("note.md", "text")
	d.sync()
	e.sync()
	if err := os.Rename(filepath.Join(d.dir, "note.md"), filepath.Join(d.dir, "Note.md")); err != nil {
		t.Fatal(err)
	}
	if r := d.sync(); r.Moved != 1 || r.Changed() && r.Up+r.DeletedThere > 0 {
		t.Fatalf("%+v", r)
	}
	e.sync()
	same(t, d.files(), e.files())
	same(t, d.files(), b.live())
}

func TestScopes(t *testing.T) {
	b := setup(t)
	d := b.device("sync", "")
	d.write("Work/a.md", "a")
	d.write("Home/b.md", "b")
	d.sync()
	w := b.device("sync", "Work")
	w.write("Home/c.md", "stays here")
	w.write("Work/d.md", "d")
	w.sync()
	if w.read("Work/a.md") != "a" || w.read("Home/b.md") != "-" || b.live()["Home/c.md"] != "" || b.live()["Work/d.md"] != "d" {
		t.Fatal(w.files(), b.live())
	}
	ro := b.device("read", "")
	ro.sync()
	ro.write("Work/a.md", "mine")
	ro.rm("Home/b.md")
	ro.write("own.md", "own")
	r := ro.sync()
	if len(r.Problems) != 2 || b.live()["Work/a.md"] != "a" || len(b.live()) != 3 {
		t.Fatalf("%+v", r)
	}
	d.write("Work/a.md", "a2")
	d.sync()
	ro.sync()
	if _, v := conflictOf(ro.files()); ro.read("Work/a.md") != "a2" || v != "mine" || ro.read("own.md") != "own" {
		t.Fatal(ro.files())
	}
	if _, err := b.device("capture", "").Run(context.Background()); err == nil {
		t.Fatal("a capture key can read")
	}
	if _, err := b.a.DB.Exec("DELETE FROM members WHERE user_id=?", b.uid); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Run(context.Background()); err == nil {
		t.Fatal("a removed member can sync")
	}
	if len(d.files()) != 3 {
		t.Fatal(d.files())
	}
}

// A broken connection at any request must neither lose nor double a text.
func TestBrokenConnection(t *testing.T) {
	for cut := 1; cut <= 14; cut++ {
		for _, after := range []bool{false, true} { // lose the request, or only the answer to it
			b := setup(t)
			d, e := b.device("sync", ""), b.device("sync", "")
			for _, p := range []string{"a", "b", "c", "x"} {
				d.write(p+".md", p)
			}
			d.sync()
			e.sync()
			d.write("a.md", "a from d")
			d.write("new.md", "new")
			d.rm("b.md")
			d.sync()
			e.write("a.md", "a from e")
			e.write("c.md", "c from e")
			e.write("e.md", "e")
			e.rm("x.md")
			n, h := 0, b.a.Handler()
			hook := func(w http.ResponseWriter, r *http.Request) bool {
				if n++; n < cut {
					return false
				}
				if after {
					h.ServeHTTP(httptest.NewRecorder(), r)
				}
				panic(http.ErrAbortHandler)
			}
			b.mid.Store(&hook)
			_, _ = e.Run(context.Background())
			b.mid.Store(nil)
			e.sync()
			d.sync()
			e.sync()
			same(t, d.files(), e.files())
			same(t, d.files(), b.live())
			f := d.files()
			_, k := conflictOf(f)
			if f["a.md"] != "a from d" || k != "a from e" || f["c.md"] != "c from e" || f["e.md"] != "e" || f["new.md"] != "new" || len(f) != 5 && !(len(f) == 6 && cut > 3) || f["b.md"] != "" || f["x.md"] != "" {
				t.Fatalf("cut %d after %v: %v", cut, after, f)
			}
		}
	}
}

func TestStateLost(t *testing.T) {
	b := setup(t)
	d := b.device("sync", "")
	d.write("a.md", "a")
	d.write("b.md", "b")
	d.sync()
	if err := os.WriteFile(filepath.Join(d.dir, Dir, "state.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	d.write("b.md", "b2")
	d.sync()
	if _, v := conflictOf(d.files()); d.read("a.md") != "a" || d.read("b.md") != "b" || v != "b2" || len(d.files()) != 3 {
		t.Fatal(d.files())
	}
	// another account may not take over the folder
	u, _ := b.a.CreateUser("Bob", "bob@x.test", "long-password-1", "user")
	if err := b.a.AddMember(b.ws, u, "viewer"); err != nil {
		t.Fatal(err)
	}
	b.uid = u
	o := b.device("sync", "")
	o.Syncer.root = d.root
	if _, err := o.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "another account") {
		t.Fatal(err)
	}
}

func TestDryRun(t *testing.T) {
	b := setup(t)
	d, e := b.device("sync", ""), b.device("sync", "")
	d.write("a.md", "a")
	d.write("b.md", "b")
	d.sync()
	e.sync()
	d.write("a.md", "a2")
	d.sync()
	e.write("a.md", "a3")
	e.rm("b.md")
	e.write("c.md", "c")
	before, live := e.files(), b.live()
	e.DryRun = true
	if r := e.sync(); r.Conflicts != 1 || r.Up != 1 || r.DeletedThere != 1 {
		t.Fatalf("%+v", r)
	}
	same(t, before, e.files())
	same(t, live, b.live())
}

func TestAddress(t *testing.T) {
	for u, ok := range map[string]bool{"https://a.b": true, "http://localhost:8080/": true, "http://127.0.0.1:1": true, "http://[::1]:1": true, "http://a.b": false, "http://localhost.evil.com": false, "ftp://a": false, "https://u:p@a.b": false, "a.b": false} {
		if _, err := NewClient(u, "dk_1", false); (err == nil) != ok {
			t.Error(u, err)
		}
	}
	if _, err := NewClient("https://a.b", "sk_1", false); err == nil {
		t.Error("workspace key accepted")
	}
	if Clean("a\x1b[31mb\u202e") != "a[31mb" {
		t.Error("terminal codes")
	}
}

// Random work on three devices and in the browser. Texts only grow here, so every word that was ever
// written has to be in a living note at the end, and all sides have to be equal.
func TestRandomGrowing(t *testing.T) {
	for seed := range uint64(15) {
		b := setup(t)
		rnd := rand.New(rand.NewPCG(seed, 7))
		ds := []*device{b.device("sync", ""), b.device("sync", ""), b.device("sync", "")}
		names := []string{"a.md", "b.md", "D/c.md", "D/d.org"}
		words := []string{}
		for step := range 90 {
			d := ds[rnd.IntN(3)]
			switch rnd.IntN(5) {
			case 0, 1:
				p := names[rnd.IntN(len(names))]
				old := d.read(p)
				if old == "-" {
					old = ""
				}
				w := fmt.Sprintf("w%d.", step)
				words = append(words, w)
				d.write(p, old+w+"\n")
			case 2, 3:
				d.sync()
			case 4: // an editor saves in the middle of a run
				p := names[rnd.IntN(len(names))]
				w := fmt.Sprintf("r%d.", step)
				at, hit := []string{"download", "aside", "replace", "conflict"}[rnd.IntN(4)], false
				d.hook = func(x string) {
					if x != at || hit {
						return
					}
					hit = true
					old := d.read(p)
					if old == "-" {
						old = ""
					}
					words = append(words, w)
					d.write(p, old+w+"\n")
				}
				d.sync()
				d.hook = func(string) {}
			}
		}
		settle(ds)
		all := ""
		for _, v := range b.live() {
			all += v
		}
		for _, d := range ds {
			same(t, d.files(), b.live())
		}
		for _, w := range words {
			if !strings.Contains(all, w) {
				t.Fatalf("seed %d: %s is lost", seed, w)
			}
		}
	}
}

func settle(ds []*device) {
	for range 3 {
		for _, d := range ds {
			d.sync()
		}
	}
}

// The same with deletions and renames. Now a text may leave the living notes, but it has to be kept in
// the history or a trash.
func TestRandomAll(t *testing.T) {
	for seed := range uint64(15) {
		b := setup(t)
		rnd := rand.New(rand.NewPCG(seed, 9))
		ds := []*device{b.device("sync", ""), b.device("sync", ""), b.device("sync", "")}
		texts, fresh := []string{}, map[*device]map[string]bool{}
		for step := range 100 {
			d := ds[rnd.IntN(3)]
			have := []string{}
			for p := range d.files() {
				have = append(have, p)
			}
			slices.Sort(have)
			switch k := rnd.IntN(8); {
			case k < 3 || len(have) == 0:
				p := fmt.Sprintf("%c.md", 'a'+rnd.IntN(6))
				if len(have) > 0 && rnd.IntN(2) == 0 {
					p = have[rnd.IntN(len(have))]
				}
				v := fmt.Sprintf("text %d", step)
				if old := d.read(p); fresh[d][old] { // its author wrote over it before any run saw it
					texts = slices.DeleteFunc(texts, func(x string) bool { return x == old })
				}
				texts = append(texts, v)
				if fresh[d] == nil {
					fresh[d] = map[string]bool{}
				}
				fresh[d][v] = true
				d.write(p, v)
			case k == 3:
				p := have[rnd.IntN(len(have))]
				d.sync()
				fresh[d] = nil
				if d.read(p) != "-" {
					d.rm(p)
				}
			case k == 4:
				d.sync()
				fresh[d] = nil
				p := have[rnd.IntN(len(have))]
				to := fmt.Sprintf("M%d/%c.md", rnd.IntN(2), 'a'+rnd.IntN(6))
				if d.read(p) != "-" && d.read(to) == "-" {
					d.write(to, d.read(p))
					d.rm(p)
				}
			default:
				d.sync()
				fresh[d] = nil
			}
		}
		settle(ds)
		for _, d := range ds {
			same(t, d.files(), b.live())
		}
		all := ""
		rs, _ := b.a.DB.All("SELECT body FROM versions")
		for _, r := range rs {
			all += r.S("body") + ";"
		}
		for _, v := range texts {
			if !strings.Contains(all, v+";") {
				t.Fatalf("seed %d: %q never reached the server", seed, v)
			}
		}
	}
}
