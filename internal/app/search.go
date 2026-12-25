package app

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/imranbru99/khoj-alternative-source-code/internal/agent"
	"github.com/imranbru99/khoj-alternative-source-code/internal/notes"
	"github.com/imranbru99/khoj-alternative-source-code/internal/platform"
)

// embedder is an endpoint that turns text into numbers, in the OpenAI format.
type embedder struct {
	Base, Name, Key string
	Private         bool
}

func (e embedder) ready() bool { return e.Base != "" && e.Name != "" }

// id tells vectors of different models apart.
func (e embedder) id() string { return e.Name + "@" + notes.Hash(e.Base)[:8] }

func (s *service) embedder(ws int64) (embedder, Row) {
	m, _ := s.a.DB.One("SELECT * FROM meaning WHERE workspace_id=?", ws)
	if m.S("base") != "" && m.S("model") != "" {
		return embedder{m.S("base"), m.S("model"), s.a.Open(m.S("key")), s.a.Cfg.AllowPrivateNet}, m
	}
	return s.shared, m
}

// vectors asks the endpoint for one vector of length 1 per text.
func (e embedder) vectors(x context.Context, texts []string) ([][]float32, error) {
	b, err := json.Marshal(map[string]any{"model": e.Name, "input": texts})
	if err != nil {
		return nil, err
	}
	rq, err := http.NewRequestWithContext(x, "POST", strings.TrimRight(e.Base, "/")+"/embeddings", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	rq.Header.Set("Content-Type", "application/json")
	if e.Key != "" {
		rq.Header.Set("Authorization", "Bearer "+e.Key)
	}
	rs, err := agent.Client(e.Private, time.Minute).Do(rq)
	if err != nil {
		return nil, errors.New("the endpoint could not be reached")
	}
	defer rs.Body.Close()
	if rs.StatusCode != 200 {
		return nil, fmt.Errorf("the endpoint answered with status %d", rs.StatusCode)
	}
	var out struct {
		Data []struct {
			Index     int
			Embedding []float32
		}
	}
	if json.NewDecoder(io.LimitReader(rs.Body, 64<<20)).Decode(&out) != nil || len(out.Data) != len(texts) {
		return nil, errors.New("the endpoint sent an unreadable answer")
	}
	vs, size := make([][]float32, len(texts)), len(out.Data[0].Embedding)
	for _, d := range out.Data {
		var sum float64
		for _, f := range d.Embedding {
			sum += float64(f) * float64(f)
		}
		if d.Index < 0 || d.Index >= len(vs) || vs[d.Index] != nil || len(d.Embedding) != size || size > 8192 || sum == 0 || math.IsInf(sum, 0) || math.IsNaN(sum) {
			return nil, errors.New("the endpoint sent unusable vectors")
		}
		k := float32(1 / math.Sqrt(sum))
		for i := range d.Embedding {
			d.Embedding[i] *= k
		}
		vs[d.Index] = d.Embedding
	}
	return vs, nil
}

func packVec(v []float32) []byte {
	b := make([]byte, 0, len(v)*4)
	for _, f := range v {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(f))
	}
	return b
}

