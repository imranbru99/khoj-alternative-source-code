// Package notes holds the rules that the server and the sync command share: safe paths, links, tags and rendering.
package notes

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MaxSize is the largest note in bytes.
const MaxSize = 500000

// CheckPath accepts only relative paths that are safe on Linux, macOS and Windows.
func CheckPath(p string) error {
	if p == "" || len(p) > 240 || !utf8.ValidString(p) {
		return errors.New("a path needs between 1 and 240 characters")
	}
	parts := strings.Split(p, "/")
	if len(parts) > 12 {
		return errors.New("a path may have up to 12 folders")
	}
	for _, s := range parts {
		if err := checkName(s); err != nil {
			return err
		}
	}
	if !IsNote(p) {
		return errors.New("notes end in .md, .markdown or .org")
	}
	return nil
}

// CheckFolder accepts an empty folder or a safe relative one.
func CheckFolder(p string) error {
	if p == "" {
		return nil
	}
	return CheckPath(p + "/x.md")
}

func checkName(s string) error {
	switch {
	case s == "":
		return errors.New("a path may not start or end with a slash or contain empty parts")
	case s[0] == '.':
		return errors.New("names may not start with a dot")
	case strings.HasSuffix(s, ".") || strings.TrimSpace(s) != s:
		return errors.New("names may not start or end with a space or end with a dot")
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) && r != '\u200d' && r != '\u200c' || strings.ContainsRune(`\<>:"|?*`, r) {
			return fmt.Errorf("the character %q is not allowed in names", r)
		}
	}
	base, _, _ := strings.Cut(strings.ToUpper(s), ".")
	switch strings.TrimSpace(base) {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return errors.New("this name is reserved by Windows")
	}
	return nil
}

// CheckBody accepts plain UTF-8 text of a reasonable size.
func CheckBody(b string) error {
	if len(b) > MaxSize {
		return errors.New("a note may have up to 500 KB")
	}
	if !utf8.ValidString(b) || strings.IndexByte(b, 0) >= 0 {
		return errors.New("this is not plain UTF-8 text")
	}
	return nil
}

// IsNote tells whether the file name has a supported ending.
func IsNote(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".md", ".markdown", ".org":
		return strings.TrimSuffix(path.Base(p), path.Ext(p)) != ""
	}
	return false
}

// IsOrg tells whether a path is an Org file.
func IsOrg(p string) bool { return strings.EqualFold(path.Ext(p), ".org") }

// Key makes paths comparable on file systems that ignore case.
func Key(p string) string { return strings.ToLower(p) }

// Stem is the path without its ending.
func Stem(p string) string { return strings.TrimSuffix(p, path.Ext(p)) }

// Hash identifies the exact bytes of a text.
func Hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// ConflictPath names the copy that keeps the second text of a conflict.
func ConflictPath(p, who string, t time.Time, n int) string {
	who = SafeName(who)
	if len(who) > 30 {
		who = strings.TrimSpace(clip(who, 30))
	}
	if who == "" {
		who = "copy"
	}
	tail := fmt.Sprintf(" (conflict, %s, %s)", who, t.Format("2006-01-02 15.04.05"))
	if n > 1 {
		tail = strings.TrimSuffix(tail, ")") + fmt.Sprintf(", %d)", n)
	}
	stem, ext := Stem(p), path.Ext(p)
	if room := 240 - len(tail) - len(ext); len(stem) > room {
		stem = strings.TrimRight(clip(stem, room), " ./")
	}
	return stem + tail + ext
}

// SafeName turns any text into one path part.
func SafeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || strings.ContainsRune(`\/<>:"|?*[]#^`, r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	s = strings.Trim(strings.Join(strings.Fields(s), " "), ". ")
	s = strings.Trim(clip(s, 100), ". ")
	if s != "" && checkName(s) != nil {
		s = "Note " + s
	}
	return s
}

func clip(s string, n int) string {
	if n < 0 {
		n = 0
	}
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
