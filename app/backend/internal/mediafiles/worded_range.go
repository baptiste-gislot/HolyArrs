package mediafiles

import (
	"regexp"
	"slices"
	"strings"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/releasename"
)

// wordedRun is a run of episodes as anime packs write it, "01-161": the first
// number 00, 01 or three digits or more starting with a zero, which years,
// film numbers and every month but January are not.
var wordedRun = regexp.MustCompile(`[\s._](0[01]|0\d{2,3}) ?[-~] ?(\d{2,4})(?:[\s._\[(]|$)`)

// notEpisodes finds, in the words after a run and then those before it, what
// makes a run under 10 more likely one of discs ("BD 01-03") or of seasons
// ("01-08 Complete").
var notEpisodes = regexp.MustCompile(`(?i)[\W_](?:bd|dvd\d?|(?:bd|dvd)[ .-]?rip|blu[ .-]?ray)[\])]?$|(?:^|[\W_])complete(?:[\W_]|$)`)

// wordedRange reads a run of episodes that stands after words about the
// language or the quality ("Show Español Latino DUB 01-161 [720p]"). The
// plain reader takes those words for the title. The name must start with one
// show's name, and every other word in it must be one a whole pack may carry
// or a language. p is the name as it stands and is what comes back in any
// doubt.
func wordedRange(p releasename.Result, h releasename.Hints, lib []TitleRef) releasename.Result {
	movie := p.Kind.Value == "movie" && p.Show == nil
	if !movie && (p.Kind.Value != releasename.KindAbsolute || MatchTitle(p, lib).Title != nil) ||
		!namesVideo(p) || oneVideoFile.MatchString(p.Original) {
		return p
	}
	name := releasename.StripSitePrefix(p.Original)
	group := ""
	if g := reGroupSpan.FindString(name); g != "" && strings.HasPrefix(name, g) && g[0] == '[' && !releasename.HasTag(g[1:len(g)-1]) {
		group, name = strings.TrimSpace(g[1:len(g)-1]), strings.TrimSpace(name[len(g):])
	}
	m := wordedRun.FindStringSubmatchIndex(name)
	if m == nil {
		return p
	}
	// In "Cyborg 009 - 12" the first number is the title's.
	if m[5]-m[4] < m[3]-m[2] {
		return p
	}
	head, after := name[:m[0]], name[m[5]:]
	if m[5]-m[4] == 2 && name[m[4]] == '0' && notEpisodes.MatchString(after+" "+head) {
		return p
	}
	show, title, end := showAtStart(head, p.Year.Value, lib)
	if show == nil ||
		slices.ContainsFunc(lib, func(t TitleRef) bool {
			return t.Kind != "show" && t.Kind != "artist" && (p.Year.Value == 0 || t.Year == 0 || t.Year == p.Year.Value) &&
				slices.ContainsFunc(t.Names(), func(n string) bool { return releasename.CleanName(n) == releasename.CleanName(title) })
		}) {
		return p
	}
	said := splitTag.ReplaceAllString(strings.ReplaceAll(head[end:]+" "+after, "_", " "), " ")
	if g := p.Group.Value; g != "" && g != group {
		said = strings.Replace(said, "-"+g, " ", 1)
	}
	beside := " " + releasename.CleanName(said) + " "
	for _, n := range show.Names() { // its other names may stand there too
		if c := releasename.CleanName(n); c != "" && c != releasename.CleanName(title) {
			beside = strings.Replace(beside, " "+c+" ", "  ", 1)
		}
	}
	words := slices.DeleteFunc(strings.Fields(beside), releasename.IsLangWord)
	extras := plusExtra.MatchString(name) || slices.ContainsFunc(words, func(w string) bool { return packWords[w] })
	if !onlyWholeWords(words, show.Year, extras) {
		return p
	}
	// Read again with the run right after a title, the words behind it.
	r := releasename.Parse("Show - "+name[m[2]:m[5]]+" "+after+" "+head[end:], h)
	if r.Kind.Value != releasename.KindAbsolute || r.Show == nil || len(r.Show.Absolute) < 2 {
		return p
	}
	r.Original, r.Year, r.Group = p.Original, p.Year, p.Group
	if r.Group.Value == name[m[4]:m[5]] { // the plain reader took the run's end for a group
		r.Group = releasename.Field[string]{}
	}
	r.Show.AfterWords = true
	r.Title = releasename.Field[string]{Value: title, Conf: releasename.Likely}
	if group != "" {
		r.Group = releasename.Field[string]{Value: group, Conf: releasename.Likely}
	}
	return r
}

// showAtStart is the one show of lib whose name head starts with, the longest
// of its names that does, and where that name ends in head; nil for none or
// for two. A show of another year than the name gives is not meant.
func showAtStart(head string, year int, lib []TitleRef) (show *TitleRef, title string, end int) {
	// The places a name may end: before a separator or a bracket, and the
	// end. Each piece is cleaned once, the longest of a clean name winning.
	ends := map[string]int{}
	for i, r := range head {
		if i > 0 && strings.ContainsRune(" ._-([", r) {
			ends[releasename.CleanName(head[:i])] = i
		}
	}
	ends[releasename.CleanName(head)] = len(head)
	delete(ends, "")
	two := false
	for i := range lib {
		t := &lib[i]
		if t.Kind != "show" || year > 0 && t.Year > 0 && t.Year != year {
			continue
		}
		for _, n := range t.Names() {
			at, ok := ends[releasename.CleanName(n)]
			if !ok || at < end {
				continue
			}
			two = at == end && (two || show != nil && show != t)
			show, title, end = t, n, at
		}
	}
	if two {
		return nil, "", 0
	}
	return show, title, end
}
