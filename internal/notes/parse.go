package notes

import (
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Link points from one note to another one.
type Link struct {
	Target string // comparable form, see Norm
	Text   string // target as written
	Line   int
	From   int // place of the target in the body
	To     int
	Md     bool // a Markdown link with a relative path
}

// Doc is what can be read from a note.
type Doc struct {
	Title   string
	Aliases []string
	Tags    []string
	Links   []Link
	Day     string // 2006-01-02, from the header or the file name
	Mask    string // the body with code, links and header blanked out, same length
}

var (
	// ReWiki matches [[target]], [[target|text]] and the Org form [[target][text]].
	ReWiki   = regexp.MustCompile(`\[\[([^\[\]\n|]+)(?:\|([^\[\]\n]*)|\]\[([^\[\]\n]+))?\]\]`)
	reMdNote = regexp.MustCompile(`\]\(<?([^()<>\n]+?\.(?:md|markdown|org))(?:#[^()<>\n]*)?>?\)`)
	reTag    = regexp.MustCompile(`(^|[\s(,;])#([\pL\pN_][\pL\pM\pN_/-]*)`)
	reDay    = regexp.MustCompile(`(?:^|\D)((?:19|20)\d\d-(?:0[1-9]|1[0-2])-(?:0[1-9]|[12]\d|3[01]))(?:\D|$)`)
	reScheme = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
	reOrgTag = regexp.MustCompile(`^\*+\s.*\s:([\pL\pN_@#%:]+):\s*$`)
	reCode   = regexp.MustCompile("``[^\n]+?``|`[^`\n]+`")
	reOrgLit = regexp.MustCompile(`(^|[\s(])([=~])(\S|\S[^\n]*?\S)([=~])`)
	reURL    = regexp.MustCompile(`https?://[^\s<>"'\])]+`)
	reStar   = regexp.MustCompile(`^\*+\s+(.+)$`)
	reHash   = regexp.MustCompile(`^#{1,6}\s+(.+?)\s*#*$`)
)

// Norm turns the target of a link into the form used for comparing. External addresses give an empty text.
func Norm(t string) string {
	t = strings.TrimSpace(t)
	if reScheme.MatchString(t) && !strings.Contains(strings.SplitN(t, ":", 2)[1], " ") && strings.ToLower(t[:1]) == t[:1] {
		return ""
	}
	if i := strings.Index(t, "::"); i > 0 {
		t = t[:i]
	}
	if i := strings.IndexAny(t, "#^"); i >= 0 {
		t = t[:i]
	}
	if IsNote(t) {
		t = Stem(t)
	}
	return Name(strings.TrimPrefix(t, "./"))
}

// Target is the comparable form of a link in the folder dir. Org links that start with file: are relative to it.
func Target(dir, t string) string {
	t = strings.TrimSpace(t)
	if len(t) > 5 && strings.EqualFold(t[:5], "file:") {
		t = t[5:]
		if strings.HasPrefix(t, "/") || strings.HasPrefix(t, "~") {
			return ""
		}
		if t = path.Join(dir, t); strings.HasPrefix(t, "../") {
			return ""
		}
	}
	return Norm(t)
}

// Name is the comparable form of a title or alias.
func Name(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }

func blank(b []byte, from, to int) {
	for i := from; i < to && i < len(b); i++ {
		if b[i] != '\n' && b[i] != '\r' {
			b[i] = ' '
		}
	}
}

// Parse reads title, tags and links of a note.
func Parse(p, body string) Doc {
	d, m, org := Doc{}, []byte(body), IsOrg(p)
	add := func(l *[]string, v string) {
		if v = strings.Trim(strings.TrimSpace(v), `"'`); v != "" && len(v) <= 200 && len(*l) < 100 && !slices.ContainsFunc(*l, func(x string) bool { return strings.EqualFold(x, v) }) {
			*l = append(*l, v)
		}
	}
	tag := func(v string) {
		v = strings.Trim(strings.ToLower(strings.TrimPrefix(strings.Trim(strings.TrimSpace(v), `"'`), "#")), "/-")
		if strings.IndexFunc(v, unicode.IsLetter) >= 0 && len(v) <= 80 {
			add(&d.Tags, v)
		}
	}
	list := func(v string) []string { return strings.Split(strings.Trim(strings.TrimSpace(v), "[]"), ",") }
	at, fence, head, prop, top, key := 0, "", !org, false, true, ""
	for i, raw := range strings.SplitAfter(body, "\n") {
		from, to := at, at+len(raw)
		at = to
		l := strings.TrimRight(raw, "\r\n")
		if i == 0 {
			l = strings.TrimPrefix(l, "\ufeff")
		}
		t := strings.TrimSpace(l)
		if head {
			if i == 0 {
				if head = l == "---" && strings.Contains(body[to:], "\n---"); head {
					blank(m, from, to)
				}
			} else if l == "---" || l == "..." {
				head = false
				blank(m, from, to)
				continue
			}
			if head {
				blank(m, from, to)
				if v, ok := strings.CutPrefix(t, "- "); ok && key != "" {
					if key == "tags" {
						tag(v)
					} else {
						add(&d.Aliases, v)
					}
					continue
				}
				k, v, _ := strings.Cut(l, ":")
				key = ""
				switch strings.ToLower(k) {
				case "title":
					d.Title = strings.Trim(strings.TrimSpace(v), `"'`)
				case "date", "created":
					if x := reDay.FindStringSubmatch(v); x != nil {
						d.Day = x[1]
					}
				case "tags", "tag", "keywords":
					key = "tags"
					for _, x := range list(v) {
						tag(x)
					}
				case "alias", "aliases":
					key = "aliases"
					for _, x := range list(v) {
						add(&d.Aliases, x)
					}
				}
				continue
			}
		}
		low := strings.ToLower(t)
		if fence != "" {
			blank(m, from, to)
			if strings.HasPrefix(low, fence) {
				fence = ""
			}
			continue
		}
		if org {
			if strings.HasPrefix(low, "#+begin_src") || strings.HasPrefix(low, "#+begin_example") {
				fence = "#+end_"
				blank(m, from, to)
				continue
			}
			if low == ":properties:" {
				prop = true
			}
			if prop {
				blank(m, from, to)
				prop = low != ":end:"
				continue
			}
			if strings.HasPrefix(t, "#+") {
				blank(m, from, to)
				k, v, _ := strings.Cut(t[2:], ":")
				switch v = strings.TrimSpace(v); strings.ToLower(k) {
				case "title":
					d.Title = v
				case "date":
					if x := reDay.FindStringSubmatch(v); x != nil {
						d.Day = x[1]
					}
				case "filetags":
					for _, x := range strings.FieldsFunc(v, func(r rune) bool { return r == ':' || r == ' ' }) {
						tag(x)
					}
				case "roam_alias", "alias", "aliases":
					for _, x := range strings.Split(v, ",") {
						add(&d.Aliases, x)
					}
				}
				continue
			}
			if x := reOrgTag.FindStringSubmatch(t); x != nil {
				for _, y := range strings.Split(x[1], ":") {
					tag(y)
				}
			}
		} else if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fence = t[:3]
			blank(m, from, to)
			continue
		}
		if d.Title == "" && top && t != "" {
			if x := reHash.FindStringSubmatch(t); x != nil && !org {
				d.Title = strings.TrimSpace(ReWiki.ReplaceAllString(x[1], "$1"))
			} else if x := reStar.FindStringSubmatch(l); x != nil && org {
				d.Title = strings.TrimSpace(strings.TrimRight(orgTail.ReplaceAllString(x[1], ""), " "))
			}
			top = false
		}
		re := reCode
		if org {
			re = reOrgLit
		}
		for _, x := range re.FindAllIndex(m[from:to], -1) {
			blank(m, from+x[0], from+x[1])
		}
		for _, x := range ReWiki.FindAllSubmatchIndex(m[from:to], -1) {
			text := string(m[from+x[2] : from+x[3]])
			if n := Target(path.Dir(p), text); n != "" && len(n) <= 240 && len(d.Links) < 5000 {
				d.Links = append(d.Links, Link{n, strings.TrimSpace(text), i + 1, from + x[2], from + x[3], false})
			}
			blank(m, from+x[0], from+x[1])
		}
		for _, x := range reMdNote.FindAllSubmatchIndex(m[from:to], -1) {
			text := string(m[from+x[2] : from+x[3]])
			if u, err := url.PathUnescape(text); err == nil && !reScheme.MatchString(text) && len(d.Links) < 5000 {
				full := path.Join(path.Dir(p), u)
				if strings.HasPrefix(u, "/") {
					full = strings.TrimPrefix(path.Clean(u), "/")
				}
				if !strings.HasPrefix(full, "..") {
					d.Links = append(d.Links, Link{Name(Stem(full)), u, i + 1, from + x[2], from + x[3], true})
				}
			}
			blank(m, from+x[0], from+x[1])
		}
		for _, x := range reURL.FindAllIndex(m[from:to], -1) {
			blank(m, from+x[0], from+x[1])
		}
		if !org {
			for _, x := range reTag.FindAllSubmatch(m[from:to], -1) {
				tag(string(x[2]))
			}
		}
	}
	base := path.Base(Stem(p))
	if d.Title = clip(strings.TrimSpace(d.Title), 200); d.Title == "" {
		d.Title = base
	}
	if x := reDay.FindStringSubmatch(base); d.Day == "" && x != nil {
		d.Day = x[1]
	}
	d.Mask = string(m)
	return d
}

