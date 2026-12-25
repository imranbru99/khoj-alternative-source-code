package app

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/imranbru99/khoj-alternative-source-code/internal/platform"
)

type sample struct {
	path string
	days int // how long ago it was written
	body string
}

// {{-7}} becomes the date seven days ago.
var samples = []sample{
	{"Bread/Levain.md", 410, "---\ntags: [baking, bread]\naliases: [sourdough starter]\n---\n# Levain\n\nA mix of flour and water with wild yeast. Mine is half rye, half wheat.\n\n## Feeding\n\nOne part starter, five parts water, five parts flour. In winter it needs nine hours at 21 °C, in summer five. It is ready when a spoonful floats.\n\n## When it sulks\n\n- Smells of nail polish: it is hungry. Feed it twice a day.\n- Grey water on top: pour it off, feed, wait.\n\nUsed in [[Rye loaf]] and [[Focaccia]].\n"},
	{"Bread/Rye loaf.md", 366, "---\ntags: [baking, bread, recipe]\n---\n# Rye loaf\n\nThe one that worked, after four bricks.\n\n| Part | Amount |\n|---|---|\n| [[Levain]] | 200 g |\n| Rye flour | 400 g |\n| Water, 40 °C | 340 g |\n| Salt | 9 g |\n\n1. Mix everything. It is a paste, not a dough.\n2. Rest for 90 minutes at 28 °C, until small holes show on top.\n3. Bake 15 minutes at 250 °C, then 45 minutes at 200 °C.\n4. Wait a day before cutting. Really.\n\n> The crust sings when it cools. Listen.\n\nSee the log in [[Baking log]].\n"},
	{"Bread/Focaccia.md", 200, "---\ntags: [baking, recipe]\n---\n# Focaccia\n\nVery wet dough, 80 percent water, one night in the fridge. Olive oil below and above. Good with rosemary from the [[Balcony]].\n\nThe [[Levain]] version tastes better than the one with yeast, but it needs three more hours.\n"},
	{"Bread/Baking log.org", 3, "#+title: Baking log\n#+filetags: :baking:log:\n\n* Loaves\n| Date | Bread | Note |\n|------+-------+------|\n| {{-30}} | [[Rye loaf]] | Cracked at the side, oven too dry |\n| {{-12}} | [[Rye loaf][Rye]] | Steam for 10 minutes. Best crust so far |\n| {{-3}} | [[Focaccia]] | Too salty |\n\n* Starter\nThe sourdough starter was slow this month. The kitchen has only /18 °C/ in the morning.\n\n* Ideas\n** TODO Try roasted barley\n** DONE Buy a second tin\n"},
	{"Garden/Balcony.md", 150, "---\ntags: [garden]\n---\n# Balcony\n\nFaces south-west, windy, 4.2 square metres.\n\n- [x] Rosemary, thyme and sage in the long box\n- [x] Mesh against pigeons\n- [ ] Rain barrel, 50 litres, needs a permit from the house\n- [ ] Ask Tomasz for tomato seedlings\n\nWhat grows here is written down in [[Tomatoes]] and [[Herbs in winter]].\n"},
	{"Garden/Tomatoes.md", 95, "---\ntags: [garden]\n---\n# Tomatoes\n\n**Black cherry** was the winner: 3.1 kg from two plants. Water in the morning, never on the leaves.\n\nThe [[Balcony]] is too windy for tall kinds. Next year only bush tomatoes, and rye straw as mulch.\n"},
	{"Reading/The Overstory.md", 60, "---\ntags: [reading, trees]\ndate: {{-60}}\n---\n# The Overstory\n\nBy: Richard Powers\n\n## What it says\n\nNine people whose lives are bent by trees. Trees talk to each other through roots and air, slowly.\n\n## What I think\n\nThe first part is the best. Each chapter could be a book. It made me look up at the plane trees on the way to work.\n\n## Related\n\n- [[Slow things]]\n- [[Tomatoes]], in a small way\n"},
	{"Reading/A Time of Gifts.md", 30, "---\ntags: [reading, travel]\n---\n# A Time of Gifts\n\nBy: Patrick Leigh Fermor. Walking from Holland to Constantinople in 1933, written forty years later from notebooks and memory.\n\nHe lost his first diary in Munich, with his rucksack. It made me set up a second copy of these notes the same evening. See [[Where my notes live]].\n\n- What stays when the notes are gone?\n- For the [[Lisbon trip]]: write every evening, even three lines.\n"},
	{"Ideas/Slow things.md", 45, "---\ntags: [idea]\n---\n# Slow things\n\nThings that only work when you do not hurry them:\n\n- [[Levain]]\n- Trees, see [[The Overstory]]\n- Learning Portuguese, see [[Portuguese]]\n- Friendship\n\nThe common point is not patience. It is that *checking* does not help. You feed it, and you leave.\n"},
	{"Ideas/Newsletter about slow things.md", 6, "# Newsletter about slow things\n\nOne letter a month, one [[Slow things|slow thing]] each. No tracking, no archive wall. #idea #writing\n\nFirst three: bread, letters, plane trees. The bread one can start from the Rye loaf story with the four bricks.\n\nWho would read this? Ask [[Mira]] and Tomasz.\n"},
	{"Trips/Lisbon trip.md", 20, "---\ntags: [travel, lisbon]\n---\n# Lisbon trip\n\nMarch, nine days. Night train to Paris, then on by day.\n\n## Fixed\n\n- Room in Graça from the 14th, paid\n- Tile museum is closed on Mondays\n\n## Open\n\n- [ ] Seat for the train from Hendaye\n- [ ] Lunch with [[Mira]]'s aunt in Almada\n- [ ] Ask about a baking class. She knows someone\n\nWords to learn first are in [[Portuguese]].\n"},
	{"Trips/Portuguese.md", 25, "---\ntags: [lisbon, language]\n---\n# Portuguese\n\nTen minutes a day, on the tram.\n\n- *pão de centeio*: rye bread\n- *fermento natural*: sourdough starter\n- *Faz favor*: gets you served\n\nThe nasal sounds are hard. [[Mira]] says: smile and say it through the nose.\n"},
	{"People/Mira.md", 80, "---\ntags: [people]\naliases: [Mira Sousa]\n---\n# Mira\n\nWe share an office on Tuesdays. Birthday on 2 May. Grew up in Setúbal.\n\nLikes: long walks, dark chocolate, honest feedback. Does not like: phone calls before ten.\n\nShe lent me [[A Time of Gifts]].\n"},
	{"Work/Harbour study.md", 40, "---\ntags: [work, harbour]\n---\n# Harbour study\n\nQuestion of the city: should the old warehouses become flats or workshops?\n\n## What we know\n\n- 14 warehouses, 9 of them dry enough to use\n- The ground floor floods about every six years, last time in 2023\n- 31 small firms asked for workshops, see [[Meeting with the harbour office]]\n\n## My view so far\n\nWorkshops below, flats above. The noise is the open point.\n"},
	{"Work/Meeting with the harbour office.md", 14, "---\ntags: [work, harbour, meeting]\ndate: {{-14}}\n---\n# Meeting with the harbour office\n\nWith: Ines Falk, Tomasz\n\n## Decided\n\n- The noise report is due on 20 January\n- Ground floors stay free of flats because of the floods\n\n## Open\n\n- [ ] Who pays for the flood gates?\n- [ ] Numbers from the 31 firms\n\nBack to [[Harbour study]].\n"},
	{"Work/Where my notes live.md", 28, "---\ntags: [tools]\n---\n# Where my notes live\n\nOne folder of plain files. The laptop, the desk at work and the server hold the same copy.\n\n```\npostil sync -dir ~/Notes -watch 5s\n```\n\nIf two of them change one note, both texts stay. I read them next to each other and decide.\n"},
	{"Daily/{{-1}}.md", 1, "# Yesterday's page\n\n- 08:10 Fed the [[Levain]]. It doubled in seven hours, better than last week.\n- 13:30 Lunch with Tomasz. He has tomato seedlings for me in April.\n- 21:05 Read twenty pages. Plane trees again. [[The Overstory]] does not let go. #trees\n"},
	{"Daily/{{-7}}.md", 7, "# A grey day\n\n- 09:20 Noise report: the saw mill is the loudest, 71 decibels at the fence. For the [[Harbour study]].\n- 18:40 First idea for a [[Newsletter about slow things]].\n"},
	{"Daily/{{y1}}.md", 365, "# Snow\n\n- 07:50 First snow on the [[Balcony]]. The sage looks fine, the thyme does not.\n- 16:00 Baked with [[Mira]]. Our Rye loaf was a brick, number three. We ate it anyway.\n- 22:15 Wish for next year: write down more of these days.\n"},
	{"Daily/{{y3}}.md", 1096, "# Moving day\n\n- 11:00 The new flat smells of paint. South-west balcony, windy.\n- 19:30 Found the old sourdough jar in a box marked “cables”. Threw it out. I will start a new one.\n"},
}

