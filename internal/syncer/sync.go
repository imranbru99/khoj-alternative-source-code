package syncer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/imranbru99/khoj-alternative-source-code/internal/notes"
)

// Dir is the hidden folder with settings, state and trash.
const Dir = ".postil"

// Entry is what both sides agreed on at the last run.
type Entry struct {
	Path string `json:"path"`
	Rev  int64  `json:"rev"`
	Hash string `json:"hash"`
}

type state struct {
	Server  string           `json:"server"`
	Account string           `json:"account"`
	Notes   map[string]Entry `json:"notes"`
}

type local struct {
	path, hash string
	mod        time.Time
}

// Report counts what a run did.
type Report struct {
	Up, Down, Moved, DeletedHere, DeletedThere, Conflicts int
	Problems                                              []string
	Held                                                  int // deletions that wait for a confirmation
}

// Changed tells whether anything happened.
func (r Report) Changed() bool {
	return r.Up+r.Down+r.Moved+r.DeletedHere+r.DeletedThere+r.Conflicts > 0
}

// Syncer works on one folder.
type Syncer struct {
	C            *Client
	Log          func(string)
	DryRun       bool // only say what would be done
	AllowDeletes bool // do not stop at a large number of deletions
	Settle       time.Duration
	Now          func() time.Time

	root   *os.Root
	st     state
	me     Me
	seen   map[string]stamp
	passes int
	count  int
	hook   func(string) // tests use it to change files at the worst moment
}

type stamp struct {
	mod  time.Time
	size int64
	hash string
	at   time.Time
}

var (
	errBusy = errors.New("the file is being changed right now")
	errPlan = errors.New("dry run")
)

// noteError concerns one note only, so the others go on.
type noteError string

func (e noteError) Error() string { return string(e) }

// stampName makes names in the hidden folder unique, also on systems with a coarse clock.
func (s *Syncer) stampName() string {
	s.count++
	return fmt.Sprintf("%d-%d", s.Now().UnixNano(), s.count)
}

// Open prepares a folder.
func Open(dir string, c *Client) (*Syncer, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("the folder %s cannot be opened", dir)
	}
	return &Syncer{C: c, Log: func(string) {}, Now: time.Now, root: root, seen: map[string]stamp{}, hook: func(string) {}}, nil
}

// Close gives the folder free.
func (s *Syncer) Close() error { return s.root.Close() }

func (s *Syncer) say(f string, args ...any) { s.Log(Clean(fmt.Sprintf(f, args...))) }

func (s *Syncer) load() error {
	s.st = state{Notes: map[string]Entry{}}
	b, err := s.root.ReadFile(Dir + "/state.json")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if json.Unmarshal(b, &s.st) != nil || s.st.Notes == nil {
		// Without a state every difference becomes a conflict copy, so starting again is safe.
		s.say("The state file is damaged. Comparing everything again.")
		s.st = state{Notes: map[string]Entry{}}
	}
	return nil
}

func (s *Syncer) store() error {
	if s.DryRun {
		return nil
	}
	b, err := json.Marshal(s.st)
	if err != nil {
		return err
	}
	return s.WriteOwn("state.json", b)
}

// WriteOwn writes a file in the hidden folder in one step.
func (s *Syncer) WriteOwn(name string, b []byte) error {
	if err := s.root.MkdirAll(Dir, 0o700); err != nil {
		return err
	}
	tmp := Dir + "/" + name + ".tmp"
	f, err := s.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return s.root.Rename(tmp, Dir+"/"+name)
}

// ReadOwn reads a file of the hidden folder.
func (s *Syncer) ReadOwn(name string) ([]byte, error) { return s.root.ReadFile(Dir + "/" + name) }

