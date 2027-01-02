package importer

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	"github.com/HolyArrs/holyarrs/app/backend/internal/core/releasename"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// ErrByHandTitle is returned when a scan is asked for a title, season or
// episode the Library does not have.
var ErrByHandTitle = errors.New("give a movie or show in the Library, for a show a season it has, or a season and an episode it has, and only a Version it has")

// extraFolders are folder names that hold a title's bonus videos.
var extraFolders = map[string]bool{"extra": true, "extras": true, "bonus": true, "special features": true, "featurette": true, "featurettes": true,
	"behind the scenes": true, "deleted scenes": true, "interviews": true, "shorts": true, "trailers": true}

// ByHandTitle is the title a scan was started from: a movie, a show, or one
// season or episode of it. VersionID 0 is its main Version.
type ByHandTitle struct {
	TitleID   int64
	VersionID int64
	Season    *int
	Episode   *int
}

// ScanByHand lists the importable files under root.
func (im *Importer) ScanByHand(ctx context.Context, root string) (ByHandScan, error) {
	return im.scanByHand(ctx, root, nil, nil)
}

// ScanForTitle lists the videos under root, each matched to that one title and
// never to another. A movie takes them whatever their names say, but one that
// names another year or an episode is only a guess. For a show only the season
// and episode are read from the name, and one outside the asked season or
// episode is listed with no episode.
func (im *Importer) ScanForTitle(ctx context.Context, root string, of ByHandTitle) (ByHandScan, error) {
	g, err := im.titleGuesser(ctx, of)
	if err != nil {
		return ByHandScan{Path: root, Files: []ByHandFile{}}, err
	}
	out, err := im.scanByHand(ctx, root, nil, g)
	if err != nil {
		return out, err
	}
	g.takeLone(out.Files)
	return out, nil
}

// titleGuesser matches files to one title.
type titleGuesser struct {
	of     ByHandTitle
	bt     *byHandTitle
	ref    mediafiles.TitleRef
	order  string
	differ bool
	// unread are the files whose names gave no episode at all.
	unread map[string]bool
}

func (im *Importer) titleGuesser(ctx context.Context, of ByHandTitle) (*titleGuesser, error) {
	db := im.Store.Read()
	bt, err := im.byHandTitle(ctx, db, map[int64]*byHandTitle{}, of.TitleID)
	if errors.Is(err, database.ErrNotFound) || errors.Is(err, sql.ErrNoRows) {
		return nil, ErrByHandTitle
	}
	if err != nil {
		return nil, err
	}
	g := &titleGuesser{of: of, bt: bt, order: mediafiles.OrderAired, unread: map[string]bool{}}
	show := bt.t.Kind == "show"
	if bt.t.State == "removed" || !show && bt.t.Kind != "movie" || of.Season == nil && of.Episode != nil || !show && of.Season != nil {
		return nil, ErrByHandTitle
	}
	if of.Season != nil && !slices.ContainsFunc(bt.refs, g.holds) {
		return nil, ErrByHandTitle
	}
	if of.VersionID != 0 && of.VersionID != bt.main {
		versions, err := mediafiles.VersionsOfTitle(ctx, db, bt.t.ID)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(versions, func(v mediafiles.Version) bool { return v.ID == of.VersionID }) {
			return nil, ErrByHandTitle
		}
		if err := bt.useVersion(ctx, db, of.VersionID); err != nil {
			return nil, err
		}
	}
	refs := []mediafiles.TitleRef{{ID: bt.t.ID, Name: bt.t.Name, Aliases: OtherNames(bt.t), Kind: bt.t.Kind}}
	if bt.t.Year != nil {
		refs[0].Year = *bt.t.Year
	}
	mediafiles.AddSeasonNames(ctx, db, refs)
	g.ref = refs[0]
	if bt.t.EpisodeOrder != nil && *bt.t.EpisodeOrder != "" {
		g.order = *bt.t.EpisodeOrder
	}
	g.differ = show && mediafiles.SeasonsDiffer(ctx, db, bt.t.ID) != 0
	return g, nil
}

// holds reports whether an episode is in the season or episode asked for.
func (g *titleGuesser) holds(e mediafiles.EpisodeRef) bool {
	return (g.of.Season == nil || e.Season == *g.of.Season) && (g.of.Episode == nil || e.Episode == *g.of.Episode)
}

