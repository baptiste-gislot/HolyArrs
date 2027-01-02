package mediafiles

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/releasename"
)

var (
	// oneVideoFile is a name with a video's or a disc image's ending: one
	// file, not a pack.
	oneVideoFile = regexp.MustCompile(`(?i)\.(?:mkv|mp4|m4v|avi|ts|m2ts|wmv|mov|webm|mpe?g|iso)(?:$|\s*[\[(])`)
	packWords    = map[string]bool{"complete": true, "batch": true}
	// splitTag is a tag written with a space, dot or hyphen inside, which the
	// words of a clean name would take apart.
	splitTag = regexp.MustCompile(`(?i)\b(?:blu[ .-]?ray|web[ .-]?(?:dl|rip)|(?:hi[ .-]?)?(?:8|10)[ .-]?bits?|[hx][ .]?26[45]|dts[ .-]?hd(?:[ .-]?ma)?|(?:aac|ac-?3|e-?ac-?3|ddp|dd\+|dts|flac|opus|truehd)[ .]?[1-7]\.[01]|[57]\.1|[26] ?ch|multi(?:ple)?[ .-]?sub(?:s|titles?)?|dual[ .-]?audio|bd[ .-]?rip|b[ .-]?global|u[ .-]?next|e[ .-]?subs?|dolby[ .-]?vision|\d+(?:\.\d+)? ?fps|crf ?\d\d)\b`)
	// subtitleMark says in Chinese which subtitles a file has.
	subtitleMark = regexp.MustCompile(`^[简繁中日英內内嵌封外挂掛双雙语語字幕体體文]+$`)
	checksum     = regexp.MustCompile(`^[0-9a-f]{8}$`)
	// wholeWords may stand beside a show's name in the name of its whole pack,
	// besides the tags releasename knows.
	wholeWords = map[string]bool{"complete": true, "batch": true, "tv": true, "end": true, "fin": true, "sub": true, "subs": true,
		"subbed": true, "subtitle": true, "subtitles": true, "multiple": true, "audio": true, "dub": true, "uncensored": true, "and": true, "sdr": true, "mkv": true, "mp4": true,
		// Streaming services, then how the video and its subtitles were made.
		"cr": true, "hidive": true, "hidi": true, "adn": true, "bili": true, "funi": true, "abema": true, "hulu": true,
		"main10": true, "vfr": true, "uncut": true, "lossless": true, "softsubs": true, "vostfr": true, "jp": true, "jap": true}
	// extraTags are bonus material: fine beside the show in a pack that says it
	// holds more, and not the show on their own.
	extraTags = map[string]bool{"extra": true, "extras": true, "bonus": true, "featurette": true, "featurettes": true}
	plusExtra = regexp.MustCompile(`(?i)\+\s*(?:extras?|bonus|featurettes?)\b`)
)

// onlyWholeWords says none of the words beside the show's names tells of
// anything but the whole show. A word or number not known here, in any script,
// may name a movie, a season, an episode or another version.
func onlyWholeWords(words []string, year int, extras bool) bool {
	for _, w := range words {
		switch {
		case extraTags[w]:
			if !extras {
				return false
			}
		case w == "sample" || w == "trailer":
			return false
		case wholeWords[w] || reVersionTag.MatchString(w) || releasename.HasTag(w) || subtitleMark.MatchString(w) || checksum.MatchString(w) || year > 0 && w == strconv.Itoa(year):
		default:
			return false
		}
	}
	return true
}