// lock keeps a second run out of the folder. A lock that nobody renews is given up after two minutes.
func (s *Syncer) lock() (func(), error) {
	name := Dir + "/lock"
	if err := s.root.MkdirAll(Dir, 0o700); err != nil {
		return nil, err
	}
	for range 2 {
		f, err := s.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
			_ = f.Close()
			done := make(chan struct{})
			go func() {
				t := time.NewTicker(20 * time.Second)
				defer t.Stop()
				for {
					select {
					case <-done:
						return
					case <-t.C:
						_ = s.root.Chtimes(name, time.Now(), time.Now())
					}
				}
			}()
			return func() { close(done); _ = s.root.Remove(name) }, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
		if i, err := s.root.Stat(name); err == nil && time.Since(i.ModTime()) > 2*time.Minute {
			_ = s.root.Remove(name)
			continue
		}
		break
	}
	return nil, errors.New("another run is working on this folder")
}

// Run compares both sides and brings them in step. It repeats when something changed meanwhile.
func (s *Syncer) Run(x context.Context) (Report, error) {
	var rep Report
	if !s.DryRun {
		free, err := s.lock()
		if err != nil {
			return rep, err
		}
		defer free()
	}
	if s.me.Account == "" {
		m, err := s.C.Me(x)
		if err != nil {
			return rep, err
		}
		if m.Account == "" || notes.CheckFolder(m.Folder) != nil {
			return rep, errors.New("the server sent an answer that makes no sense. Is the address right?")
		}
		s.me = m
	}
	if err := s.load(); err != nil {
		return rep, err
	}
	if s.st.Account == "" {
		s.st.Server, s.st.Account = s.C.Base, s.me.Account
	}
	if s.st.Account != s.me.Account || s.st.Server != s.C.Base {
		return rep, fmt.Errorf("this folder belongs to another account or server. Remove %s/state.json to join them: nothing is deleted then, and different texts are kept twice", Dir)
	}
	for try := 0; ; try++ {
		again, err := s.pass(x, &rep)
		if e := s.store(); err == nil {
			err = e
		}
		if err != nil || !again || try == 4 || s.DryRun {
			if !s.DryRun {
				s.tidy()
			}
			return rep, err
		}
		rep.Problems, rep.Held = nil, 0
	}
}

func (s *Syncer) inside(p string) bool {
	return s.me.Folder == "" || strings.HasPrefix(notes.Key(p), notes.Key(s.me.Folder)+"/")
}

// scan reads the folder. Blocked paths exist but cannot be synced, so they must never count as deleted.
func (s *Syncer) scan(rep *Report) (map[string]local, func(string) bool, error) {
	out, blocked, prefixes := map[string]local{}, map[string]bool{}, []string{}
	s.passes++
	fresh := s.passes%60 == 1 // now and then all files are read again, whatever their time says
	seen := map[string]stamp{}
	problem := func(p, why string) { rep.Problems = append(rep.Problems, Clean(p+": "+why)) }
	err := fs.WalkDir(s.root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if p == "." {
			return err
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			prefixes = append(prefixes, notes.Key(p))
			return nil
		}
		if err != nil {
			// A folder that cannot be read must stop the run. Otherwise its notes would look deleted.
			return fmt.Errorf("%s cannot be read", p)
		}
		if d.IsDir() || !notes.IsNote(p) || !s.inside(p) {
			return nil
		}
		k := notes.Key(p)
		if !d.Type().IsRegular() {
			blocked[k] = true
			return nil
		}
		if err := notes.CheckPath(p); err != nil {
			blocked[k] = true
			problem(p, err.Error())
			return nil
		}
		if o, ok := out[k]; ok || blocked[k] {
			blocked[k] = true
			delete(out, k)
			problem(p, "differs from "+o.path+" only in upper and lower case")
			return nil
		}
		i, err := d.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) { // removed since the folder was read
				return nil
			}
			return fmt.Errorf("%s cannot be read", p)
		}
		if s.Settle > 0 && time.Since(i.ModTime()) < s.Settle && time.Since(i.ModTime()) >= 0 {
			blocked[k] = true // still being written, the next run takes it
			return nil
		}
		if i.Size() > notes.MaxSize {
			blocked[k] = true
			problem(p, "larger than 500 KB")
			return nil
		}
		o, ok := s.seen[p]
		if !ok || fresh || !o.mod.Equal(i.ModTime()) || o.size != i.Size() || o.at.Sub(o.mod) < 2*time.Second {
			at := time.Now()
			b, err := s.root.ReadFile(p)
			if err != nil {
				blocked[k] = true
				problem(p, "cannot be read")
				return nil
			}
			if err := notes.CheckBody(string(b)); err != nil {
				blocked[k] = true
				problem(p, err.Error())
				return nil
			}
			o = stamp{i.ModTime(), i.Size(), notes.Hash(string(b)), at}
		}
		seen[p] = o
		out[k] = local{p, o.hash, o.mod}
		return nil
	})
	s.seen = seen
	return out, func(k string) bool {
		return blocked[k] || slices.ContainsFunc(prefixes, func(x string) bool { return k == x || strings.HasPrefix(k, x+"/") })
	}, err
}

