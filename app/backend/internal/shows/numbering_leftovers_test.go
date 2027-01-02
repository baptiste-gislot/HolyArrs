package shows

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/library"
	"github.com/HolyArrs/holyarrs/app/backend/internal/metadata"
)

// splitNames are a season's episodes as a source that lists both two-part
// stories as two episodes each has them, 25 of them; part1 and part2 write
// the part.
func splitNames(part1, part2 string) []string {
	var out []string
	for n := 1; n <= 14; n++ {
		out = append(out, fmt.Sprintf("Early Story %c", 'A'+n-1))
	}
	return append(out, "What Might Have Been"+part1, "What Might Have Been"+part2, "Raw Fish", "A Student Again", "The Spare Fridge",
		"On The Run", "Borrowed Ring", "Old Video", "Paul Sings", "The Proposal"+part1, "The Proposal"+part2)
}

// joinedNames lists each two-part story as one episode: 23 of them.
func joinedNames() []string {
	s := splitNames("", "")
	out := append([]string{}, s[:14]...)
	out = append(out, "What Might Have Been")
	out = append(out, s[16:23]...)
	return append(out, "The Proposal")
}

func seasonList(source, id, prefix string, names []string) metadata.Show {
	sh := metadata.Show{Source: source, Name: "Lab Show", Year: 2025, IDs: map[string]string{source: id, "tvdb": "200"},
		Seasons: []metadata.Season{{Number: 1}}}
	for i, n := range names {
		day := fmt.Sprintf("2025-%02d-%02d", 1+i/28, 1+i%28)
		sh.Episodes = append(sh.Episodes, metadata.Episode{Season: 1, Number: i + 1, Name: n, AirDay: day,
			AirDate: tm(day + "T12:00:00Z"), ID: fmt.Sprintf("%s-%d", prefix, i+1)})
	}
	return sh
}

// fileTitles are the episode names in the files, the part a bare number.
var fileTitles = map[int]string{1: "Early Story A", 15: "What Might Have Been 1", 16: "What Might Have Been 2",
	17: "Raw Fish", 18: "A Student Again"}

type numbered struct {
	svc  *Service
	id   int64
	exec func(q string, args ...any)
	// files maps "version/episode" of a file name to "origin reason".
	files func() map[string]string
	// episodes maps the same to the episodes whose Slots the file fills.
	episodes func() map[string]string
	write    func(root string, episode int, title string)
}

// numberedShow adopts a show from the 23-episode source with files named as
// the 25-episode source numbers them.
func numberedShow(t *testing.T, split []string, titles map[int]string) numbered {
	t.Helper()
	svc, s, tmdb, maze := addShowService(t)
	ctx := context.Background()
	tmdb.set(seasonList("tmdb", "100", "t", joinedNames()), "tmdb:100", "tvdb:200", "imdb:tt0100")
	maze.set(seasonList("tvmaze", "300", "m", split), "tvmaze:300", "tvdb:200", "imdb:tt0100")
	lf := addShowFolder(t, s)
	n := numbered{svc: svc}
	n.write = func(root string, e int, title string) {
		name := fmt.Sprintf("Lab Show - S01E%02d.mkv", e)
		if title != "" {
			name = fmt.Sprintf("Lab Show - S01E%02d - %s.mkv", e, title)
		}
		writeFile(t, filepath.Join(root, "Lab Show (2025)", "Season 1", name), strings.Repeat("x", e))
	}
	for e, title := range titles {
		n.write(lf.Path, e, title)
	}
	res, err := svc.Adopt(ctx, lf.ID, []library.AdoptChoice{{Folder: "Lab Show (2025)", ID: "tmdb:100"}}, domain.System)
	if err != nil || res[0].Error != "" {
		t.Fatalf("adopt: %+v %v", res, err)
	}
	n.id = res[0].TitleID
	n.exec = func(q string, args ...any) {
		t.Helper()
		if err := s.Write(ctx, func(tx *sql.Tx) error { _, err := tx.Exec(q, args...); return err }); err != nil {
			t.Fatal(err)
		}
	}
	read := func(q string) map[string]string {
		t.Helper()
		rows, err := s.Read().Query(q)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]string{}
		for rows.Next() {
			var main bool
			var p, v string
			if err := rows.Scan(&main, &p, &v); err != nil {
				t.Fatal(err)
			}
			key := p[strings.Index(p, "S01E")+3 : strings.Index(p, "S01E")+6]
			if !main {
				key = "second " + key
			}
			out[key] = strings.TrimSpace(out[key] + " " + strings.TrimSpace(v))
		}
		return out
	}
	n.files = func() map[string]string {
		return read(`SELECT v.is_main, f.relative_path, f.origin || ' ' || coalesce(f.leftover_reason, '') FROM files f JOIN versions v ON v.id = f.version_id`)
	}
	n.episodes = func() map[string]string {
		return read(`SELECT v.is_main, f.relative_path, CAST(json_extract(i.numbers, '$.episode') AS TEXT) FROM files f JOIN versions v ON v.id = f.version_id
			JOIN slots s ON s.file_id = f.id JOIN items i ON i.id = s.item_id ORDER BY json_extract(i.numbers, '$.episode')`)
	}
	n.rescan(t)
	return n
}