// dot multiplies a stored vector with another one. Vectors of another size do not match.
func dot(b []byte, v []float32) float64 {
	if len(b) != len(v)*4 {
		return 0
	}
	var sum float32
	for i, f := range v {
		sum += f * math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return float64(sum)
}

// embedNext gives vectors to the next passages of one workspace.
func (s *service) embedNext(bg context.Context) {
	wss, err := s.a.DB.All("SELECT id FROM workspaces WHERE status='active' AND id IN (SELECT DISTINCT workspace_id FROM chunks) ORDER BY id")
	if err != nil {
		slog.Error("embeddings", "err", err)
		return
	}
	for _, r := range wss {
		ws := r.I("id")
		e, m := s.embedder(ws)
		if !e.ready() || m.I("retry_at") > platform.Now() {
			continue
		}
		s.mu.Lock()
		taken := s.busy[ws]
		if !taken {
			s.busy[ws] = true
		}
		s.mu.Unlock()
		if taken {
			continue
		}
		more := func() bool {
			defer func() {
				s.mu.Lock()
				delete(s.busy, ws)
				s.mu.Unlock()
			}()
			return s.embedSome(bg, ws, e)
		}()
		if more {
			return
		}
	}
}

func (s *service) embedSome(bg context.Context, ws int64, e embedder) bool {
	some := false
	for range 20 {
		cs, err := s.a.DB.All("SELECT c.id,c.hash,c.head,c.text,n.title FROM chunks c JOIN notes n ON n.id=c.note_id WHERE c.workspace_id=? AND c.vec_by<>? LIMIT 32", ws, e.id())
		if err != nil || len(cs) == 0 {
			return some
		}
		some = true
		texts := make([]string, len(cs))
		for i, c := range cs {
			texts[i] = strings.TrimSpace(c.S("title") + "\n" + c.S("head") + "\n" + c.S("text"))
		}
		x, cancel := context.WithTimeout(bg, time.Minute)
		vs, err := e.vectors(x, texts)
		cancel()
		if err != nil {
			_, _ = s.a.DB.Exec("INSERT INTO meaning(workspace_id,error,retry_at) VALUES(?1,?2,?3) ON CONFLICT(workspace_id) DO UPDATE SET error=?2,retry_at=?3", ws, err.Error(), platform.Now()+60)
			return some
		}
		for i, c := range cs { // a passage that changed meanwhile has another id
			if _, err := s.a.DB.Exec("UPDATE chunks SET vec=?,vec_by=? WHERE id=?", packVec(vs[i]), e.id(), c.I("id")); err != nil {
				slog.Error("embeddings", "err", err)
				return some
			}
		}
		_, _ = s.a.DB.Exec("UPDATE meaning SET error='',retry_at=0 WHERE workspace_id=? AND error<>''", ws)
	}
	return some
}

var stop = map[string]bool{}

func init() {
	for _, w := range strings.Fields("a about after all also am an and any are as at be been but by can could did do does for from get give had has have he her him his how i if in into is it its just like make many may me more most much must my no not of on one or our out over please she should so some such tell than that the their them then there these they this those to up us was we were what when where which who why will with would you your say said know known need needs needed long learn learned learnt write wrote written still new newest latest recent recently lately") {
		stop[w] = true
	}
}

// dull words say nothing about what a note is about, but a search for them is fine.
var dull = map[string]bool{}

func init() {
	for _, w := range strings.Fields("again always another back because before being better between both down each even every first good last less little made morning never next once only other people same second still thing things three through time today tomorrow twice under until very week well while without work year years yesterday") {
		dull[w] = true
	}
}

func wordsOf(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) })
}

var reQuoted = regexp.MustCompile(`"([^"]+)"`)

// term is one word or phrase of a search with the words that mean the same.
type term struct {
	forms  []string
	prefix bool
}

func (t term) match() string {
	o := []string{}
	for i, f := range t.forms {
		q := `"` + strings.Join(wordsOf(f), " ") + `"`
		if q == `""` {
			continue
		}
		if t.prefix && i == 0 {
			q += "*"
		}
		o = append(o, q)
	}
	return strings.Join(o, " OR ")
}

