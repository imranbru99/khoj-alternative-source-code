package app

import (
	"cmp"
	"fmt"
	"html/template"
	"math"
	"slices"
	"strings"

	"github.com/imranbru99/khoj-alternative-source-code/internal/notes"
	"github.com/imranbru99/khoj-alternative-source-code/internal/platform"
)

type point struct {
	id     int64
	title  string
	group  string
	x, y   float64
	degree int
	linked []int
}

// chart draws the notes and their links. The drawing is made on the server and works without scripts.
func (s *service) chart(c *ctx) error {
	w := me(c)
	b, err := s.book(w)
	if err != nil {
		return err
	}
	f := filter{Folder: strings.Trim(c.F("folder"), "/"), Tag: c.F("tag")}
	cond, args := f.sql()
	ns, err := s.a.DB.All("SELECT n.id,n.title,n.path FROM notes n WHERE n.workspace_id=? AND n.user_id=? AND n.deleted_at=0"+cond+" ORDER BY n.id LIMIT 20000", append([]any{w.ws, w.uid}, args...)...)
	if err != nil {
		return err
	}
	ls, err := s.a.DB.All("SELECT DISTINCT l.note_id,l.target FROM links l JOIN notes n ON n.id=l.note_id WHERE n.workspace_id=? AND n.user_id=? AND n.deleted_at=0", w.ws, w.uid)
	if err != nil {
		return err
	}
	degree, edges, have := map[int64]int{}, map[[2]int64]bool{}, map[int64]bool{}
	for _, n := range ns {
		have[n.I("id")] = true
	}
	for _, l := range ls {
		x, y := l.I("note_id"), b.find(l.S("target")).ID
		if x > y {
			x, y = y, x
		}
		if x == y || !have[x] || !have[y] || edges[[2]int64{x, y}] {
			continue
		}
		edges[[2]int64{x, y}] = true
		degree[x]++
		degree[y]++
	}
	slices.SortFunc(ns, func(a, b Row) int {
		return cmp.Or(cmp.Compare(degree[b.I("id")], degree[a.I("id")]), cmp.Compare(a.I("id"), b.I("id")))
	})
	total, alone := len(ns), 0
	for _, n := range ns {
		if degree[n.I("id")] == 0 {
			alone++
		}
	}
	if len(ns) > 160 {
		ns = ns[:160]
	}
	ds, pos := make([]point, len(ns)), map[int64]int{}
	for i, n := range ns {
		g, _, ok := strings.Cut(n.S("path"), "/")
		if !ok {
			g = ""
		}
		ds[i] = point{id: n.I("id"), title: n.S("title"), group: g, degree: degree[n.I("id")]}
		pos[n.I("id")] = i
	}
	for e := range edges {
		x, ok1 := pos[e[0]]
		y, ok2 := pos[e[1]]
		if ok1 && ok2 {
			ds[x].linked = append(ds[x].linked, y)
		}
	}
	for i := range ds {
		slices.Sort(ds[i].linked) // the same notes always give the same drawing
	}
	place(ds)
	return c.Render("map", Row{"Title": "Map", "Svg": draw(ds), "Total": total, "Shown": len(ds), "Alone": alone, "Edges": len(edges), "Folder": f.Folder, "Tag": f.Tag})
}

const mapW, mapH = 1200.0, 760.0