func (n numbered) rescan(t *testing.T) {
	t.Helper()
	if _, err := n.svc.RescanTitle(context.Background(), n.id, domain.System); err != nil {
		t.Fatal(err)
	}
}

func (n numbered) follow(t *testing.T, source string) {
	t.Helper()
	if _, err := n.svc.SwitchSource(context.Background(), n.id, source, domain.System); err != nil {
		t.Fatal(err)
	}
}

// mark takes E15, E16 and every found file off their episodes as numbered
// another way, as the old app's list does.
func (n numbered) mark() {
	const which = "origin = 'found' OR relative_path LIKE '%S01E15%' OR relative_path LIKE '%S01E16%'"
	n.exec("UPDATE slots SET file_id = NULL, state = 'wanted' WHERE file_id IN (SELECT id FROM files WHERE " + which + ")")
	n.exec("UPDATE files SET slot_ids = '[]', origin = 'found', leftover_reason = 'season_numbered_otherwise' WHERE " + which)
}

const otherwise = "found season_numbered_otherwise"

func (n numbered) skipped(t *testing.T, key string) {
	t.Helper()
	n.rescan(t)
	if got := n.files()[key]; got != otherwise {
		t.Fatalf("%s: %q, want it left (%v)", key, got, n.files())
	}
}

// A file left out over the numbering is linked once the show's episode list
// carries its name at its number, and not before.
func TestRescanLinksNumberedLeftoverByItsName(t *testing.T) {
	for _, parts := range [][2]string{{" (1)", " (2)"}, {": Part 1", ": Part 2"}} {
		t.Run(parts[0], func(t *testing.T) {
			n := numberedShow(t, splitNames(parts[0], parts[1]), fileTitles)
			n.skipped(t, "E15")
			n.follow(t, "tvmaze")
			n.rescan(t)
			got := n.episodes()
			for key, want := range map[string]string{"E01": "1", "E15": "15", "E16": "16", "E17": "17", "E18": "18"} {
				if got[key] != want {
					t.Errorf("%s fills %q, want %s (%v, %v)", key, got[key], want, got, n.files())
				}
			}
		})
	}
}

// Without its episode's name a file stays out, whatever the list says.
func TestRescanKeepsNumberedLeftoverWithoutItsName(t *testing.T) {
	for _, title := range []string{"", "Episode 15", "Something Else", "What Might Have Been 2", "Old Video"} {
		t.Run(title, func(t *testing.T) {
			titles := map[int]string{}
			for e, v := range fileTitles {
				titles[e] = v
			}
			titles[15] = title
			n := numberedShow(t, splitNames(" (1)", " (2)"), titles)
			n.follow(t, "tvmaze")
			n.mark()
			n.skipped(t, "E15")
		})
	}
}

func TestRescanNeverSwapsParts(t *testing.T) {
	n := numberedShow(t, splitNames(" (1)", " (2)"), map[int]string{1: "Early Story A",
		15: "What Might Have Been 2", 16: "What Might Have Been 1", 17: "Raw Fish", 18: "A Student Again"})
	n.follow(t, "tvmaze")
	n.mark()
	n.skipped(t, "E15")
	n.skipped(t, "E16")
}