// pass runs once through all notes. It returns true when something moved under its feet.
func (s *Syncer) pass(x context.Context, rep *Report) (bool, error) {
	list, err := s.C.List(x)
	if err != nil {
		return false, err
	}
	ls, blocked, err := s.scan(rep)
	if err != nil {
		return false, err
	}
	base, rs, bad := s.st.Notes, map[string]Remote{}, map[string]bool{}
	for _, r := range list {
		// The server is not trusted with paths: nothing may be written outside the folder.
		if err := notes.CheckPath(r.Path); err != nil {
			rep.Problems = append(rep.Problems, Clean(fmt.Sprintf("%q from the server: %v", r.Path, err)))
			bad[notes.Key(r.Path)] = true
			continue
		}
		if s.inside(r.Path) {
			rs[notes.Key(r.Path)] = r
			if blocked(notes.Key(r.Path)) {
				if err := s.noLinks(r.Path); err != nil {
					rep.Problems = append(rep.Problems, Clean(r.Path+": left out, "+err.Error()+" in this folder"))
				}
			}
		}
	}
	again := false
	// settle handles the errors that concern one note only.
	settle := func(p string, err error) error {
		var cf *Conflict
		var no *Refused
		var pe *fs.PathError
		var le *os.LinkError
		var ne noteError
		switch {
		case err == nil, errors.Is(err, errPlan):
		case errors.As(err, &cf), errors.Is(err, errBusy):
			again = true
		case errors.As(err, &no) && no.Status != 401 && no.Status != 403:
			if no.Status == 404 {
				again = true
				return nil
			}
			rep.Problems = append(rep.Problems, Clean(p+": "+no.Text))
		case errors.As(err, &pe), errors.As(err, &le), errors.As(err, &ne):
			rep.Problems = append(rep.Problems, Clean(p+": "+err.Error()))
		default:
			return fmt.Errorf("%s: %w", p, err)
		}
		return nil
	}

	// A file that vanished in one place and appeared in another with the same text was renamed.
	if s.me.Write {
		gone := map[string][]string{}
		for k, b := range base {
			if _, ok := ls[k]; !ok && !blocked(k) && rs[k].Rev == b.Rev {
				gone[b.Hash] = append(gone[b.Hash], k)
			}
		}
		for _, k := range sorted(ls) {
			l, b := ls[k], base[k]
			from := ""
			if b.Path != "" && b.Path != l.path && rs[k].Path == b.Path && rs[k].Rev == b.Rev {
				from = k // only upper and lower case changed
			} else if _, there := rs[k]; b.Path == "" && !there && len(gone[l.hash]) > 0 {
				slices.Sort(gone[l.hash])
				from = gone[l.hash][0]
			}
			if from == "" {
				continue
			}
			o := base[from]
			s.say("rename   %s -> %s", o.Path, l.path)
			rep.Moved++
			if s.DryRun {
				delete(ls, k)
				delete(rs, from)
				gone[l.hash] = slices.DeleteFunc(gone[l.hash], func(v string) bool { return v == from })
				continue
			}
			r, err := s.C.Move(x, rs[from].Path, l.path, o.Rev)
			if err != nil {
				rep.Moved--
				if err := settle(l.path, err); err != nil {
					return false, err
				}
				continue
			}
			gone[l.hash] = slices.DeleteFunc(gone[l.hash], func(v string) bool { return v == from })
			delete(base, from)
			delete(rs, from)
			rs[k], base[k] = r, Entry{r.Path, r.Rev, r.Hash}
		}
	}

	keys := map[string]bool{}
	for k := range ls {
		keys[k] = true
	}
	for k := range rs {
		keys[k] = true
	}
	for k := range base {
		keys[k] = true
	}
	here, there := []string{}, []string{} // notes to delete on either side
	for _, k := range sorted(keys) {
		if x.Err() != nil {
			return false, x.Err()
		}
		if blocked(k) || bad[k] {
			continue
		}
		l, hasL := ls[k]
		r, hasR := rs[k]
		b, hasB := base[k]
		var err error
		switch {
		case !hasL && !hasR:
			if !s.DryRun {
				delete(base, k)
			}
		case hasL && hasR && l.hash == r.Hash:
			if l.path != r.Path && hasB && b.Path == l.path { // renamed on the server, only upper and lower case
				s.say("rename   %s -> %s (here)", l.path, r.Path)
				if err = s.recase(l.path, r.Path); err == nil {
					rep.Moved++
				}
			}
			if err == nil {
				base[k] = Entry{r.Path, r.Rev, r.Hash}
			}
		case hasL && !hasR && !hasB:
			err = s.upload(x, rep, k, l, 0)
		case !hasL && hasR && (!hasB || r.Rev != b.Rev): // new there, or changed there and deleted here: the text wins
			err = s.download(x, rep, k, r, nil)
		case !hasL && hasR:
			there = append(there, k)
		case hasL && !hasR && l.hash == b.Hash:
			here = append(here, k)
		case hasL && !hasR: // deleted there and changed here: the text wins
			err = s.upload(x, rep, k, l, 0)
		case hasB && l.hash == b.Hash:
			err = s.download(x, rep, k, r, &l)
		case hasB && r.Rev == b.Rev:
			err = s.upload(x, rep, k, l, b.Rev)
		default:
			err = s.both(x, rep, k, l, r)
		}
		if err := settle(k, err); err != nil {
			return false, err
		}
	}

	// Notes that live on under another path do not count as lost.
	n, keptR, keptL := 0, map[string]bool{}, map[string]bool{}
	for _, r := range rs {
		keptR[r.Hash] = true
	}
	for _, l := range ls {
		keptL[l.hash] = true
	}
	for _, k := range here {
		if !keptR[base[k].Hash] {
			n++
		}
	}
	for _, k := range there {
		if s.me.Write && !keptL[base[k].Hash] {
			n++
		}
	}
	if n > 5 && n*2 > len(base) && !s.AllowDeletes {
		rep.Held = n
		rep.Problems = append(rep.Problems, fmt.Sprintf("%d of %d notes would be deleted (%d here, %d on the server). Nothing was deleted. If this is right, run the command again with -allow-deletes", n, len(base), len(here), len(there)))
		return again, nil
	}
	for _, k := range here {
		p := ls[k].path
		s.say("delete   %s (here, kept in %s/trash)", p, Dir)
		if !s.DryRun {
			err := s.trash(p, ls[k].hash)
			if err != nil {
				if err := settle(p, err); err != nil {
					return false, err
				}
				continue
			}
			delete(base, k)
		}
		rep.DeletedHere++
	}
	for _, k := range there {
		if !s.me.Write {
			continue
		}
		s.say("delete   %s (on the server, kept in its trash)", base[k].Path)
		if !s.DryRun {
			if err := s.C.Delete(x, base[k].Path, base[k].Rev); err != nil {
				if err := settle(base[k].Path, err); err != nil {
					return false, err
				}
				continue
			}
			delete(base, k)
		}
		rep.DeletedThere++
	}
	return again, nil
}

