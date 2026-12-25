// Command postil keeps a folder of plain notes and a Postil server in step.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/imranbru99/khoj-alternative-source-code/internal/syncer"
)

const usage = `postil keeps a folder of plain notes and a Postil server in step.

  postil init -server https://notes.example.com [-dir ~/Notes]
                          connect a folder. The key is read from POSTIL_KEY or typed in
  postil sync             bring folder and server in step once
  postil sync -watch 5s   keep them in step until you press Ctrl+C
  postil status           show what a sync would do, and change nothing
  postil search WORDS     find passages
  postil ask QUESTION     answer a question from your notes
  postil add TEXT         add a line to the daily note ("-" reads standard input)

Every command takes -dir FOLDER. Without it, the current folder is used.
`

type config struct {
	Server   string `json:"server"`
	Key      string `json:"key"`
	Insecure bool   `json:"insecure,omitempty"`
}

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		if !errors.Is(err, flag.ErrHelp) && !errors.Is(err, context.Canceled) {
			fmt.Fprintln(os.Stderr, "postil: "+syncer.Clean(err.Error()))
		}
		os.Exit(1)
	}
}

func run(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(out, usage)
		return nil
	}
	cmd := args[0]
	fs := flag.NewFlagSet("postil "+cmd, flag.ContinueOnError)
	dir := fs.String("dir", ".", "folder with the notes")
	var server *string
	var insecure, allow *bool
	var watch *time.Duration
	switch cmd {
	case "init":
		server = fs.String("server", "", "address of the server")
		insecure = fs.Bool("insecure", false, "allow http:// to another computer")
	case "sync":
		watch = fs.Duration("watch", 0, "keep running and look this often, for example 5s")
		allow = fs.Bool("allow-deletes", false, "delete more than half of the notes when the other side did")
	case "status", "search", "ask", "add":
	default:
		return fmt.Errorf("unknown command %q. Try postil help", cmd)
	}
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	x, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if cmd == "init" {
		return connect(x, *dir, *server, *insecure, in, out)
	}
	s, err := syncer.Open(*dir, nil)
	if err != nil {
		return err
	}
	defer s.Close()
	b, err := s.ReadOwn("config.json")
	if err != nil {
		return fmt.Errorf("%s is not connected yet. Run postil init first", *dir)
	}
	var cf config
	if json.Unmarshal(b, &cf) != nil {
		return errors.New("the settings of this folder are damaged. Run postil init again")
	}
	if k := os.Getenv("POSTIL_KEY"); k != "" {
		cf.Key = k
	}
	if s.C, err = syncer.NewClient(cf.Server, cf.Key, cf.Insecure); err != nil {
		return err
	}
	s.Log = func(l string) { fmt.Fprintln(out, l) }
	text := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if cmd == "add" && text == "-" {
		b, err := io.ReadAll(io.LimitReader(in, 20001))
		if err != nil {
			return err
		}
		text = strings.TrimSpace(string(b))
	}
	if text == "" && (cmd == "search" || cmd == "ask" || cmd == "add") {
		return fmt.Errorf("write some words after postil %s", cmd)
	}
	if text != "" && (cmd == "sync" || cmd == "status") {
		return fmt.Errorf("postil %s takes no words. Use -dir to choose a folder", cmd)
	}
	switch cmd {
	case "status":
		s.DryRun = true
		r, err := s.Run(x)
		if err == nil {
			tell(out, r, true)
		}
		return err
	case "sync":
		s.AllowDeletes = *allow
		if *watch == 0 {
			r, err := s.Run(x)
			tell(out, r, false)
			if err == nil && len(r.Problems) > 0 {
				return errors.New("some notes were left out, see above")
			}
			return err
		}
		return follow(x, s, max(*watch, time.Second), out)
	case "search":
		ps, err := s.C.Search(x, text)
		if err != nil {
			return err
		}
		show(out, ps, 0)
		if len(ps) == 0 {
			fmt.Fprintln(out, "Nothing found.")
		}
		return nil
	case "ask":
		a, ps, err := s.C.Ask(x, text)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, syncer.Clean(a))
		fmt.Fprintln(out)
		show(out, ps, 1)
		return nil
	}
	p, err := s.C.Capture(x, text)
	if err == nil {
		fmt.Fprintln(out, "Added to "+syncer.Clean(p))
	}
	return err
}