func TestRescanLeavesNumberedLeftover(t *testing.T) {
	for name, q := range map[string]string{
		"left alone by hand": "UPDATE files SET leftover_dismissed = 1 WHERE origin = 'found'",
		"slot filled": `UPDATE slots SET file_id = (SELECT id FROM files WHERE relative_path LIKE '%S01E01%'), state = 'in_library'
			WHERE item_id IN (SELECT id FROM items WHERE json_extract(numbers, '$.episode') = 15)`,
		"slot downloading": `UPDATE slots SET state = 'downloading'
			WHERE item_id IN (SELECT id FROM items WHERE json_extract(numbers, '$.episode') = 15)`,
		"waiting for the seasons": "UPDATE titles SET seasons_differ = 1",
	} {
		t.Run(name, func(t *testing.T) {
			n := numberedShow(t, splitNames(" (1)", " (2)"), fileTitles)
			n.follow(t, "tvmaze")
			n.exec(q)
			n.skipped(t, "E15")
		})
	}
}

// The switch rescans by itself, so a file left alone stays out whatever
// the reason it was left out for.
func TestRescanLeavesAFileLeftAlone(t *testing.T) {
	n := numberedShow(t, splitNames(" (1)", " (2)"), fileTitles)
	n.follow(t, "tvmaze")
	n.exec("UPDATE files SET leftover_dismissed = 1, leftover_reason = 'name_disagrees' WHERE origin = 'found'")
	n.rescan(t)
	if got := n.files()["E15"]; got != "found name_disagrees" {
		t.Fatalf("after: %v", n.files())
	}
}

func TestRescanKeepsSeasonsDiffer(t *testing.T) {
	n := numberedShow(t, splitNames(" (1)", " (2)"), fileTitles)
	n.follow(t, "tvmaze")
	n.exec("UPDATE files SET leftover_reason = 'seasons_differ' WHERE origin = 'found'")
	n.rescan(t)
	if got := n.files()["E15"]; got != "found seasons_differ" {
		t.Fatalf("after: %v", n.files())
	}
}

func TestRescanLinksNumberedLeftoverInSecondVersion(t *testing.T) {
	n := numberedShow(t, splitNames(" (1)", " (2)"), fileTitles)
	ctx := context.Background()
	lf, err := library.AddFolder(ctx, n.svc.Store, library.FolderInput{Path: t.TempDir(), Kind: "show", Label: "Second"}, nil, domain.System)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.AddVersion(ctx, n.svc.Store, n.id, library.VersionInput{Label: "4K", LibraryFolderID: lf.ID}, nil, now, domain.System); err != nil {
		t.Fatal(err)
	}
	for e, title := range fileTitles {
		n.write(lf.Path, e, title)
	}
	n.skipped(t, "second E15")
	n.follow(t, "tvmaze")
	n.rescan(t)
	if got := n.episodes(); got["E15"] != "15" || got["second E15"] != "15" {
		t.Fatalf("after: %v, %v", got, n.files())
	}
}