// place pushes notes apart and pulls linked ones together.
func place(ds []point) {
	n := float64(len(ds))
	if n == 0 {
		return
	}
	for i := range ds {
		a, r := float64(i)*2.39996, 34*math.Sqrt(float64(i))
		ds[i].x, ds[i].y = r*math.Cos(a), r*math.Sin(a)
	}
	k := math.Sqrt(mapW * mapH / n)
	fx, fy := make([]float64, len(ds)), make([]float64, len(ds))
	for step := 0; step < 260; step++ {
		heat := 60 * (1 - float64(step)/260)
		for i := range ds {
			fx[i], fy[i] = -ds[i].x*.045, -ds[i].y*.09
		}
		for i := range ds {
			for j := i + 1; j < len(ds); j++ {
				dx, dy := ds[i].x-ds[j].x, ds[i].y-ds[j].y
				d2 := max(dx*dx+dy*dy, 1)
				f := k * k * .5 / d2
				fx[i], fy[i], fx[j], fy[j] = fx[i]+dx*f, fy[i]+dy*f, fx[j]-dx*f, fy[j]-dy*f
			}
			for _, j := range ds[i].linked {
				dx, dy := ds[i].x-ds[j].x, ds[i].y-ds[j].y
				f := math.Sqrt(dx*dx+dy*dy) / k * .55
				fx[i], fy[i], fx[j], fy[j] = fx[i]-dx*f, fy[i]-dy*f, fx[j]+dx*f, fy[j]+dy*f
			}
		}
		for i := range ds {
			l := math.Hypot(fx[i], fy[i])
			if l > 0 {
				m := min(l, heat) / l
				ds[i].x += fx[i] * m
				ds[i].y += fy[i] * m
			}
		}
	}
	x0, x1, y0, y1 := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
	for _, d := range ds {
		x0, x1, y0, y1 = min(x0, d.x), max(x1, d.x), min(y0, d.y), max(y1, d.y)
	}
	for i := range ds {
		ds[i].x = 110 + (ds[i].x-x0)/max(1, x1-x0)*(mapW-220)
		ds[i].y = 40 + (ds[i].y-y0)/max(1, y1-y0)*(mapH-90)
	}
}

func draw(ds []point) template.HTML {
	groups := []string{}
	for _, d := range ds {
		if !slices.Contains(groups, d.group) {
			groups = append(groups, d.group)
		}
	}
	slices.Sort(groups)
	esc := template.HTMLEscapeString
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="web" viewBox="0 0 %.0f %.0f" role="img" aria-label="Map of %d notes">`, mapW, mapH, len(ds))
	for _, d := range ds {
		for _, j := range d.linked {
			fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f"/>`, d.x, d.y, ds[j].x, ds[j].y)
		}
	}
	type box struct{ x0, y0, x1, y1 float64 }
	used := []box{}
	for _, d := range ds {
		r := 5 + 2.4*math.Sqrt(float64(d.degree))
		used = append(used, box{d.x - r, d.y - r, d.x + r, d.y + r})
	}
	for _, d := range ds {
		r := 5 + 2.4*math.Sqrt(float64(d.degree))
		fmt.Fprintf(&b, `<a href="/app/notes/%d"><title>%s</title><circle class="g%d" cx="%.1f" cy="%.1f" r="%.1f"/>`, d.id, esc(d.title), min(slices.Index(groups, d.group), 11), d.x, d.y, r)
		label := platform.Trunc(26, d.title)
		wide := float64(len([]rune(label))) * 7.4
		// a label is drawn only where it covers nothing; the title stays available when pointing at the note
		for _, dy := range []float64{r + 15, -r - 6, r + 29} {
			t := box{d.x - wide/2, d.y + dy - 12, d.x + wide/2, d.y + dy + 3}
			if t.x0 < 2 || t.x1 > mapW-2 || t.y0 < 2 || t.y1 > mapH-2 || slices.ContainsFunc(used, func(u box) bool { return t.x0 < u.x1 && u.x0 < t.x1 && t.y0 < u.y1 && u.y0 < t.y1 }) {
				continue
			}
			used = append(used, t)
			fmt.Fprintf(&b, `<text x="%.1f" y="%.1f">%s</text>`, d.x, d.y+dy, esc(label))
			break
		}
		b.WriteString("</a>")
	}
	b.WriteString("</svg>")
	if len(groups) > 1 {
		b.WriteString(`<p class="legend">`)
		for i, g := range groups {
			name := g
			if g == "" {
				name = "No folder"
			}
			if i < 12 && notes.CheckFolder(g) == nil {
				fmt.Fprintf(&b, `<span><i class="g%d"></i>%s</span>`, i, esc(name))
			}
		}
		b.WriteString("</p>")
	}
	return template.HTML(b.String())
}
