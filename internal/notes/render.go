package notes

import (
	"fmt"
	"html/template"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	reToken  = regexp.MustCompile("(``[^\n]+?``|`[^`\n]+`)|!?" + `\[\[[^\[\]\n]+(?:\]\[[^\[\]\n]+)?\]\]|!?\[[^\[\]\n]*\]\(<?[^()\n]*(?:\([^()\n]*\)[^()\n]*)*>?\)|https?://[^\s<>"'\x01]+`)
	reMdLink = regexp.MustCompile(`^(!?)\[([^\[\]\n]*)\]\((.*)\)$`)
	reBold   = regexp.MustCompile(`\*\*(\S|\S[^\n]*?\S)\*\*`)
	reUnder  = regexp.MustCompile(`(^|[\s(])__(\S|\S[^\n]*?\S)__`)
	reItalic = regexp.MustCompile(`(^|[\s(>])\*([^\s*]|[^\s*][^*\n]*?[^\s*])\*`)
	reItalU  = regexp.MustCompile(`(^|[\s(>])_([^\s_]|[^\s_][^_\n]*?[^\s_])_`)
	reStrike = regexp.MustCompile(`~~(\S[^~\n]*)~~`)
	reCite   = regexp.MustCompile(`\[(\d{1,2})\]`)
	reItem   = regexp.MustCompile(`^(\s*)(?:([-*+])|(\d{1,6})[.)])\s+(.*)$`)
	reTask   = regexp.MustCompile(`^\[([ xX-])\]\s+(.*)$`)
	reRule   = regexp.MustCompile(`^\s*\|?[\s:|+-]*-{2,}[\s:|+-]*$`)
	reLine   = regexp.MustCompile(`^\s*(?:-\s*){3,}$|^\s*(?:\*\s*){3,}$`)
	reHold   = regexp.MustCompile("\x01(\\d+)\x01")
	orgTail  = regexp.MustCompile(`\s+:[\pL\pN_@#%:]+:\s*$`)
	orgBold  = regexp.MustCompile(`(^|[\s("'{-])\*(\S|\S[^*\n]*?\S)\*($|[\s)"'}.,;:!?-])`)
	orgItal  = regexp.MustCompile(`(^|[\s("'{-])/([^\s/]|[^\s/][^\n]*?[^\s/])/($|[\s)"'}.,;:!?-])`)
	orgHead  = regexp.MustCompile(`^(\*+)\s+(?:(TODO|DONE|NEXT|WAITING|CANCELLED)\s+)?(?:\[#[A-Z]\]\s+)?(.*)$`)
)

// View decides where links lead. A nil function renders plain text.
type View struct {
	Note func(target string) (href string, found bool) // target in comparable form
	Tag  func(tag string) string
	Cite int // numbers in brackets up to Cite become links to #s1, #s2 …
	Dir  string
}

// Slug makes the anchor of a heading.
func Slug(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) {
			return unicode.ToLower(r)
		}
		return '-'
	}, s)
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	return "h-" + strings.Trim(s, "-")
}

// orgToMd rewrites the Org marks that have a Markdown twin.
func orgToMd(s string) string {
	var b strings.Builder
	code, quote, prop := false, false, false
	inline := func(l string) string {
		hold := []string{}
		keep := func(v string) string { hold = append(hold, v); return fmt.Sprintf("\x01%d\x01", len(hold)-1) }
		l = reOrgLit.ReplaceAllStringFunc(l, func(m string) string {
			x := reOrgLit.FindStringSubmatch(m)
			if x[2] != x[4] {
				return m
			}
			return x[1] + keep("`"+strings.ReplaceAll(x[3], "`", "'")+"`")
		})
		l = ReWiki.ReplaceAllStringFunc(l, func(m string) string {
			x := ReWiki.FindStringSubmatch(m)
			if u := strings.TrimSpace(x[1]); strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "mailto:") {
				if x[3] == "" {
					return keep(u)
				}
				return keep("[" + x[3] + "](<" + strings.NewReplacer("<", "%3C", ">", "%3E").Replace(u) + ">)")
			}
			return keep(m)
		})
		l = reURL.ReplaceAllStringFunc(l, keep)
		l = orgBold.ReplaceAllString(l, "$1**$2**$3")
		l = orgItal.ReplaceAllString(l, "$1*$2*$3")
		for i := 0; i < 3 && strings.Contains(l, "\x01"); i++ {
			l = reHold.ReplaceAllStringFunc(l, func(m string) string { n, _ := strconv.Atoi(m[1 : len(m)-1]); return hold[n] })
		}
		return l
	}
	for _, l := range strings.Split(s, "\n") {
		t := strings.TrimSpace(l)
		low := strings.ToLower(t)
		switch {
		case code && strings.HasPrefix(low, "#+end_"):
			code = false
			l = "```"
		case code:
		case strings.HasPrefix(low, "#+begin_src"), strings.HasPrefix(low, "#+begin_example"):
			code = true
			l = "```"
		case strings.HasPrefix(low, "#+begin_quote"):
			quote = true
			continue
		case strings.HasPrefix(low, "#+end_"):
			quote = false
			l = ""
		case low == ":properties:" || low == ":logbook:":
			prop = true
			continue
		case prop:
			prop = low != ":end:"
			continue
		case strings.HasPrefix(t, "#+"), strings.HasPrefix(t, "# "), t == "#":
			continue
		default:
			if x := orgHead.FindStringSubmatch(l); x != nil {
				tags := ""
				if y := orgTail.FindString(x[3]); y != "" {
					x[3] = strings.TrimSuffix(x[3], y)
					for _, v := range strings.FieldsFunc(y, func(r rune) bool { return r == ':' || r == ' ' }) {
						tags += " #" + v
					}
				}
				l = strings.Repeat("#", min(len(x[1]), 6)) + " "
				if x[2] != "" {
					l += "`" + x[2] + "` "
				}
				l += inline(x[3]) + tags
			} else {
				l = inline(l)
			}
			if quote {
				l = "> " + l
			}
		}
		b.WriteString(l + "\n")
	}
	return b.String()
}

