package downloads

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/webserver"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

const byHandHash = "eeee000000000000000000000000000000000001"

// outsideFinished feeds one finished torrent HolyArrs did not send, linked to
// the seeded movie, whose Library copy is already there.
func outsideFinished(t *testing.T, change func(root string, j *Job)) (*dl41, string) {
	t.Helper()
	x := seed41(t, mediafiles.SlotInLibrary, "cleaned")
	root := t.TempDir()
	exec41(t, x.s, `UPDATE downloaders SET path_map = json_array(json_object('theirs', '/downloads', 'ours', ?))`, root)
	exec41(t, x.s, `INSERT INTO client_links (downloader_id, hash, name, state, title_id, slot_ids, covers, candidates, how, matched_at)
		SELECT 1, ?, 'Salt.Choir.2020.2160p-GRP', 'linked', id, '[]', '', '[]', 'auto', '' FROM titles`, byHandHash)
	j := Job{ID: byHandHash, Name: "Salt.Choir.2020.2160p-GRP", State: StateFinished, Detail: "stalledUP", Progress: 1,
		SavePath: "/downloads/movies", ContentPath: "/downloads/movies/Salt.Choir.2020.2160p-GRP"}
	if change != nil {
		change(root, &j)
	}
	x.dl.DLSync = &Sync{Store: &Store{}, DB: x.s}
	x.dl.DLSync.Store.Update(1, 0, []Job{j}, time.Now())
	return x, root
}

func outsideRow(t *testing.T, x *dl41) DownloadRow {
	t.Helper()
	for _, r := range view(t, x.srv.URL+"/api/v1/downloads/view").Downloads {
		if r.Hash == byHandHash {
			return r
		}
	}
	t.Fatal("the outside torrent is not listed")
	return DownloadRow{}
}

// A finished outside torrent matched to a title opens Import files by hand on
// its own folder, as HolyArrs sees it, even when the title has a file and
// Import matched outside downloads is off.
func TestOutsideMatchedDownloadOffersImportByHand(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(root string, j *Job)
		want   string
	}{
		"its own folder": {want: "movies/Salt.Choir.2020.2160p-GRP"},
		"one loose file": {want: "movies/salt.mkv", change: func(_ string, j *Job) { j.ContentPath = "/downloads/movies/salt.mkv" }},
		"a client that gives only the save folder and the name": {want: "movies/Salt.Choir.2020.2160p-GRP", change: func(_ string, j *Job) { j.ContentPath = "" }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x, root := outsideFinished(t, c.change)
			r := outsideRow(t, x)
			if want := filepath.Join(root, filepath.FromSlash(c.want)); !r.Linked || r.ImportFolder != want {
				t.Fatalf("linked %v folder %q, want %q", r.Linked, r.ImportFolder, want)
			}
		})
	}
}

func TestOutsideDownloadWithoutImportByHand(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(root string, j *Job)
		sql    string
	}{
		"still downloading":                {change: func(_ string, j *Job) { j.State, j.Detail, j.Progress = StateDownloading, "downloading", 0.5 }},
		"its files are being moved":        {change: func(_ string, j *Job) { j.Detail = "moving" }},
		"its files are gone":               {change: func(_ string, j *Job) { j.Detail = "missingFiles" }},
		"files loose in the save folder":   {change: func(_ string, j *Job) { j.ContentPath = "/downloads/movies/" }},
		"outside the folders import reads": {change: func(_ string, j *Job) { j.SavePath, j.ContentPath = "/elsewhere", "/elsewhere/Salt.Choir" }},
		"a path that climbs out":           {change: func(_ string, j *Job) { j.ContentPath = "/downloads/../etc/Salt.Choir" }},
		"not matched to a title":           {sql: `UPDATE client_links SET state = 'unsure', title_id = NULL`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x, _ := outsideFinished(t, c.change)
			if c.sql != "" {
				exec41(t, x.s, c.sql)
			}
			if r := outsideRow(t, x); r.ImportFolder != "" {
				t.Fatalf("offers %q", r.ImportFolder)
			}
		})
	}
}

// The import page needs the settings permission, so a person who only manages
// the Library gets no button that would be refused.
func TestOutsideImportByHandNeedsTheSettingsPermission(t *testing.T) {
	t.Parallel()
	x, _ := outsideFinished(t, nil)
	folder := func(perms ...webserver.Perm) string {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/downloads/view", nil)
		req = req.WithContext(webserver.ContextWith(req.Context(), webserver.Caller{UserID: 2, Role: webserver.RoleAdmin, Perms: perms}))
		rec := httptest.NewRecorder()
		x.dl.DownloadsView(rec, req)
		var v viewAnswer
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || len(v.Downloads) != 1 {
			t.Fatalf("%d rows, %v", len(v.Downloads), err)
		}
		return v.Downloads[0].ImportFolder
	}
	if got := folder(webserver.PermManageLibrary); got != "" {
		t.Fatalf("offers %q without the settings permission", got)
	}
	if folder(webserver.PermManageLibrary, webserver.PermSettings) == "" {
		t.Fatal("no folder with the settings permission")
	}
}