func (g *titleGuesser) guess(f *ByHandFile) {
	read := readByHand(f)
	noteByHand(f, read, g.bt.names)
	f.Guess.TitleID, f.Guess.TitleName, f.Guess.TitleKind, f.Guess.Year = g.bt.t.ID, g.bt.t.Name, g.bt.t.Kind, g.ref.Year
	f.Guess.VersionID = g.bt.version
	if g.bt.t.Kind == "movie" {
		g.noteBonus(f, nil) // before noteSplit, which opens the file
		noteSplit(f, g.bt)
		f.Guess.Confidence = g.movieConfidence(f, read)
		g.fill(f, g.bt.movie.ID)
		return
	}
	if g.differ {
		// The numbers in a name may mean another episode here, as in guessByHand.
		g.noteBonus(f, nil)
		return
	}
	p := mediafiles.ParseForShow(filepath.Base(f.Path), releasename.Hints{Size: f.Size, Show: true}, g.ref, nil, g.order, g.bt.refs, mediafiles.NumberingUnsure)
	found, _, why := mediafiles.MatchRun(p, g.order, g.bt.refs)
	if len(found) == 0 {
		g.noteBonus(f, nil)
		f.Guess.Detail = why
		none := p.Show == nil || len(p.Show.Episodes)+len(p.Show.Absolute)+len(p.Show.Seasons) == 0 && p.Show.AirDate == ""
		g.unread[f.Path] = none && !g.numbered(f) && !g.otherSeason(f, g.of.Season)
		return
	}
	g.noteBonus(f, &found[0])
	if i := slices.IndexFunc(found, g.holds); i >= 0 && !g.otherSeason(f, &found[i].Season) {
		f.Guess.Confidence = confidence(p.Show.Conf)
		g.episode(f, found[i])
	}
}

// movieConfidence is how sure a video is this movie. Whoever picked the folder
// says so, but the folder can hold other videos too: one that carries this
// movie's name comes first, and one that names another year or an episode does
// not start ticked.
func (g *titleGuesser) movieConfidence(f *ByHandFile, p releasename.Result) float64 {
	if m, _ := matchByHand(f, p, []mediafiles.TitleRef{g.ref}, nil); m.Title != nil {
		return 1
	}
	// The parser leaves a year that ends the name in it ("Heat.1995.mkv").
	name, year := fileStem(f), p.Year.Value
	if m := reNameYear.FindStringSubmatch(name); m != nil && year == 0 {
		name = m[1]
		year, _ = strconv.Atoi(m[2])
	}
	// Two sources can give a movie years one apart.
	other := year != 0 && g.ref.Year != 0 && max(year-g.ref.Year, g.ref.Year-year) > 1
	if !other && slices.Equal(nameWords(name), nameWords(g.bt.t.Name)) {
		return 1
	}
	if p.IsShow() || other {
		return MinConfidence - 0.2
	}
	return MinConfidence
}

func fileStem(f *ByHandFile) string {
	return strings.TrimSuffix(filepath.Base(f.Path), filepath.Ext(f.Path))
}

func nameWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