// terms splits a search into its words. The words of a question like “what did I” are left out.
func (s *service) terms(ws int64, q string, typing bool) []term {
	out, seen := []term{}, map[string]bool{}
	add := func(w string) {
		if w != "" && !seen[w] && len(out) < 16 {
			seen[w] = true
			out = append(out, term{forms: []string{w}})
		}
	}
	for _, m := range reQuoted.FindAllStringSubmatch(q, -1) {
		add(strings.Join(wordsOf(m[1]), " "))
	}
	rest := wordsOf(reQuoted.ReplaceAllString(q, " "))
	for _, w := range rest {
		if !stop[w] && (len(w) > 1 || unicode.IsDigit(rune(w[0]))) {
			add(w)
		}
	}
	if len(out) == 0 { // a search for “who” alone is still a search
		for _, w := range rest {
			add(w)
		}
	}
	if typing && len(rest) > 0 && len(out) > 0 && out[len(out)-1].forms[0] == rest[len(rest)-1] && len([]rune(rest[len(rest)-1])) > 2 {
		out[len(out)-1].prefix = true
	}
	vs, _ := s.a.DB.All("SELECT word,same FROM vocabulary WHERE workspace_id=? LIMIT 1000", ws)
	for _, v := range vs {
		group := []string{}
		for _, x := range strings.Split(v.S("word")+","+v.S("same"), ",") {
			if x = strings.Join(wordsOf(x), " "); x != "" {
				group = append(group, x)
			}
		}
		for i := range out {
			if slices.Contains(group, out[i].forms[0]) {
				for _, g := range group {
					if !slices.Contains(out[i].forms, g) && len(out[i].forms) < 12 {
						out[i].forms = append(out[i].forms, g)
					}
				}
			}
		}
	}
	return out
}

// hit is a passage that fits a search.
type hit struct {
	Chunk, Note, Line       int64
	Path, Title, Head, Text string
	Hash                    string
	Score                   float64
	Words, Meaning          bool
}

// byWords weighs every word by how rare it is in the notes of the person. The share tells how much of the search was found.
func (s *service) byWords(w who, ts []term) (map[int64]float64, error) {
	score := map[int64]float64{}
	all := float64(s.a.DB.Int("SELECT COUNT(*) FROM chunks WHERE workspace_id=? AND user_id=?", w.ws, w.uid))
	total := 0.0
	for _, t := range ts {
		m := t.match()
		if m == "" {
			continue
		}
		rows, err := s.a.DB.Query("SELECT c.id,bm25(chunkidx,1.0,3.0) FROM chunkidx JOIN chunks c ON c.id=chunkidx.rowid WHERE chunkidx MATCH ? AND c.workspace_id=? AND c.user_id=?", m, w.ws, w.uid)
		if err != nil {
			return nil, err
		}
		got := map[int64]float64{}
		best := 0.0
		for rows.Next() {
			var id int64
			var r float64
			if err := rows.Scan(&id, &r); err != nil {
				_ = rows.Close()
				return nil, err
			}
			got[id] = -r
			best = max(best, -r)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return nil, err
		}
		weight := math.Log(1 + (all+1)/(float64(len(got))+.5))
		if len(got) == 0 {
			weight = math.Log(2+all) * .5
		}
		total += weight
		for id, r := range got {
			tf := 1.0
			if best > 0 {
				tf = .8 + .2*r/best
			}
			score[id] += weight * tf
		}
	}
	for id := range score {
		score[id] /= total
	}
	return score, nil
}

// byMeaning compares the question with every passage and keeps those that stand out from the rest.
func (s *service) byMeaning(w who, by string, v []float32, skip int64) (map[int64]float64, error) {
	rows, err := s.a.DB.Query("SELECT id,vec FROM chunks WHERE workspace_id=? AND user_id=? AND vec_by=? AND note_id<>?", w.ws, w.uid, by, skip)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	all, sum, sq, best := map[int64]float64{}, 0.0, 0.0, 0.0
	for rows.Next() {
		var id int64
		var b []byte
		if err := rows.Scan(&id, &b); err != nil {
			return nil, err
		}
		d := dot(b, v)
		all[id] = d
		sum, sq, best = sum+d, sq+d*d, max(best, d)
	}
	n := float64(len(all))
	if n == 0 {
		return all, rows.Err()
	}
	mean := sum / n
	least := max(.2, best*.85)
	if n >= 20 {
		least = max(.2, best*.7, mean+1.5*math.Sqrt(max(0, sq/n-mean*mean)))
	}
	for id, d := range all {
		if d < least {
			delete(all, id)
		}
	}
	return all, rows.Err()
}

func ranked(m map[int64]float64) []int64 {
	ids := make([]int64, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b int64) int { return cmp.Or(cmp.Compare(m[b], m[a]), cmp.Compare(b, a)) })
	return ids
}

// filter limits a search to a folder and a tag.
type filter struct{ Folder, Tag string }