// Body returns the text of a note without its header.
func Body(p, s string) string {
	s = strings.ReplaceAll(strings.TrimPrefix(s, "\ufeff"), "\r", "")
	if !IsOrg(p) && strings.HasPrefix(s, "---\n") {
		for _, end := range []string{"\n---\n", "\n...\n"} {
			if _, rest, ok := strings.Cut(s[3:], end); ok {
				return rest
			}
		}
		if strings.HasSuffix(s, "\n---") {
			return ""
		}
	}
	return s
}

// HTML renders a note as safe HTML. Everything from the note is escaped, and pictures become links so that opening a note tells nobody.
func HTML(p, s string, v View) template.HTML {
	s = strings.ReplaceAll(Body(p, s), "\x01", "")
	if IsOrg(p) {
		s = orgToMd(s)
	}
	esc := template.HTMLEscapeString
	external := func(u, text string) string {
		return `<a href="` + esc(u) + `" rel="noopener noreferrer nofollow" target="_blank">` + esc(text) + `</a>`
	}
	note := func(target, text, anchor string) string {
		if v.Note == nil {
			return esc(text)
		}
		href, ok := v.Note(target)
		if href == "" {
			return esc(text)
		}
		if !ok {
			return `<a class="wiki missing" href="` + esc(href) + `" title="No note with this name yet">` + esc(text) + `</a>`
		}
		return `<a class="wiki" href="` + esc(href+anchor) + `">` + esc(text) + `</a>`
	}
	inline := func(t string) string {
		hold := []string{}
		t = reToken.ReplaceAllStringFunc(t, func(m string) string {
			o, tail := "", ""
			switch {
			case m[0] == '`':
				o = "<code>" + esc(strings.TrimSpace(strings.Trim(m, "`"))) + "</code>"
			case ReWiki.MatchString(m):
				x := ReWiki.FindStringSubmatch(m)
				text, anchor := x[2]+x[3], ""
				if text == "" {
					text = strings.TrimPrefix(strings.TrimSpace(x[1]), "file:")
				}
				if _, h, ok := strings.Cut(x[1], "#"); ok && !strings.HasPrefix(h, "^") {
					anchor = "#" + Slug(h)
				}
				if n := Target(v.Dir, x[1]); n != "" {
					o = note(n, text, anchor)
				} else if strings.HasPrefix(strings.TrimSpace(x[1]), "#") {
					o = `<a href="` + esc(anchor) + `">` + esc(text) + `</a>`
				} else {
					o = esc(text)
				}
			case strings.HasPrefix(m, "http"):
				u := strings.TrimRight(m, ".,;:!?")
				if strings.HasSuffix(u, ")") && !strings.Contains(u, "(") {
					u = strings.TrimSuffix(u, ")")
				}
				o, tail = external(u, u), m[len(u):]
			default:
				x := reMdLink.FindStringSubmatch(m)
				if x == nil {
					return m
				}
				u, text := strings.Trim(strings.TrimSpace(x[3]), "<>"), x[2]
				if i := strings.Index(u, ` "`); i > 0 {
					u = u[:i]
				}
				if text == "" {
					text = u
				}
				if x[1] == "!" {
					text = "Picture: " + text
				}
				low := strings.ToLower(u)
				if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "mailto:") {
					o = external(u, text)
				} else if w, h, _ := strings.Cut(u, "#"); IsNote(w) && !reScheme.MatchString(w) {
					if d, err := url.PathUnescape(w); err == nil {
						w = d
					}
					if h != "" {
						h = "#" + Slug(h)
					}
					o = note(Name(Stem(strings.TrimPrefix(path.Join(v.Dir, w), "/"))), text, h)
				} else {
					o = `<span class="file">` + esc(text) + `</span>`
				}
			}
			hold = append(hold, o)
			return fmt.Sprintf("\x01%d\x01", len(hold)-1) + tail
		})
		t = esc(t)
		t = reBold.ReplaceAllString(t, "<strong>$1</strong>")
		t = reUnder.ReplaceAllString(t, "$1<strong>$2</strong>")
		t = reItalic.ReplaceAllString(t, "$1<em>$2</em>")
		t = reItalU.ReplaceAllString(t, "$1<em>$2</em>")
		t = reStrike.ReplaceAllString(t, "<del>$1</del>")
		t = reTag.ReplaceAllStringFunc(t, func(m string) string {
			x := reTag.FindStringSubmatch(m)
			g := strings.Trim(strings.ToLower(x[2]), "/-")
			if strings.IndexFunc(g, unicode.IsLetter) < 0 {
				return m
			}
			if v.Tag == nil {
				return x[1] + `<span class="tg">#` + x[2] + `</span>`
			}
			return x[1] + `<a class="tg" href="` + esc(v.Tag(g)) + `">#` + x[2] + `</a>`
		})
		t = reCite.ReplaceAllStringFunc(t, func(m string) string {
			if k, _ := strconv.Atoi(m[1 : len(m)-1]); k >= 1 && k <= v.Cite {
				return fmt.Sprintf(`<a class="cite" href="#s%d">%d</a>`, k, k)
			}
			return m
		})
		return reHold.ReplaceAllStringFunc(t, func(m string) string {
			n, _ := strconv.Atoi(m[1 : len(m)-1])
			if n < len(hold) {
				return hold[n]
			}
			return ""
		})
	}
	type level struct {
		indent int
		kind   string
	}
	var b strings.Builder
	stack, para := []level{}, []string{}
	endPara := func() {
		if len(para) > 0 {
			b.WriteString("<p>" + strings.Join(para, "<br>") + "</p>")
			para = para[:0]
		}
	}
	unwind := func(to int) {
		for len(stack) > to {
			b.WriteString("</li></" + stack[len(stack)-1].kind + ">")
			stack = stack[:len(stack)-1]
		}
	}
	cells := func(l, tag string) string {
		var o strings.Builder
		for _, c := range strings.Split(strings.Trim(strings.TrimSpace(l), "|"), "|") {
			o.WriteString("<" + tag + ">" + inline(strings.TrimSpace(c)) + "</" + tag + ">")
		}
		return "<tr>" + o.String() + "</tr>"
	}
	ls := strings.Split(s, "\n")
	for i := 0; i < len(ls); i++ {
		l := strings.ReplaceAll(ls[i], "\t", "    ")
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			f := t[:3]
			endPara()
			unwind(0)
			b.WriteString("<pre><code>")
			for i++; i < len(ls) && !strings.HasPrefix(strings.TrimSpace(ls[i]), f); i++ {
				b.WriteString(esc(ls[i]) + "\n")
			}
			b.WriteString("</code></pre>")
			continue
		}
		if t == "" {
			endPara()
			// a list goes on when the next filled line is still a list item or indented
			j := i + 1
			for j < len(ls) && strings.TrimSpace(ls[j]) == "" {
				j++
			}
			if j >= len(ls) || (reItem.FindString(ls[j]) == "" && !strings.HasPrefix(ls[j], "  ") && !strings.HasPrefix(ls[j], "\t")) {
				unwind(0)
			}
			i = j - 1
			continue
		}
		if strings.Contains(t, "|") && i+1 < len(ls) && strings.Contains(ls[i+1], "|") && reRule.MatchString(ls[i+1]) {
			endPara()
			unwind(0)
			b.WriteString(`<div class="scroll"><table>` + cells(l, "th"))
			for i += 2; i < len(ls) && strings.Contains(ls[i], "|"); i++ {
				if !reRule.MatchString(ls[i]) {
					b.WriteString(cells(ls[i], "td"))
				}
			}
			b.WriteString("</table></div>")
			i--
			continue
		}
		if reLine.MatchString(t) {
			endPara()
			unwind(0)
			b.WriteString("<hr>")
			continue
		}
		if m := reHead6.FindStringSubmatch(t); m != nil && !strings.HasPrefix(l, "    ") {
			endPara()
			unwind(0)
			h := strconv.Itoa(min(len(m[1])+1, 6))
			b.WriteString("<h" + h + ` id="` + esc(Slug(m[2])) + `">` + inline(m[2]) + "</h" + h + ">")
			continue
		}
		if m := reItem.FindStringSubmatch(l); m != nil {
			endPara()
			in, kind := len(m[1]), "ul"
			if m[3] != "" {
				kind = "ol"
			}
			for len(stack) > 0 && in < stack[len(stack)-1].indent {
				unwind(len(stack) - 1)
			}
			switch {
			case len(stack) == 0 || (in > stack[len(stack)-1].indent+1 && len(stack) < 12):
				if len(stack) == 0 && in > 0 {
					in = 0
				}
				b.WriteString("<" + kind + ">")
				stack = append(stack, level{in, kind})
			case stack[len(stack)-1].kind != kind:
				unwind(len(stack) - 1)
				b.WriteString("<" + kind + ">")
				stack = append(stack, level{in, kind})
			default:
				b.WriteString("</li>")
			}
			text := m[4]
			if x := reTask.FindStringSubmatch(text); x != nil {
				mark, c := " ", "todo"
				if x[1] != " " {
					mark, c = "✓", "todo done"
				}
				if x[1] == "-" {
					mark = "–"
				}
				b.WriteString(`<li class="` + c + `"><i aria-hidden="true">` + mark + `</i>` + inline(x[2]))
			} else if m[3] != "" {
				b.WriteString(`<li value="` + m[3] + `">` + inline(text))
			} else {
				b.WriteString("<li>" + inline(text))
			}
			continue
		}
		if len(stack) > 0 && strings.HasPrefix(l, "  ") {
			b.WriteString("<br>" + inline(t))
			continue
		}
		unwind(0)
		if q, ok := strings.CutPrefix(t, ">"); ok {
			endPara()
			qs := []string{inline(strings.TrimSpace(q))}
			for ; i+1 < len(ls) && strings.HasPrefix(strings.TrimSpace(ls[i+1]), ">"); i++ {
				qs = append(qs, inline(strings.TrimSpace(strings.TrimSpace(ls[i+1])[1:])))
			}
			b.WriteString("<blockquote>" + strings.Join(qs, "<br>") + "</blockquote>")
			continue
		}
		para = append(para, inline(t))
	}
	endPara()
	unwind(0)
	return template.HTML(b.String())
}