func sorted[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func (s *Syncer) upload(x context.Context, rep *Report, k string, l local, base int64) error {
	if !s.me.Write {
		rep.Problems = append(rep.Problems, Clean(l.path+": not uploaded, because this key may only read"))
		return nil
	}
	s.say("upload   %s", l.path)
	if s.DryRun {
		rep.Up++
		return errPlan
	}
	b, err := s.root.ReadFile(l.path)
	if err != nil || notes.Hash(string(b)) != l.hash {
		return errBusy
	}
	r, err := s.C.Put(x, l.path, string(b), base, "", l.mod)
	if err != nil {
		return err
	}
	rep.Up++
	s.st.Notes[k] = Entry{r.Path, r.Rev, r.Hash}
	return nil
}

// fetch loads a text and checks that it is the announced one.
func (s *Syncer) fetch(x context.Context, r Remote) (Remote, error) {
	n, err := s.C.Get(x, r.Path)
	if err != nil {
		return n, err
	}
	if notes.Key(n.Path) != notes.Key(r.Path) || notes.CheckPath(n.Path) != nil || notes.Hash(n.Body) != n.Hash || notes.CheckBody(n.Body) != nil {
		return n, noteError("the server sent a damaged text")
	}
	return n, nil
}

func (s *Syncer) download(x context.Context, rep *Report, k string, r Remote, old *local) error {
	s.say("download %s", r.Path)
	if s.DryRun {
		rep.Down++
		return errPlan
	}
	n, err := s.fetch(x, r)
	if err != nil {
		return err
	}
	s.hook("download")
	if old != nil {
		err = s.replace(old.path, n.Path, old.hash, n)
	} else {
		err = s.create(n.Path, n)
	}
	if err != nil {
		return err
	}
	rep.Down++
	s.st.Notes[k] = Entry{n.Path, n.Rev, n.Hash}
	return nil
}

// both keeps the two texts of a conflict: the one from the server under the old name, the local one as a copy next to it.
func (s *Syncer) both(x context.Context, rep *Report, k string, l local, r Remote) error {
	if s.DryRun {
		s.say("conflict %s (both texts would be kept)", l.path)
		rep.Conflicts++
		return errPlan
	}
	n, err := s.fetch(x, r)
	if err != nil {
		return err
	}
	b, err := s.root.ReadFile(l.path)
	if err != nil || notes.Hash(string(b)) != l.hash {
		return errBusy
	}
	cp := ""
	for i := 1; ; i++ {
		cp = notes.ConflictPath(l.path, s.me.Device, s.Now(), i)
		if err := notes.CheckPath(cp); err != nil {
			return err
		}
		err := s.create(cp, Remote{Path: cp, Body: string(b), Updated: l.mod.Unix()})
		if err == nil {
			break
		}
		if !errors.Is(err, errBusy) || i > 50 {
			return err
		}
	}
	s.say("conflict %s (your text is kept as %s)", l.path, cp)
	rep.Conflicts++
	s.hook("conflict")
	if err := s.replace(l.path, n.Path, l.hash, n); err != nil {
		return err
	}
	s.st.Notes[k] = Entry{n.Path, n.Rev, n.Hash}
	if !s.me.Write {
		return nil
	}
	c, err := s.C.Put(x, cp, string(b), 0, n.Path, l.mod)
	if err != nil {
		return err
	}
	s.st.Notes[notes.Key(cp)] = Entry{c.Path, c.Rev, c.Hash}
	return nil
}

// noLinks refuses paths that lead through symbolic links.
func (s *Syncer) noLinks(p string) error {
	for d := p; d != "."; d = path.Dir(d) {
		if i, err := s.root.Lstat(d); err == nil && i.Mode()&fs.ModeSymlink != 0 {
			return noteError(d + " is a symbolic link")
		}
	}
	return nil
}

func (s *Syncer) temp(n Remote, mode fs.FileMode) (string, error) {
	if err := s.root.MkdirAll(Dir, 0o700); err != nil {
		return "", err
	}
	name := Dir + "/new-" + s.stampName()
	f, err := s.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(n.Body)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		_ = s.root.Remove(name)
		return "", err
	}
	if n.Updated > 0 {
		t := time.Unix(n.Updated, 0)
		_ = s.root.Chtimes(name, t, t)
	}
	return name, nil
}

