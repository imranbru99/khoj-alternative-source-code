package notes

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCheckPath(t *testing.T) {
	for _, p := range []string{"a.md", "Daily/2026-12-25.md", "Ideen/Über Brot.org", "x/y/z.markdown", "日本/メモ.md"} {
		if err := CheckPath(p); err != nil {
			t.Errorf("%s refused: %v", p, err)
		}
	}
	for _, p := range []string{"", "/a.md", "../a.md", "a/../b.md", "a//b.md", "a/", "./a.md", ".git/a.md", "a/.x.md", `a\b.md`, `C:\a.md`, "c:a.md", "a\x00.md", "a\n.md", "con.md", "x/NUL.md", "aux .md", "a.txt", "a", ".md", "a /b.md", "a./b.md", "a/ b.md", "a?.md", "\u202egnp.md", strings.Repeat("a", 240) + ".md", strings.Repeat("a/", 13) + "b.md", "a\xff.md"} {
		if CheckPath(p) == nil {
			t.Errorf("%q accepted", p)
		}
	}
	c := ConflictPath("Über/"+strings.Repeat("ü", 110)+".md", `la/pt"op`, time.Date(2026, 12, 25, 9, 5, 0, 0, time.UTC), 1)
	if CheckPath(c) != nil || !strings.Contains(c, "(conflict, la pt op, 2026-12-25 09.05.00).md") {
		t.Error(c, CheckPath(c))
	}
	if n := SafeName(" a/b: [c]? "); n != "a b c" {
		t.Error(n)
	}
	if n := SafeName("con"); CheckPath(n+".md") != nil {
		t.Error(n)
	}
}

func targets(d Doc) string {
	o := []string{}
	for _, l := range d.Links {
		o = append(o, l.Target)
	}
	return strings.Join(o, ",")
}

func TestParse(t *testing.T) {
	body := "---\ntitle: \"Rye bread\"\ntags: [Baking, food/bread]\naliases:\n  - Roggenbrot\ndate: 2025-03-02\n---\n# Other\nSee [[Levain#Feeding|my levain]] and [x](../b%20c.md) #todo, not `[[code]] #no`.\n```\n[[fenced]] #fenced\n```\nIssue #12 and https://x.y/#frag [[https://a.b]]\n"
	d := Parse("Bread/rye.md", body)
	if d.Title != "Rye bread" || d.Day != "2025-03-02" || !slices.Equal(d.Tags, []string{"baking", "food/bread", "todo"}) || !slices.Equal(d.Aliases, []string{"Roggenbrot"}) || targets(d) != "levain,b c" {
		t.Errorf("%+v %s", d, targets(d))
	}
	if d.Links[0].Line != 9 || len(d.Mask) != len(body) || strings.Contains(d.Mask, "code") || strings.Contains(d.Mask, "Levain") {
		t.Error(d.Links, d.Mask)
	}
	o := Parse("a.org", "#+title: Garden\n#+filetags: :green:home:\n* TODO Beds :spring:\n:PROPERTIES:\n:ID: [[x]]\n:END:\nsee [[file:soil.org][the soil]] and [[id:1-2][n]] =[[lit]]=\n#+begin_src go\n[[no]]\n#+end_src\n")
	if o.Title != "Garden" || !slices.Equal(o.Tags, []string{"green", "home", "spring"}) || targets(o) != "soil" {
		t.Errorf("%+v %s", o, targets(o))
	}
	if d := Parse("Daily/2026-01-02.md", "no heading"); d.Title != "2026-01-02" || d.Day != "2026-01-02" {
		t.Errorf("%+v", d)
	}
	if d := Parse("x.md", "---\nnot a header"); d.Title != "x" {
		t.Errorf("%+v", d)
	}
}

func TestMention(t *testing.T) {
	d := Parse("a.md", "The [[Rye bread]] page.\nI love rye  bread, not strye bread.\n")
	f, to, line := Mention(d.Mask, []string{"rye bread"})
	if line != 2 || d.Mask[f:to] != "rye  bread" {
		t.Error(f, to, line)
	}
	if f, _, _ := Mention("brown ryebread", []string{"rye"}); f != -1 {
		t.Error("part of a word matched")
	}
	if f, to, _ := Mention("Das Brötchen, ja", []string{"brötchen"}); f != 4 || to != 13 {
		t.Error(f, to)
	}
}