var reDays = regexp.MustCompile(`\{\{(-\d+|y\d+)\}\}`)

// Seed fills the demo workspace. The dates are counted from today.
func Seed(a *platform.App, ws, owner int64) error {
	s := &service{a: a, busy: map[int64]bool{}}
	now := time.Now().UTC()
	dates := func(t string) string {
		return reDays.ReplaceAllStringFunc(t, func(m string) string {
			m = strings.Trim(m, "{}")
			n, _ := strconv.Atoi(strings.TrimLeft(m, "y-"))
			if m[0] == 'y' {
				return now.AddDate(-n, 0, 0).Format("2006-01-02")
			}
			return now.AddDate(0, 0, -n).Format("2006-01-02")
		})
	}
	for _, r := range starterTemplates {
		x := Row{"workspace_id": ws, "created_by": owner, "created_at": platform.Now()}
		for k, v := range r {
			x[k] = v
		}
		if _, err := a.DB.Insert("templates", x); err != nil {
			return err
		}
	}
	for _, v := range [][3]string{{"sourdough", "levain, starter", "Bread that rises without bought yeast"}, {"harbour", "port, docks", "The area of the old warehouses"}, {"flat", "apartment, housing", "A place to live, in the harbour study"}} {
		if _, err := a.DB.Insert("vocabulary", Row{"workspace_id": ws, "created_by": owner, "created_at": platform.Now(), "word": v[0], "same": v[1], "meaning": v[2]}); err != nil {
			return err
		}
	}
	w := who{ws, owner}
	add := func(p, body string, days int, via string) (Row, error) {
		n, err := s.put(w, put{Path: dates(p), Body: dates(body), Via: via, Created: now.AddDate(0, 0, -days).Unix()})
		if err == nil {
			_, err = a.DB.Run("UPDATE versions SET created_at=? WHERE note_id=?", n.I("created_at"), n.I("id"))
		}
		return n, err
	}
	for _, x := range samples {
		if x.days < 10 && x.days > 0 {
			continue
		}
		if _, err := add(x.path, x.body, x.days, "Sync, laptop"); err != nil {
			return err
		}
	}
	// a standing question that has run before, so that the second run shows only what is new
	q, err := a.DB.Insert("watches", Row{"workspace_id": ws, "user_id": owner, "question": "What have I learned about sourdough?", "every": "week", "weekday": 1, "at": "08:00", "next_at": next("week", 1, "08:00", now).Unix(), "created_at": now.AddDate(0, 0, -21).Unix()})
	if err != nil {
		return err
	}
	run := func(daysAgo int) error {
		r, err := a.DB.One("SELECT * FROM watches WHERE id=?", q)
		if err != nil {
			return err
		}
		if _, err := s.watch(context.Background(), r); err != nil {
			return err
		}
		_, err = a.DB.Run("UPDATE findings SET created_at=? WHERE id=(SELECT MAX(id) FROM findings WHERE watch_id=?)", now.AddDate(0, 0, -daysAgo).Unix(), q)
		return err
	}
	if err := run(20); err != nil {
		return err
	}
	for _, x := range samples {
		if x.days < 10 {
			if _, err := add(x.path, x.body, x.days, "Sync, laptop"); err != nil {
				return err
			}
		}
	}
	if err := run(0); err != nil {
		return err
	}
	if _, err := a.DB.Insert("watches", Row{"workspace_id": ws, "user_id": owner, "question": "What is still open for the harbour study?", "folder": "Work", "every": "day", "weekday": 1, "at": "07:30", "next_at": next("day", 1, "07:30", now).Unix(), "created_at": now.AddDate(0, 0, -2).Unix()}); err != nil {
		return err
	}
	// history, a conflict, shared notes and today's page
	n, err := s.byPath(w, "Work/Harbour study.md")
	if err != nil {
		return err
	}
	if _, err = s.put(w, put{Path: n.S("path"), Base: n.I("rev"), Body: strings.Replace(n.S("body"), "The noise is the open point.", "The noise is the open point: 71 decibels at the fence, 55 are allowed for flats.", 1), Via: "Web"}); err != nil {
		return err
	}
	t, err := s.byPath(w, "Trips/Lisbon trip.md")
	if err != nil {
		return err
	}
	if _, err := s.keep(w, t.S("path"), strings.Replace(t.S("body"), "- [ ] Seat for the train from Hendaye", "- [x] Seat for the train from Hendaye, coach 4\n- [ ] Rain jacket for Jo", 1), "phone", "Sync, phone"); err != nil {
		return err
	}
	for _, l := range []string{"Coffee, then the noise report for the [[Harbour study]]. Two pages are done.", "Mira sent the address of a bakery in Lisbon that bakes with rye. For the [[Lisbon trip]]. #lisbon"} {
		if _, err := s.capture(w, l, "Quick note"); err != nil {
			return err
		}
	}
	if _, err := a.DB.Run("UPDATE notes SET access='link',link=? WHERE user_id=? AND path='Bread/Rye loaf.md'", platform.Token(16), owner); err != nil {
		return err
	}
	for _, d := range [][3]string{{"Laptop", "sync", ""}, {"Phone shortcut", "capture", ""}, {"Desk at work", "sync", "Work"}} {
		k := platform.Token(24)
		if _, err := a.DB.Insert("devices", Row{"workspace_id": ws, "user_id": owner, "name": d[0], "scope": d[1], "folder": d[2], "prefix": "dk_" + k[:7], "hash": platform.Hash("dk_" + k), "last_seen": platform.Now() - 240, "created_at": now.AddDate(0, -2, 0).Unix()}); err != nil {
			return err
		}
	}
	hs, _, err := s.find(context.Background(), w, "How long does the starter need in winter?", filter{}, 8, false)
	if err != nil {
		return err
	}
	if _, err := a.DB.Insert("answers", Row{"workspace_id": ws, "user_id": owner, "question": "How long does the starter need in winter?", "text": quote(closest, s.sources(hs), 4), "sources": pack(s.sources(hs)), "created_at": platform.Now() - 7200}); err != nil {
		return err
	}
	// the others have notes of their own, which the owner cannot open
	for _, p := range [][3]string{{"manager", "Budget thoughts.md", "# Budget thoughts\n\nPrivate until the numbers are final. #work\n"}, {"editor", "House rules for photos.md", "# House rules for photos\n\nAsk before you publish a face. Name the photographer. Keep the original.\n"}, {"viewer", "First day.md", "# First day\n\nThe coffee machine needs two cups of water. See [[Budget thoughts]].\n"}} {
		u, err := a.DB.One("SELECT id FROM users WHERE email=?", p[0]+"@demo.test")
		if err != nil {
			return err
		}
		n, err := s.put(who{ws, u.I("id")}, put{Path: p[1], Body: p[2], Via: "Web"})
		if err != nil {
			return err
		}
		if p[0] == "editor" {
			if _, err := a.DB.Run("UPDATE notes SET access='team' WHERE id=?", n.I("id")); err != nil {
				return err
			}
		}
	}
	return nil
}