var reHead6 = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*$`)

// Plain removes the marks of a passage for display.
func Plain(s string) string {
	s = ReWiki.ReplaceAllStringFunc(s, func(m string) string {
		x := ReWiki.FindStringSubmatch(m)
		if x[2]+x[3] != "" {
			return x[2] + x[3]
		}
		return strings.TrimPrefix(x[1], "file:")
	})
	s = rePlainLink.ReplaceAllString(s, "$1")
	return rePlain.ReplaceAllString(s, "")
}

var (
	rePlainLink = regexp.MustCompile(`!?\[([^\[\]\n]+)\]\([^()\n]*\)`)
	rePlain     = regexp.MustCompile("(?m)^(?:#{1,6}|>|\\*+)\\s+|^\\s*[-+*]\\s+(?:\\[[ xX-]\\]\\s+)?|\\*\\*|`")
)

var (
	reBullet = regexp.MustCompile(`^\s*(?:[-+*]|\d{1,3}[.)])\s`)
	reBlank  = regexp.MustCompile(`^[\s|:+-]+$`)
	reLight  = regexp.MustCompile(`(^|[\s(|])[*/]([^\s*/][^*/\n]{0,200}?)[*/]($|[\s).,:;!?|])`)
)

// Flat puts a passage on one line for an excerpt. List items and table cells keep a mark between them.
func Flat(s string) string {
	var b strings.Builder
	for _, l := range strings.Split(s, "\n") {
		item := reBullet.MatchString(l)
		t := strings.TrimSpace(l)
		if reBlank.MatchString(t) {
			continue
		}
		if len(t) > 1 && t[0] == '|' {
			item = true
			cells := []string{}
			for _, c := range strings.Split(strings.Trim(Plain(t), "|"), "|") {
				if c = strings.TrimSpace(c); c != "" {
					cells = append(cells, c)
				}
			}
			t = strings.Join(cells, ", ")
		}
		t = strings.Join(strings.Fields(reLight.ReplaceAllString(Plain(t), "$1$2$3")), " ")
		if t == "" {
			continue
		}
		if b.Len() > 0 {
			if item {
				b.WriteString(" ·")
			}
			b.WriteByte(' ')
		}
		b.WriteString(t)
	}
	return b.String()
}