func TestRelink(t *testing.T) {
	old := map[string]bool{"old": true, "dir/old": true}
	for _, c := range [][3]string{
		{"x.md", "a [[Old]] b [[old#Part|text]] `[[Old]]` [[Older]] [[dir/Old]]", "a [[new name]] b [[new name#Part|text]] `[[Old]]` [[Older]] [[to/new name]]"},
		{"dir/x.md", "[t](old.md#h) and [u](y.md)", "[t](../to/new%20name.md#h) and [u](y.md)"},
		{"x.org", "[[file:old.org][t]] [[old]]", "[[file:to/new name.md][t]] [[new name]]"},
	} {
		if got := Relink(c[0], c[1], old, "to/new name.md"); got != c[2] {
			t.Errorf("%s", got)
		}
	}
}

func TestHTML(t *testing.T) {
	v := View{Note: func(s string) (string, bool) { return "/n/" + s, s != "gone" }, Tag: func(s string) string { return "/t?tag=" + s }, Cite: 2, Dir: "d"}
	for in, want := range map[string]string{
		"# A <b>":                            `<h2 id="h-a-b">A &lt;b&gt;</h2>`,
		"**[[One|x]]** *y* __z__":            `<p><strong><a class="wiki" href="/n/one">x</a></strong> <em>y</em> <strong>z</strong></p>`,
		"[[Gone]]":                           `<p><a class="wiki missing" href="/n/gone" title="No note with this name yet">Gone</a></p>`,
		"- a\n  - b\n- c":                    `<ul><li>a<ul><li>b</li></ul></li><li>c</li></ul>`,
		"- [ ] a\n- [x] b":                   `<ul><li class="todo"><i aria-hidden="true"> </i>a</li><li class="todo done"><i aria-hidden="true">✓</i>b</li></ul>`,
		"[x](javascript:alert(1))":           `<p><span class="file">x</span></p>`,
		"![p](https://e.x/a.png)":            `<p><a href="https://e.x/a.png" rel="noopener noreferrer nofollow" target="_blank">Picture: p</a></p>`,
		`<img src=x onerror=alert(1)>`:       `<p>&lt;img src=x onerror=alert(1)&gt;</p>`,
		`[a](https://x.y/"onclick="z)`:       `<p><a href="https://x.y/&#34;onclick=&#34;z" rel="noopener noreferrer nofollow" target="_blank">a</a></p>`,
		"so [1] and [3]":                     `<p>so <a class="cite" href="#s1">1</a> and [3]</p>`,
		"see [r](../e/f.md) `[[c]]`":         `<p>see <a class="wiki" href="/n/e/f">r</a> <code>[[c]]</code></p>`,
		"see #Rye, #12":                      `<p>see <a class="tg" href="/t?tag=rye">#Rye</a>, #12</p>`,
		"|a|b|\n|-|--|\n|1|[[Two]]|":         `<div class="scroll"><table><tr><th>a</th><th>b</th></tr><tr><td>1</td><td><a class="wiki" href="/n/two">Two</a></td></tr></table></div>`,
		"```\n<x> [[y]]\n```":                "<pre><code>&lt;x&gt; [[y]]\n</code></pre>",
		"---\ntitle: q\n---\nhello\x010\x01": "<p>hello0</p>",
	} {
		if got := string(HTML("d/x.md", in, v)); got != want {
			t.Errorf("%q\n got %s\nwant %s", in, got, want)
		}
	}
	got := string(HTML("x.org", "#+title: t\n* DONE Soil :a:\n/new/ *bold* =co[[d]]e= [[https://x.y/a/b/][s]] [[Two][w]]\n- one\n#+begin_src c\n*p\n#+end_src\n", v))
	want := `<h2 id="h-done-soil-a"><code>DONE</code> Soil <a class="tg" href="/t?tag=a">#a</a></h2><p><em>new</em> <strong>bold</strong> <code>co[[d]]e</code> <a href="https://x.y/a/b/" rel="noopener noreferrer nofollow" target="_blank">s</a> <a class="wiki" href="/n/two">w</a></p><ul><li>one</li></ul><pre><code>*p` + "\n</code></pre>"
	if got != want {
		t.Errorf("org\n got %s\nwant %s", got, want)
	}
	if got := string(HTML("x.md", "[[Secret plan|a]] #t", View{})); got != `<p>a <span class="tg">#t</span></p>` {
		t.Error(got)
	}
}