// wholeShow reads a name that gives no season and no episode as the whole of
// a show in lib, when it is written as show packs are: a [group] in front
// ("[Group] Show [1080p]"), a pack word in brackets ("Show (Complete)
// (1080p)"), or both. p is the name as it stands, a movie's, and is what comes
// back in any doubt: the name is not that of exactly one show, a movie in lib
// has it too, its year is not the show's, or it says anything that
// onlyWholeWords does not know.
func wholeShow(p releasename.Result, lib []TitleRef) releasename.Result {
	if p.Kind.Value != "movie" || p.Show != nil || !namesVideo(p) || oneVideoFile.MatchString(p.Original) {
		return p
	}
	name, pack := withoutPackWord(releasename.StripSitePrefix(p.Original))
	group, rest := "", name
	if g := reGroupSpan.FindString(name); strings.HasPrefix(name, "[") && strings.HasPrefix(name, g) && g != "" && !releasename.HasTag(g[1:len(g)-1]) {
		group, rest = strings.TrimSpace(g[1:len(g)-1]), name[len(g):]
	}
	if group == "" && !pack {
		return p
	}
	bare := p
	if pack { // "[Batch]" is not the end of the title, nor the group
		if bare = releasename.Parse(name, releasename.Hints{Show: true}); bare.Show != nil {
			return p
		}
	}
	names := titleReadings(bare)
	again, _ := readAgain(name)
	called := func(t *TitleRef) string {
		if i := slices.IndexFunc(names, func(n string) bool { return nameMatch(t, n) }); i >= 0 {
			return names[i]
		}
		return again.nameOf(t)
	}
	var show *TitleRef
	title := ""
	for i := range lib {
		if t := &lib[i]; t.Kind == "show" {
			if n := called(t); n != "" {
				if show != nil {
					return p
				}
				show, title = t, n
			}
		}
	}
	if show == nil || p.Year.Value > 0 && p.Year.Value != show.Year ||
		slices.ContainsFunc(lib, func(t TitleRef) bool {
			// A movie of another year than the one the name gives is not meant.
			return t.Kind != "show" && t.Kind != "artist" && (p.Year.Value == 0 || t.Year == 0 || t.Year == p.Year.Value) && called(&t) != ""
		}) {
		return p
	}
	// What the name says beside the show's names, wherever it stands.
	said := splitTag.ReplaceAllString(strings.ReplaceAll(rest, "_", " "), " ")
	if g := bare.Group.Value; g != "" && g != group {
		said = strings.Replace(said, "-"+g, " ", 1) // "x264-GRP"
	}
	beside := " " + releasename.CleanName(said) + " "
	for _, n := range append([]string{title}, show.Names()...) {
		if c := releasename.CleanName(n); c != "" {
			beside = strings.Replace(beside, " "+c+" ", "  ", 1)
		}
	}
	if !onlyWholeWords(strings.Fields(beside), show.Year, pack || plusExtra.MatchString(rest)) {
		return p
	}
	if i := slices.IndexFunc(show.Names(), func(n string) bool { return releasename.CleanName(n) == title }); i >= 0 {
		title = show.Names()[i]
	}
	p.Title.Value, p.Group = title, bare.Group
	if p.Group.Value == "" && group != "" {
		p.Group = releasename.Field[string]{Value: group, Conf: releasename.Likely}
	}
	p.Kind = releasename.Field[string]{Value: releasename.KindComplete, Conf: releasename.Likely}
	p.Show = &releasename.ShowNumbers{Conf: releasename.Likely, NoSeason: true}
	return p
}

// namesVideo says the tags are a video's. Albums name an audio format, and
// often "WEB" beside it.
func namesVideo(p releasename.Result) bool {
	return p.Resolution.Value > 0 || p.Codec.Value != "" ||
		p.Source.Value != "" && (p.Audio.Format == "" || !strings.HasPrefix(p.Source.Value, "web"))
}

// withoutPackWord leaves out the brackets that hold "Complete" or "Batch",
// alone or beside tags, and says whether there were any. A bracket the name
// starts with is a group's, and a pack word outside brackets may be the title's.
func withoutPackWord(name string) (string, bool) {
	var b strings.Builder
	last := 0
	for _, loc := range reGroupSpan.FindAllStringIndex(name, -1) {
		words := strings.Fields(releasename.CleanName(name[loc[0]+1 : loc[1]-1]))
		if loc[0] == 0 || !slices.ContainsFunc(words, func(w string) bool { return packWords[w] }) ||
			slices.ContainsFunc(words, func(w string) bool { return !packWords[w] && !releasename.HasTag(w) }) {
			continue
		}
		b.WriteString(name[last:loc[0]] + " ")
		last = loc[1]
	}
	return b.String() + name[last:], last > 0
}

// severalSeasons says the regular episodes are of more than one season, as the
// show numbers them or as release names do.
func severalSeasons(eps []EpisodeRef) bool {
	season, named := 0, 0
	for _, e := range eps {
		if e.Season <= 0 {
			continue
		}
		n, _ := e.Named()
		if season > 0 && (e.Season != season || n != named) {
			return true
		}
		season, named = e.Season, n
	}
	return false
}