func connect(x context.Context, dir, server string, insecure bool, in io.Reader, out io.Writer) error {
	if server == "" {
		return errors.New("name the server: postil init -server https://notes.example.com")
	}
	key := os.Getenv("POSTIL_KEY")
	if key == "" {
		fmt.Fprint(out, "Device key (create one under Sync in the web app): ")
		l, err := bufio.NewReader(in).ReadString('\n')
		if err != nil && l == "" {
			return errors.New("no key was given")
		}
		key = strings.TrimSpace(l)
	}
	c, err := syncer.NewClient(server, key, insecure)
	if err != nil {
		return err
	}
	m, err := c.Me(x)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	s, err := syncer.Open(dir, c)
	if err != nil {
		return err
	}
	defer s.Close()
	b, err := json.MarshalIndent(config{c.Base, key, insecure}, "", "  ")
	if err != nil {
		return err
	}
	if err := s.WriteOwn("config.json", b); err != nil {
		return err
	}
	if err := s.WriteOwn(".gitignore", []byte("*\n")); err != nil {
		return err
	}
	fmt.Fprintln(out, syncer.Clean(fmt.Sprintf("Connected as %s in %s, device “%s”.", m.Person, m.Workspace, m.Device)))
	if m.Folder != "" {
		fmt.Fprintln(out, syncer.Clean("This key is limited to the folder "+m.Folder+"."))
	}
	if !m.Write {
		fmt.Fprintln(out, "This key may only read. Changes on this computer are not uploaded.")
	}
	fmt.Fprintln(out, "Run postil status to see what would happen, or postil sync to start.")
	return nil
}

// follow repeats the sync. Lost connections are waited out.
func follow(x context.Context, s *syncer.Syncer, every time.Duration, out io.Writer) error {
	s.Settle = 1500 * time.Millisecond
	fmt.Fprintf(out, "Watching. Looking every %v. Press Ctrl+C to stop.\n", every)
	wait, last := every, ""
	for {
		r, err := s.Run(x)
		if x.Err() != nil {
			fmt.Fprintln(out, "Stopped.")
			return nil
		}
		var no *syncer.Refused
		if errors.As(err, &no) && (no.Status == 401 || no.Status == 403) {
			return err
		}
		now := strings.Join(r.Problems, "\n")
		if err != nil {
			now = err.Error() + ". Trying again"
			wait = min(wait*2, 5*time.Minute)
		} else {
			wait = every
		}
		if now != last && now != "" { // the same message is not repeated every few seconds
			fmt.Fprintln(out, syncer.Clean(now))
		}
		last = now
		select {
		case <-x.Done():
			fmt.Fprintln(out, "Stopped.")
			return nil
		case <-time.After(wait):
		}
	}
}

func tell(out io.Writer, r syncer.Report, dry bool) {
	for _, p := range r.Problems {
		fmt.Fprintln(out, "! "+p)
	}
	if !r.Changed() {
		if r.Held == 0 && len(r.Problems) == 0 {
			fmt.Fprintln(out, "Everything is in step.")
		}
		return
	}
	word := "Done"
	if dry {
		word = "Planned"
	}
	fmt.Fprintf(out, "%s: %d up, %d down, %d renamed, %d deleted here, %d deleted on the server, %d conflicts.\n", word, r.Up, r.Down, r.Moved, r.DeletedHere, r.DeletedThere, r.Conflicts)
	if r.Conflicts > 0 && !dry {
		fmt.Fprintln(out, "Both texts of a conflict are kept. Compare them under Sync in the web app or in your editor.")
	}
}

func show(out io.Writer, ps []syncer.Passage, from int) {
	for i, p := range ps {
		n := ""
		if from > 0 {
			n = fmt.Sprintf("[%d] ", i+from)
		}
		h := p.Title
		if p.Heading != "" {
			h += ", " + p.Heading
		}
		fmt.Fprintln(out, syncer.Clean(fmt.Sprintf("%s%s  (%s:%d)", n, h, p.Path, p.Line)))
		t := []rune(strings.Join(strings.Fields(p.Text), " "))
		if len(t) > 240 {
			t = append(t[:240], '…')
		}
		fmt.Fprintln(out, syncer.Clean("    "+string(t)))
	}
}