var (
	// reKnownNumber is a number in a name that is never an episode's.
	reKnownNumber = regexp.MustCompile(`(?i)\b(?:(?:19|20)\d\d|\d{3,4}[pi]|[48]k|[xh][ .]?26[456]|(?:8|10|12)[ ._-]?bits?|hdr10|(?:ddp?a?|e?ac3|aac|dts|flac|opus)?[ .]?[1257]\.[01])\b`)
	reNameYear    = regexp.MustCompile(`^(.+)[ ._(\[-]+((?:19|20)\d\d)(?:\D|$)`)
	// reSeasonInName is a season said by a file's own name.
	reSeasonInName = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:s\d{1,4}|\d{1,2}x\d|season|saison|staffel|temporada|stagione)`)
)

// numbered reports a number in a file's name that can be an episode the parser
// did not read ("Episode 2", "102"): not one of the title's own name, nor of
// the quality.
func (g *titleGuesser) numbered(f *ByHandFile) bool {
	name := reKnownNumber.ReplaceAllString(strings.ReplaceAll(fileStem(f), "_", " "), " ")
	own := nameWords(g.bt.t.Name)
	for _, w := range nameWords(name) {
		if i := slices.Index(own, w); i >= 0 {
			own = slices.Delete(own, i, i+1)
		} else if strings.ContainsFunc(w, unicode.IsDigit) {
			return true
		}
	}
	return false
}

// otherSeason reports a file in the folder of another season than this one,
// when its own name says no season: "Season 2/Episode 3" is not S01E03.
func (g *titleGuesser) otherSeason(f *ByHandFile, season *int) bool {
	if season == nil || reSeasonInName.MatchString(filepath.Base(f.Path)) {
		return false
	}
	dir := filepath.Dir(f.Path)
	for range strings.Split(f.Name, "/") {
		base := filepath.Base(dir)
		if strings.EqualFold(base, "specials") {
			return *season != 0
		}
		if p := releasename.Parse(base, releasename.Hints{Show: true}); p.Show != nil && len(p.Show.Seasons) > 0 {
			return !slices.Contains(p.Show.Seasons, *season)
		}
		dir = filepath.Dir(dir)
	}
	return false
}

// takeLone gives the asked episode the one video found, when its name holds no
// episode number: whoever picked it for that episode knows what it is.
func (g *titleGuesser) takeLone(files []ByHandFile) {
	if g.of.Episode == nil {
		return
	}
	lone := -1
	for i, f := range files {
		if f.Note != "" {
			continue
		}
		if lone >= 0 {
			return
		}
		lone = i
	}
	if lone < 0 || !g.unread[files[lone].Path] {
		return
	}
	files[lone].Guess.Confidence, files[lone].Guess.Detail = MinConfidence, ""
	g.episode(&files[lone], g.bt.refs[slices.IndexFunc(g.bt.refs, g.holds)])
}

func (g *titleGuesser) episode(f *ByHandFile, e mediafiles.EpisodeRef) {
	f.Guess.Season, f.Guess.Episode = &e.Season, &e.Episode
	g.fill(f, e.ItemID)
}

func (g *titleGuesser) fill(f *ByHandFile, item int64) {
	if s, ok := g.bt.slots[item]; ok && item != 0 {
		f.Guess.SlotID, f.Guess.HasFile, f.minutes = s.ID, s.FileID != nil, g.bt.minutes[item]
	}
}

// noteBonus marks a bonus video: one in a folder of them under the scanned one,
// or one named so, by the rule of every other scan. e is the episode the name
// gave, nil when it gave none. Specials are where such videos belong.
func (g *titleGuesser) noteBonus(f *ByHandFile, e *mediafiles.EpisodeRef) {
	item, byName := g.bt.movie.ID, true
	season := g.of.Season
	if e != nil {
		item, season, byName = e.ItemID, &e.Season, BonusByName(e.Season, g.bt.unnamed[e.ItemID], g.bt.minutes[e.ItemID])
	}
	if season != nil && *season == 0 {
		return
	}
	dirs := strings.Split(f.Name, "/")
	for _, dir := range dirs[:len(dirs)-1] {
		dir = strings.ToLower(strings.NewReplacer(".", " ", "_", " ").Replace(dir))
		if f.Note == "" && extraFolders[dir] && dir != strings.ToLower(g.bt.t.Name) {
			f.Note = BonusNote
		}
	}
	if byName {
		noteBonus(f, g.bt.names, cmp.Or(g.bt.minutes[item], g.bt.t.RuntimeMinutes))
	}
}

// readByHand reads a file's name, or its folder's, and the quality in it.
func readByHand(f *ByHandFile) releasename.Result {
	p := releasename.Parse(filepath.Base(f.Path), releasename.Hints{Size: f.Size})
	if p.Title.Value == "" {
		p = releasename.Parse(filepath.Base(filepath.Dir(f.Path)), releasename.Hints{Size: f.Size})
	}
	f.Quality = mediafiles.StepFor(p)
	return p
}

// noteByHand notes a sample or a file the Library has. names are those of the
// title the file is matched to.
func noteByHand(f *ByHandFile, p releasename.Result, names []string) {
	if isSample(f.Path, p, names...) {
		f.Note = "a sample, not the full video"
	}
	if f.InLibrary {
		f.Note = "already a file in the Library"
	}
}