func (f filter) sql() (string, []any) {
	q, args := "", []any{}
	if f.Folder != "" {
		q += " AND substr(n.pkey,1,?)=?"
		k := notes.Key(f.Folder) + "/"
		args = append(args, len([]rune(k)), k)
	}
	if f.Tag != "" {
		q += " AND EXISTS(SELECT 1 FROM tags t WHERE t.note_id=n.id AND (t.tag=? OR substr(t.tag,1,?)=?))"
		k := strings.ToLower(f.Tag)
		args = append(args, k, len([]rune(k))+1, k+"/")
	}
	return q, args
}

const enough = .45 // least share of a search that a passage has to contain

// find returns the best passages. The text says when the search by meaning did not work.
func (s *service) find(x context.Context, w who, q string, f filter, limit int, typing bool) ([]hit, string, error) {
	ts := s.terms(w.ws, q, typing)
	if len(ts) == 0 {
		return nil, "", nil
	}
	words, err := s.byWords(w, ts)
	if err != nil {
		return nil, "", err
	}
	for id, sc := range words {
		if sc < enough {
			delete(words, id)
		}
	}
	trouble := ""
	var mean map[int64]float64
	if e, _ := s.embedder(w.ws); e.ready() {
		cx, cancel := context.WithTimeout(x, 8*time.Second)
		vs, err := e.vectors(cx, []string{clipRunes(q, 2000)})
		cancel()
		if err != nil {
			trouble = "The search by meaning did not answer (" + err.Error() + "). These results match words only."
		} else if mean, err = s.byMeaning(w, e.id(), vs[0], 0); err != nil {
			return nil, "", err
		}
	}
	mix := map[int64]float64{}
	for i, id := range ranked(words) {
		mix[id] += 1/float64(60+i) + words[id]*.004
	}
	for i, id := range ranked(mean) {
		if i < 60 {
			mix[id] += 1 / float64(60+i)
		}
	}
	cond, args := f.sql()
	out := []hit{}
	for _, id := range ranked(mix) {
		if len(out) >= limit {
			break
		}
		r, err := s.a.DB.One("SELECT c.*,n.path,n.title FROM chunks c JOIN notes n ON n.id=c.note_id WHERE c.id=? AND c.workspace_id=? AND c.user_id=? AND n.deleted_at=0"+cond, append([]any{id, w.ws, w.uid}, args...)...)
		if err != nil {
			return nil, "", err
		}
		if r != nil {
			out = append(out, hit{Chunk: id, Note: r.I("note_id"), Line: r.I("line"), Path: r.S("path"), Title: r.S("title"), Head: r.S("head"), Text: r.S("text"), Hash: r.S("hash"), Score: mix[id], Words: words[id] > 0, Meaning: mean[id] > 0})
		}
	}
	return out, trouble, nil
}

func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// marked shows the part of a passage around the first found word, with the words marked.
func marked(text string, ts []term, size int) template.HTML {
	text = notes.Flat(text)
	alts := []string{}
	for _, t := range ts {
		for _, f := range t.forms {
			p := strings.ReplaceAll(regexp.QuoteMeta(f), " ", `[^\pL\pN]+`)
			if r := []rune(f); len(r) > 4 && !strings.Contains(f, " ") { // the search also finds other endings
				p = regexp.QuoteMeta(string(r[:len(r)-1-min(1, len(r)/7)])) + `[\pL\pM]{0,4}`
			}
			if t.prefix {
				p = regexp.QuoteMeta(f) + `[\pL\pM\pN]*`
			}
			alts = append(alts, p)
		}
	}
	if len(alts) == 0 {
		return template.HTML(template.HTMLEscapeString(platform.Trunc(size, text)))
	}
	re, err := regexp.Compile(`(?i)(^|[^\pL\pM\pN])(` + strings.Join(alts, "|") + `)($|[^\pL\pM\pN])`)
	if err != nil {
		return template.HTML(template.HTMLEscapeString(platform.Trunc(size, text)))
	}
	if m := re.FindStringIndex(text); m != nil && m[0] > size*2/3 {
		from := strings.LastIndexByte(text[:m[0]-size/3], ' ') + 1
		text = "… " + text[from:]
	}
	text = platform.Trunc(size, text)
	var b strings.Builder
	for {
		m := re.FindStringSubmatchIndex(text)
		if m == nil {
			break
		}
		b.WriteString(template.HTMLEscapeString(text[:m[4]]) + "<mark>" + template.HTMLEscapeString(text[m[4]:m[5]]) + "</mark>")
		text = text[m[5]:]
	}
	b.WriteString(template.HTMLEscapeString(text))
	return template.HTML(b.String())
}