// Mention finds the first place where one of the names is written without being a link. It returns -1 when there is none.
func Mention(mask string, names []string) (from, to, line int) {
	from = -1
	for _, n := range names {
		w := strings.Fields(n)
		if len([]rune(n)) < 3 || len(w) == 0 {
			continue
		}
		for i := range w {
			w[i] = regexp.QuoteMeta(w[i])
		}
		re, err := regexp.Compile(`(?i)(?:^|[^\pL\pM\pN_])(` + strings.Join(w, `[ \t]+`) + `)(?:$|[^\pL\pM\pN_])`)
		if err != nil {
			continue
		}
		if x := re.FindStringSubmatchIndex(mask); x != nil && (from < 0 || x[2] < from) {
			from, to = x[2], x[3]
		}
	}
	if from >= 0 {
		line = strings.Count(mask[:from], "\n") + 1
	}
	return from, to, line
}

// Relink rewrites the links of the note at p that point to one of the old names, so that they lead to the note at to.
func Relink(p, body string, old map[string]bool, to string) string {
	ls := Parse(p, body).Links
	for i := len(ls) - 1; i >= 0; i-- {
		l := ls[i]
		if !old[l.Target] {
			continue
		}
		was, now := body[l.From:l.To], Stem(to)
		if l.Md {
			now = strings.ReplaceAll(relative(path.Dir(p), to), " ", "%20")
		} else {
			tail := ""
			if j := strings.IndexAny(was, "#^"); j >= 0 {
				tail = was[j:]
			} else if j := strings.Index(was, "::"); j >= 0 {
				tail = was[j:]
			}
			file := len(was) > 5 && strings.EqualFold(was[:5], "file:")
			if file {
				now = "file:" + relative(path.Dir(p), to)
			} else if !strings.Contains(l.Target, "/") {
				now = path.Base(now)
			}
			now += tail
		}
		body = body[:l.From] + now + body[l.To:]
	}
	return body
}