// link gives a finished file its name, but never writes over an existing one.
func (s *Syncer) link(from, to string) error {
	err := s.root.Link(from, to)
	if err == nil {
		return s.root.Remove(from)
	}
	if errors.Is(err, fs.ErrExist) {
		return errBusy
	}
	if _, e := s.root.Lstat(to); e == nil {
		return errBusy
	}
	return s.root.Rename(from, to) // file systems without hard links
}

// create writes a file that must not exist yet.
func (s *Syncer) create(p string, n Remote) error {
	if err := s.noLinks(p); err != nil {
		return err
	}
	if err := s.root.MkdirAll(path.Dir(p), 0o755); err != nil {
		return err
	}
	tmp, err := s.temp(n, 0o644)
	if err != nil {
		return err
	}
	if err := s.link(tmp, p); err != nil {
		_ = s.root.Remove(tmp)
		return err
	}
	return nil
}

// trash moves a file into the hidden trash and checks there that it is the expected one. If an editor
// was faster, the file goes back to its place.
func (s *Syncer) trash(p, hash string) error {
	_, err := s.aside(p, hash)
	return err
}

func (s *Syncer) aside(p, hash string) (string, error) {
	if err := s.noLinks(p); err != nil {
		return "", err
	}
	to := Dir + "/trash/" + s.Now().Format("2006-01-02") + "/" + s.stampName() + "/" + path.Base(p)
	if err := s.root.MkdirAll(path.Dir(to), 0o700); err != nil {
		return "", err
	}
	s.hook("aside")
	if err := s.root.Rename(p, to); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", errBusy
		}
		return "", err
	}
	b, err := s.root.ReadFile(to)
	if err == nil && notes.Hash(string(b)) == hash {
		return to, nil
	}
	if e := s.link(to, p); e != nil {
		s.say("changed  %s was written at the same moment. The other text is in %s", p, to)
	}
	return "", errBusy
}