// near is a related note with the reason.
type near struct {
	Note        int64
	Title, Path string
	Why         string
	score       float64
}

// related finds notes that belong together: common tags, common links, rare common words, and meaning when there are vectors.
func (s *service) related(w who, n Row, limit int) ([]near, error) {
	id := n.I("id")
	all := float64(s.a.DB.Int("SELECT COUNT(*) FROM notes WHERE workspace_id=? AND user_id=? AND deleted_at=0", w.ws, w.uid))
	got, why := map[int64]float64{}, map[int64][]string{}
	rs, err := s.a.DB.All("SELECT o.note_id,o.tag,(SELECT COUNT(*) FROM tags c JOIN notes cn ON cn.id=c.note_id WHERE c.tag=t.tag AND cn.workspace_id=?2 AND cn.user_id=?3) AS n FROM tags t JOIN tags o ON o.tag=t.tag AND o.note_id<>t.note_id JOIN notes x ON x.id=o.note_id WHERE t.note_id=?1 AND x.workspace_id=?2 AND x.user_id=?3 ORDER BY n LIMIT 3000", id, w.ws, w.uid)
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		k := r.I("note_id")
		got[k] += .5 * math.Log(1+all/float64(max(1, r.I("n"))))
		if len(why[k]) < 2 {
			why[k] = append(why[k], "#"+r.S("tag"))
		}
	}
	rs, err = s.a.DB.All("SELECT DISTINCT o.note_id,o.text,o.target FROM links l JOIN links o ON o.target=l.target AND o.note_id<>l.note_id JOIN notes x ON x.id=o.note_id WHERE l.note_id=?1 AND x.workspace_id=?2 AND x.user_id=?3 LIMIT 3000", id, w.ws, w.uid)
	if err != nil {
		return nil, err
	}
	linked := map[string]bool{}
	for _, r := range rs {
		k := r.I("note_id")
		if key := fmt.Sprint(k, r.S("target")); !linked[key] {
			linked[key] = true
			got[k]++
			if len(why[k]) < 3 {
				why[k] = append(why[k], "links to "+platform.Trunc(40, r.S("text")))
			}
		}
	}
	count := map[string]int{}
	for i, x := range wordsOf(n.S("title") + " " + notes.Parse(n.S("path"), n.S("body")).Mask) {
		if len([]rune(x)) > 3 && !stop[x] && !dull[x] && strings.IndexFunc(x, unicode.IsLetter) >= 0 && i < 20000 {
			count[x]++
		}
	}
	top := make([]string, 0, len(count))
	for x := range count {
		top = append(top, x)
	}
	slices.SortFunc(top, func(a, b string) int {
		return cmp.Or(cmp.Compare(count[b], count[a]), cmp.Compare(len(b), len(a)), cmp.Compare(a, b))
	})
	shared := map[int64][]string{}
	for _, x := range top[:min(18, len(top))] {
		rs, err := s.a.DB.All("SELECT DISTINCT c.note_id FROM chunkidx JOIN chunks c ON c.id=chunkidx.rowid WHERE chunkidx MATCH ? AND c.workspace_id=? AND c.user_id=? AND c.note_id<>? LIMIT 2000", `"`+x+`"`, w.ws, w.uid, id)
		if err != nil {
			return nil, err
		}
		if float64(len(rs)) > max(4, all/3) { // a word that is everywhere says nothing
			continue
		}
		for _, r := range rs {
			got[r.I("note_id")] += .35 * math.Log(1+all/float64(len(rs)+1))
			shared[r.I("note_id")] = append(shared[r.I("note_id")], x)
		}
	}
	for k, x := range shared {
		if len(why[k]) == 0 && len(x) < 2 {
			delete(got, k)
			continue
		}
		if len(why[k]) < 3 {
			why[k] = append(why[k], strings.Join(x[:min(3, len(x))], ", "))
		}
	}
	if e, _ := s.embedder(w.ws); e.ready() {
		vs, err := s.a.DB.All("SELECT vec FROM chunks WHERE note_id=? AND vec_by=? LIMIT 200", id, e.id())
		if err != nil {
			return nil, err
		}
		if len(vs) > 0 {
			mid := make([]float32, len(vs[0].S("vec"))/4)
			for _, v := range vs {
				if b := []byte(v.S("vec")); len(b) == len(mid)*4 {
					for i := range mid {
						mid[i] += math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
					}
				}
			}
			var sum float64
			for _, f := range mid {
				sum += float64(f) * float64(f)
			}
			if sum > 0 {
				for i := range mid {
					mid[i] /= float32(math.Sqrt(sum))
				}
				m, err := s.byMeaning(w, e.id(), mid, id)
				if err != nil {
					return nil, err
				}
				seen := map[int64]bool{}
				for _, c := range ranked(m)[:min(20, len(m))] {
					k := s.a.DB.Int("SELECT note_id FROM chunks WHERE id=?", c)
					if k > 0 && !seen[k] {
						seen[k] = true
						got[k] += 2 * m[c]
						why[k] = append(why[k], "close in meaning")
					}
				}
			}
		}
	}
	out := []near{}
	for _, k := range ranked(got) {
		if len(out) >= limit {
			break
		}
		if r, err := s.note(w, k); err == nil && got[k] > .3 {
			out = append(out, near{k, r.S("title"), r.S("path"), strings.Join(why[k], ", "), got[k]})
		}
	}
	return out, nil
}