func relative(dir, to string) string {
	a, b := []string{}, strings.Split(to, "/")
	if dir != "." && dir != "" {
		a = strings.Split(dir, "/")
	}
	for len(a) > 0 && len(b) > 1 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	return strings.Repeat("../", len(a)) + strings.Join(b, "/")
}

// Chunk is a passage of a note.
type Chunk struct {
	Line       int
	Head, Text string
}

// Chunks cuts a note at headings and paragraphs into passages of about 600 characters.
func Chunks(p, body string) []Chunk {
	org := IsOrg(p)
	out, cur, head, start := []Chunk{}, "", "", 0
	flush := func() {
		if t := strings.TrimSpace(cur); t != "" && len(out) < 2000 {
			out = append(out, Chunk{start, head, t})
		}
		cur, start = "", 0
	}
	front, code, prop := false, false, false
	for i, l := range strings.Split(strings.ReplaceAll(body, "\r", ""), "\n") {
		if i == 0 {
			l = strings.TrimPrefix(l, "\ufeff")
			if !org && l == "---" && strings.Contains(body, "\n---") {
				front = true
				continue
			}
		}
		if front {
			front = l != "---" && l != "..."
			continue
		}
		t := strings.TrimSpace(l)
		if org {
			low := strings.ToLower(t)
			if low == ":properties:" {
				prop = true
			}
			if prop {
				prop = low != ":end:"
				continue
			}
			if strings.HasPrefix(low, "#+begin") {
				code = true
			} else if strings.HasPrefix(low, "#+end") {
				code = false
			} else if strings.HasPrefix(t, "#+") {
				continue
			}
		} else if strings.HasPrefix(t, "```") {
			code = !code
		}
		re := reHash
		if org {
			re = reStar
		}
		if x := re.FindStringSubmatch(l); x != nil && !code {
			flush()
			head = clip(strings.TrimSpace(orgTail.ReplaceAllString(x[1], "")), 200)
			continue
		}
		if t == "" && len(cur) > 450 && !code {
			flush()
			continue
		}
		for len(l) > 1000 {
			cut := strings.LastIndexAny(l[:900], ".!?")
			if cut < 300 {
				if cut = strings.LastIndexByte(l[:900], ' '); cut < 300 {
					cut = max(len(clip(l, 900)), 890) - 1
				}
			}
			if start == 0 {
				start = i + 1
			}
			cur += l[:cut+1]
			flush()
			l = strings.TrimSpace(l[cut+1:])
		}
		if start == 0 && t != "" {
			start = i + 1
		}
		cur += l + "\n"
		if len(cur) > 1100 {
			flush()
		}
	}
	flush()
	return out
}