func TestChunks(t *testing.T) {
	cs := Chunks("a.md", "---\nt: 1\n---\nintro\n\n## Head\n"+strings.Repeat("One sentence here. ", 120)+"\n\n## Two\nend")
	if len(cs) < 4 || cs[0].Line != 4 || cs[0].Text != "intro" || cs[1].Head != "Head" || cs[len(cs)-1].Head != "Two" || cs[len(cs)-1].Line != 10 {
		t.Errorf("%d %+v", len(cs), cs[len(cs)-1])
	}
	for _, c := range cs {
		if len(c.Text) > 1200 {
			t.Error("too long", len(c.Text))
		}
	}
	if len(Chunks("a.md", "")) != 0 {
		t.Error("empty note has chunks")
	}
}

func FuzzHTML(f *testing.F) {
	f.Add("a.md", "- [[a|b]] **c** `d`\n  1. x\n|a|\n|--|")
	f.Add("a.org", "* TODO x :a:\n/it/ =c= [[b][d]]")
	f.Fuzz(func(t *testing.T, p, s string) {
		d := Parse(p, s)
		if len(d.Mask) != len(s) {
			t.Fatal("mask length")
		}
		Chunks(p, s)
		out := strings.ToLower(string(HTML(p, s, View{Note: func(x string) (string, bool) { return "/n?q=x", true }})))
		if strings.Contains(out, "<script") || strings.Contains(out, "<img") || strings.Contains(out, `href="javascript`) {
			t.Fatal(out)
		}
	})
}

// Large or hostile notes must not block the server.
func TestSpeed(t *testing.T) {
	for _, p := range []string{"\n", " ", "[[", "[[a]] ", "[a](", "[a](b.md) ", "**", "*a ", "`", "`a` ", "#a ", "- a\n", "  - a\n", ">", "> a\n", "|a|\n|--|\n", "http://a ", "~~", "_a", "/a/ ", "=a", "\t", "a", "a. ", "---\n", "* a :b:\n", "```\n", "(", "<", "[1] ", "1. a\n    ", "#+begin_src\n", ":properties:\n"} {
		body := strings.Repeat(p, MaxSize/len(p))
		for _, name := range []string{"a.md", "a.org"} {
			at := time.Now()
			d := Parse(name, body)
			a := time.Since(at)
			HTML(name, body, View{Note: func(string) (string, bool) { return "/x", true }, Cite: 3})
			b := time.Since(at)
			Chunks(name, body)
			Mention(d.Mask, []string{"some name"})
			if c := time.Since(at); c > 3*time.Second {
				t.Errorf("%q in %s: parse %v, render %v, all %v", p, name, a, b, c)
			}
		}
	}
}

func TestFlat(t *testing.T) {
	for in, want := range map[string]string{
		"- a [[B|c]]\n- [ ] d":                    "a c · d",
		"| Part | Amount |\n|---|---|\n| x | 2 |": "Part, Amount · x, 2",
		"- *pão de centeio*: rye":                 "pão de centeio: rye",
		"only /18 °C/ here, 1/2 and a/b/c":        "only 18 °C here, 1/2 and a/b/c",
		"**bold** and 2 * 3 * 4":                  "bold and 2 * 3 * 4",
	} {
		if got := Flat(in); got != want {
			t.Errorf("Flat(%q) = %q, want %q", in, got, want)
		}
	}
}
