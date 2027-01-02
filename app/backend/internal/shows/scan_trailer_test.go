package shows

import (
	"context"
	"database/sql"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/importer"
	"github.com/HolyArrs/holyarrs/app/backend/internal/library"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
	"github.com/HolyArrs/holyarrs/app/backend/internal/metadata"
)

// adoptedSeason adopts the lab show with only its second episode, plus the
// extra files, and gives the season folder and the title.
func adoptedSeason(t *testing.T, extra ...string) (*Service, *database.Store, string, int64) {
	t.Helper()
	svc, s, _, _ := addShowService(t)
	lf := addShowFolder(t, s)
	show := filepath.Join(lf.Path, "Lab Show (2025)", "Season 1")
	writeFile(t, filepath.Join(show, "Lab Show - S01E02 - Second.mkv"), strings.Repeat("b", 200))
	for _, name := range extra {
		writeFile(t, filepath.Join(show, name), strings.Repeat("t", 100))
	}
	res, err := svc.Adopt(context.Background(), lf.ID, []library.AdoptChoice{{Folder: "Lab Show (2025)", ID: "tmdb:100"}}, domain.System)
	if err != nil || res[0].Error != "" {
		t.Fatalf("adopt: %+v %v", res, err)
	}
	return svc, s, show, res[0].TitleID
}

// linked is the name of the file of an episode's Slot, "" for none.
func linked(t *testing.T, s *database.Store, titleID int64, ep string) string {
	t.Helper()
	var rel string
	_ = s.Read().QueryRow(`SELECT f.relative_path FROM slots sl JOIN files f ON f.id = sl.file_id WHERE sl.id = ?`, episodes(t, s, titleID)[ep].SlotID).Scan(&rel)
	if rel == "" {
		return ""
	}
	return filepath.Base(rel)
}

// A trailer named with an episode's number is not adopted as the episode (#3785).
func TestAdoptLeavesBonusVideos(t *testing.T) {
	_, s, _, id := adoptedSeason(t, "Lab.Show.S01E01.Trailer.1080p.WEB.mp4")
	if linked(t, s, id, "S01E02") == "" {
		t.Fatal("the episode was not adopted")
	}
	if got := linked(t, s, id, "S01E01"); got != "" {
		t.Fatal("adopting took as the episode:", got)
	}
}

// Nor does Scan folder link one, also one of the release group Extra; the real
// episode beside them is linked.
func TestScanLeavesBonusVideos(t *testing.T) {
	svc, s, show, id := adoptedSeason(t)
	for _, name := range []string{"Lab.Show.S01E01.Trailer.1080p.WEB.H264-EXTRA.mkv", "Lab.Show.S01E01.Featurette.mkv", "Lab Show - S01E01 - Behind the Scenes.mkv"} {
		writeFile(t, filepath.Join(show, name), "x")
	}
	scan := func() {
		t.Helper()
		if _, err := svc.RescanTitle(context.Background(), id, domain.System); err != nil {
			t.Fatal(err)
		}
	}
	scan()
	scan()
	if got := linked(t, s, id, "S01E01"); got != "" {
		t.Fatal("Scan folder took as the episode:", got)
	}
	var reason string
	if err := s.Read().QueryRow("SELECT leftover_reason FROM files WHERE relative_path LIKE '%Featurette.mkv'").Scan(&reason); err != nil || reason != "extra" {
		t.Fatalf("leftover reason %q, %v", reason, err)
	}
	const real = "Lab.Show.S01E01.1080p.WEB-DL.H264-EXTRA.mkv"
	writeFile(t, filepath.Join(show, real), strings.Repeat("a", 50))
	scan()
	if got := linked(t, s, id, "S01E01"); got != real {
		t.Fatalf("linked %q", got)
	}
}

// A file whose running time cannot be compared is the episode when it is too
// big to be a clip.
func TestScanTakesBigVideoItCannotMeasure(t *testing.T) {
	svc, s, show, id := adoptedSeason(t)
	const name = "Lab.Show.S01E01.Interview.1080p.wmv"
	writeFile(t, filepath.Join(show, name), "w")
	if err := os.Truncate(filepath.Join(show, name), mediafiles.SampleBelow); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RescanTitle(context.Background(), id, domain.System); err != nil {
		t.Fatal(err)
	}
	if got := linked(t, s, id, "S01E01"); got != name {
		t.Fatalf("linked %q", got)
	}
}