// A story kept as one episode and listed as two after a switch: a file named
// as its first part alone stays on that part, so the second part's file is
// linked. A file naming no part fills both, as a double-length one does.
func TestSwitchKeepsAOnePartFileOnItsPart(t *testing.T) {
	const part2 = "Lab Show - S01E16 - What Might Have Been (2).mkv"
	for name, c := range map[string]struct {
		title         string
		first, second string
		// placed says who put the first file on the one episode before
		// the switch, when not the first scan.
		placed string
	}{
		"named part 1":                   {title: "What Might Have Been (1)", first: "15", second: "16"},
		"part as a number":               {title: "What Might Have Been 1", first: "15", second: "16"},
		"no part":                        {title: "What Might Have Been", first: "15 16"},
		"imported from the old app":      {title: "What Might Have Been 1", first: "15", second: "16", placed: "old app"},
		"matched by hand to the episode": {title: "What Might Have Been 1", first: "15", second: "16", placed: "hand"},
	} {
		t.Run(name, func(t *testing.T) {
			split, joined := seasonList("tvmaze", "300", "m", splitNames(" (1)", " (2)")), seasonList("tmdb", "100", "t", joinedNames())
			// Both halves aired on the day the one episode did.
			for i := 15; i < len(split.Episodes); i++ {
				j := i - 1
				if i > 23 {
					j = 22
				}
				split.Episodes[i].AirDay, split.Episodes[i].AirDate = joined.Episodes[j].AirDay, joined.Episodes[j].AirDate
			}
			svc, s, tmdb, maze := addShowService(t)
			ctx := context.Background()
			tmdb.set(joined, "tmdb:100", "tvdb:200", "imdb:tt0100")
			maze.set(split, "tvmaze:300", "tvdb:200", "imdb:tt0100")
			lf := addShowFolder(t, s)
			season := filepath.Join(lf.Path, "Lab Show (2025)", "Season 1")
			writeFile(t, filepath.Join(season, "Lab Show - S01E15 - "+c.title+".mkv"), "first part")
			res, err := svc.Adopt(ctx, lf.ID, []library.AdoptChoice{{Folder: "Lab Show (2025)", ID: "tmdb:100"}}, domain.System)
			if err != nil || res[0].Error != "" {
				t.Fatalf("adopt: %+v %v", res, err)
			}
			writeFile(t, filepath.Join(season, part2), "second")
			if _, err := svc.RescanTitle(ctx, res[0].TitleID, domain.System); err != nil {
				t.Fatal(err)
			}
			if c.placed != "" {
				id := res[0].TitleID
				var file, episode int64
				if err := s.Read().QueryRow("SELECT f.id, s.item_id FROM files f JOIN slots s ON s.file_id = f.id WHERE f.relative_path LIKE ?",
					"%"+c.title+".mkv").Scan(&file, &episode); err != nil {
					t.Fatal(err)
				}
				if _, err := svc.UnmatchLeftovers(ctx, id, []int64{file}, domain.System); err != nil {
					t.Fatal(err)
				}
				if c.placed == "hand" {
					out, err := svc.MatchLeftovers(ctx, id, []library.LeftoverMatch{{FileID: file, EpisodeIDs: []int64{episode}}}, false, domain.System)
					if err != nil || !out[0].Linked {
						t.Fatalf("match: %+v %v", out, err)
					}
				} else {
					// An import leaves alone what a person let go: this file is
					// one the first scan could not place.
					if err := s.Write(ctx, func(tx *sql.Tx) error {
						_, err := tx.Exec("UPDATE files SET leftover_reason = 'season_numbered_otherwise' WHERE id = ?", file)
						return err
					}); err != nil {
						t.Fatal(err)
					}
					e := joined.Episodes[14]
					old := map[string][]library.OldEpisode{"Lab Show - S01E15 - " + c.title + ".mkv": {{Season: 1, Number: 15, AirDate: e.AirDay, Title: e.Name}}}
					placed, _, err := svc.PlaceByOldEpisodes(ctx, id, lf.ID, "Lab Show (2025)", old, true, domain.System)
					if err != nil || placed != 1 {
						t.Fatalf("old app: placed %d, %v", placed, err)
					}
				}
			}
			if _, err := svc.SwitchSource(ctx, res[0].TitleID, "tvmaze", domain.System); err != nil {
				t.Fatal(err)
			}
			// The switch asks for the rescan itself.
			if got := countJobs(t, s, library.KindRescanTitle); got != 1 {
				t.Errorf("%d rescans queued, want 1", got)
			}
			if _, err := svc.RescanTitle(ctx, res[0].TitleID, domain.System); err != nil {
				t.Fatal(err)
			}
			on := func(file string) (out string) {
				t.Helper()
				if err := s.Read().QueryRow(`SELECT coalesce(group_concat(n, ' '), '') FROM (SELECT json_extract(i.numbers, '$.episode') AS n FROM files f
					JOIN slots s ON s.file_id = f.id JOIN items i ON i.id = s.item_id WHERE f.relative_path LIKE ? ORDER BY n)`, "%"+file).Scan(&out); err != nil {
					t.Fatal(err)
				}
				return out
			}
			if got := on(c.title + ".mkv"); got != c.first {
				t.Errorf("first file fills %q, want %q", got, c.first)
			}
			if got := on(part2); got != c.second {
				t.Errorf("second file fills %q, want %q", got, c.second)
			}
		})
	}
}