// mention is a place where the title of a note is written without a link.
type mention struct {
	Note        int64
	Title, Path string
	Line        int
	Text        string
}

// mentions finds notes that write the name of a note without linking to it.
func (s *service) mentions(w who, b *book, n Row, skip map[int64]bool, limit int) ([]mention, error) {
	rs, err := s.a.DB.All("SELECT DISTINCT name FROM names WHERE note_id=? AND rank>0", n.I("id"))
	if err != nil {
		return nil, err
	}
	own, ask := []string{}, []string{}
	for _, r := range rs {
		// names that lead to another note, dates and very short words are left out
		if x := r.S("name"); b.find(x).ID == n.I("id") && len([]rune(x)) >= 3 && strings.IndexFunc(x, unicode.IsLetter) >= 0 && !stop[x] {
			own = append(own, x)
			if q := strings.Join(wordsOf(x), " "); q != "" {
				ask = append(ask, `"`+q+`"`)
			}
		}
	}
	out := []mention{}
	if len(ask) == 0 {
		return out, nil
	}
	rs, err = s.a.DB.All("SELECT DISTINCT n.id,n.title,n.path,n.body FROM chunkidx JOIN chunks c ON c.id=chunkidx.rowid JOIN notes n ON n.id=c.note_id WHERE chunkidx MATCH ? AND c.workspace_id=? AND c.user_id=? AND n.id<>? ORDER BY n.updated_at DESC LIMIT 300", strings.Join(ask, " OR "), w.ws, w.uid, n.I("id"))
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		if len(out) >= limit {
			break
		}
		if skip[r.I("id")] {
			continue
		}
		if _, _, line := notes.Mention(notes.Parse(r.S("path"), r.S("body")).Mask, own); line > 0 {
			out = append(out, mention{r.I("id"), r.S("title"), r.S("path"), line, lineOf(r.S("body"), line)})
		}
	}
	return out, nil
}

func lineOf(body string, n int) string {
	ls := strings.Split(body, "\n")
	if n < 1 || n > len(ls) {
		return ""
	}
	return platform.Trunc(220, notes.Flat(ls[n-1]))
}