// replace exchanges a file that nobody changed since it was read.
func (s *Syncer) replace(p, to, hash string, n Remote) error {
	if err := s.noLinks(p); err != nil {
		return err
	}
	mode := fs.FileMode(0o644)
	if i, err := s.root.Stat(p); err == nil {
		mode = i.Mode().Perm()
	}
	tmp, err := s.temp(n, mode)
	if err != nil {
		return err
	}
	old, err := s.aside(p, hash)
	if err != nil {
		_ = s.root.Remove(tmp)
		return err
	}
	s.hook("replace")
	if err := s.link(tmp, to); err != nil {
		_ = s.root.Remove(tmp)
		if !errors.Is(err, errBusy) {
			_ = s.link(old, p)
		}
		return err
	}
	return nil
}

func (s *Syncer) recase(from, to string) error {
	if s.DryRun {
		return errPlan
	}
	if err := s.noLinks(from); err != nil {
		return err
	}
	if err := s.root.MkdirAll(path.Dir(to), 0o755); err != nil {
		return err
	}
	tmp := Dir + "/case-" + s.stampName()
	if err := s.root.Rename(from, tmp); err != nil {
		return errBusy
	}
	if err := s.link(tmp, to); err != nil {
		_ = s.link(tmp, from)
		return err
	}
	return nil
}

// tidy empties the hidden trash after 30 days.
func (s *Syncer) tidy() {
	es, err := fs.ReadDir(s.root.FS(), Dir+"/trash")
	if err != nil {
		return
	}
	for _, e := range es {
		if t, err := time.Parse("2006-01-02", e.Name()); err == nil && e.IsDir() && s.Now().Sub(t) > 31*24*time.Hour {
			_ = s.root.RemoveAll(Dir + "/trash/" + e.Name())
		}
	}
}