// With no running time known a file's own length decides, whatever its size: a
// few minutes is a trailer, a five-minute show's episode is not.
func TestScanJudgesByLengthWithoutRunningTime(t *testing.T) {
	for name, c := range map[string]struct {
		secs  int
		size  int64
		taken bool
	}{
		"Lab.Show.S01E01.Trailer.2160p.WEB-DL.mp4": {150, 200_000_000, false},
		"Lab.Show.S01E01.Interview.1080p.WEB.mp4":  {285, 40_000_000, true},
		"Lab.Show.S01E01.Interview.2160p.WEB.mp4":  {285, 200_000_000, true},
		"Lab.Show.S01E01.Featurette.1080p.WEB.mp4": {150, 40_000_000, false},
		"Lab.Show.S01E01.1080p.WEB.H264-EXTRA.mp4": {150, 40_000_000, true},
		"Lab.Show.S01E01.Bonus.1080p.WEB-DL.mp4":   {1300, 90_000_000, true},
	} {
		t.Run(name, func(t *testing.T) {
			svc, s, show, id := adoptedSeason(t)
			if err := s.Write(context.Background(), func(tx *sql.Tx) error {
				_, err := tx.Exec("UPDATE items SET runtime = NULL")
				if err == nil {
					_, err = tx.Exec("UPDATE titles SET runtime_minutes = 0")
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
			p := filepath.Join(show, name)
			writeLongMP4(t, p, c.secs)
			growMP4(t, p, c.size)
			if info, _ := mediafiles.Inspect(p); int(info.Duration.Seconds()) != c.secs {
				t.Fatalf("the test file plays %v", info.Duration)
			}
			if _, err := svc.RescanTitle(context.Background(), id, domain.System); err != nil {
				t.Fatal(err)
			}
			if got := linked(t, s, id, "S01E01"); (got == name) != c.taken {
				t.Fatalf("linked %q, want taken %v", got, c.taken)
			}
		})
	}
}

// growMP4 adds size bytes of pictures to an MP4.
func growMP4(t *testing.T, file string, size int64) {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, file, string(append(binary.BigEndian.AppendUint32(b, uint32(size)), "mdat"...)))
	if err := os.Truncate(file, int64(len(b))+size); err != nil {
		t.Fatal(err)
	}
}

// Specials are where such videos belong, and an episode nobody named may be
// called by such a word.
func TestBonusRuleLeavesSpecialsAndUnnamedEpisodes(t *testing.T) {
	sh := metadata.Show{Name: "Lab Show", Episodes: []metadata.Episode{{Season: 0, Number: 1, Name: "Making Of"}, {Season: 1, Number: 1}, {Season: 1, Number: 2, Name: "Two"}, {Season: 1, Number: 3, Name: "Three"}}}
	files := []library.AdoptVideo{{Path: "Lab.Show.S00E01.Trailer.mkv", Size: 1}, {Path: "Lab.Show.S01E01.Trailer.mkv", Size: 1}, {Path: "Lab.Show.S01E02.Trailer.mkv", Size: 1}, {Path: "Lab.Show.S01E03.1080p.WEB-EXTRA[rartv].mkv", Size: 1}}
	for _, f := range mapEpisodeFiles(files, sh, mediafiles.OrderAired, t.TempDir()) {
		if left := f.Why == importer.BonusNote; left != strings.Contains(f.Path, "S01E02") {
			t.Errorf("%s: why %q", f.Path, f.Why)
		}
	}
}

// A file that plays in full is the episode whatever its name says.
func TestScanTakesFullLengthVideoNamedLikeABonus(t *testing.T) {
	svc, s, _, _ := addShowService(t)
	ctx := context.Background()
	lf := addShowFolder(t, s)
	show := filepath.Join(lf.Path, "Lab Show (2025)", "Season 1")
	writeFile(t, filepath.Join(show, "Lab Show - S01E02 - Second.mkv"), "b")
	res, err := svc.Adopt(ctx, lf.ID, []library.AdoptChoice{{Folder: "Lab Show (2025)", ID: "tmdb:100"}}, domain.System)
	if err != nil || res[0].Error != "" {
		t.Fatalf("adopt: %+v %v", res, err)
	}
	if err := s.Write(ctx, func(tx *sql.Tx) error { _, err := tx.Exec("UPDATE items SET runtime = 1"); return err }); err != nil {
		t.Fatal(err)
	}
	writeLongMP4(t, filepath.Join(show, "Lab.Show.S01E01.Interview.1080p.WEB-EXTRA.mp4"), 60)
	if _, err := svc.RescanTitle(ctx, res[0].TitleID, domain.System); err != nil {
		t.Fatal(err)
	}
	if sl := slotRow(t, s, episodes(t, s, res[0].TitleID)["S01E01"].SlotID); sl.FileID == nil {
		t.Fatal("a full-length video was left out for its name")
	}
}

// writeLongMP4 writes an MP4 whose movie header says this many seconds.
func writeLongMP4(t *testing.T, file string, seconds int) {
	t.Helper()
	mvhd := make([]byte, 100)
	binary.BigEndian.PutUint32(mvhd[12:16], 1000)
	binary.BigEndian.PutUint32(mvhd[16:20], uint32(seconds*1000))
	b := append(inspectionMP4Box("ftyp", []byte("isom\x00\x00\x00\x00isom")), inspectionMP4Box("moov", append(inspectionMP4Box("mvhd", mvhd), inspectionMP4Track("soun", "mp4a", "en", "eng")...))...)
	writeFile(t, file, string(b))
}
