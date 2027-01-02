package sources

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/jobs"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// packBehind is a show whose season pack took E02 only: E01 behind it is
// wanted again, and E03 ahead is still to come from the pack (#3620).
func packBehind(t *testing.T, state string, packs ...string) (showFix, *Searcher) {
	t.Helper()
	ts := &tvServer{answer: func(url.Values) []string { return packs }}
	f := seedShow(t, ts.start(t), func(label string, sl *mediafiles.Slot) {
		if label == "S01E02" {
			sl.State = mediafiles.SlotInLibrary
		}
	})
	packWindowShow(t, f)
	var pack []domain.PackFile
	for i, l := range []string{"S01E01", "S01E02", "S01E03"} {
		pack = append(pack, domain.PackFile{I: i, On: i == 1, Items: []int64{f.items[l]}, Slots: []int64{f.slots[l]}, Eps: []int{i + 1}})
	}
	raw, err := json.Marshal(pack)
	if err != nil {
		t.Fatal(err)
	}
	exec(t, f.fixture, `INSERT INTO downloaders (id, created_at, created_by, updated_at, updated_by, name, adapter, protocol, url)
		VALUES (7, '2026-01-01T00:00:00Z', '{}', '2026-01-01T00:00:00Z', '{}', 'q', 'qbittorrent', 'torrent', 'http://127.0.0.1:1')`)
	exec(t, f.fixture, `INSERT INTO downloads (created_at, created_by, updated_at, updated_by, downloader_id, slot_ids, external_id, progress, state, started_by, pack_files)
		VALUES ('2026-01-01T00:00:00Z', '{}', '2026-01-01T00:00:00Z', '{}', 7, json_array(?), 'p', 1, ?, '{}', ?)`, f.slots["S01E02"], state, string(raw))
	return f, &Searcher{Store: f.s, PackReady: ready(true)}
}

// takenBy says the episode's Slot was given the release.
func (f showFix) takenBy(label string, releaseID int64) bool {
	var n int
	_ = f.s.Read().QueryRow("SELECT count(*) FROM slots WHERE id = ? AND chosen_release_id = ?", f.slots[label], releaseID).Scan(&n)
	return n == 1
}

func TestPackBehindEpisodeIsSearchedWhileThePackStillBringsLaterOnes(t *testing.T) {
	const name = "Copper.Valley.S01.1080p.WEB-DL.H.264-QUILL"
	for state, open := range map[string]bool{"finished": true, "seeding": true, "downloading": false} {
		f, sr := packBehind(t, state, name)
		runKind(t, f.fixture, sr, jobs.KindSearchSlot, &domain.Subject{Type: "slot", ID: f.slots["S01E01"]}, nil)
		pack := relByName(t, f.fixture, name)
		// Only the episode behind: E03 stays with the pack already there.
		if e1, e3 := f.takenBy("S01E01", pack.ID), f.takenBy("S01E03", pack.ID); e1 != open || e3 {
			t.Errorf("%s, search E01: E01 %v, E03 %v, %v", state, e1, e3, reasonCodes(pack))
		}
		f, sr = packBehind(t, state, name)
		runKind(t, f.fixture, sr, jobs.KindSearchSlot, &domain.Subject{Type: "slot", ID: f.slots["S01E03"]}, nil)
		if r := relByName(t, f.fixture, name); r.State == "chosen" || f.takenBy("S01E03", r.ID) {
			t.Errorf("%s: E03 comes from the pack, but it was chosen again", state)
		}
		f, sr = packBehind(t, state, name)
		j := runKind(t, f.fixture, sr, jobs.KindSearchSeason, &domain.Subject{Type: "part", ID: f.parts[1]}, map[string]any{"version_id": f.verID})
		var queued int
		_ = f.s.Read().QueryRow("SELECT count(*) FROM jobs WHERE kind = ? AND json_extract(subject, '$.id') = ?", jobs.KindSearchSlot, f.slots["S01E01"]).Scan(&queued)
		if (queued == 1) != open {
			t.Errorf("%s, season search: E01 queued %d, result %+v", state, queued, j.Result)
		}
		f, sr = packBehind(t, state, name)
		runKind(t, f.fixture, sr, jobs.KindFeedCheck, nil, nil)
		pack = relByName(t, f.fixture, name)
		if e1, e3 := f.takenBy("S01E01", pack.ID), f.takenBy("S01E03", pack.ID); e1 != open || e3 {
			t.Errorf("%s, feed: E01 %v, E03 %v, %v", state, e1, e3, reasonCodes(pack))
		}
	}
}

// While the pack is still in the Downloader the episode behind comes from the
// next best pack, and from the same one once it has left (#3620).
func TestPackBehindEpisodeComesFromAnotherPackWhileTheFirstIsThere(t *testing.T) {
	const first, second = "Copper.Valley.S01.1080p.WEB-DL.H.264-QUILL", "Copper.Valley.S01.720p.WEB-DL.H.264-FEN"
	f, sr := packBehind(t, "finished", first, second)
	search := func(sr *Searcher) (got string) {
		t.Helper()
		exec(t, f.fixture, "UPDATE slots SET state = 'wanted', chosen_release_id = NULL WHERE id = ?", f.slots["S01E01"])
		exec(t, f.fixture, "UPDATE releases SET state = 'passed_over' WHERE state = 'chosen'")
		runKind(t, f.fixture, sr, jobs.KindSearchSlot, &domain.Subject{Type: "slot", ID: f.slots["S01E01"]}, nil)
		_ = f.s.Read().QueryRow("SELECT r.name FROM slots s JOIN releases r ON r.id = s.chosen_release_id WHERE s.id = ?", f.slots["S01E01"]).Scan(&got)
		return got
	}
	if got := search(sr); got != first {
		t.Fatalf("the best pack is not the first one: %q", got)
	}
	exec(t, f.fixture, "UPDATE downloads SET release_id = (SELECT id FROM releases WHERE name = ?)", first)
	sr = withDownloads(sr)
	if got := search(sr); got != second {
		t.Fatalf("with the first pack still there: %q", got)
	}
	exec(t, f.fixture, "UPDATE downloads SET state = 'cleaned'")
	if got := search(sr); got != first {
		t.Fatalf("after it left: %q", got)
	}
}
