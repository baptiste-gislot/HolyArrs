package downloads

import "testing"

// A torrent's ".divx" video counts as a file the Library may hold.
func TestTorrentMediaFilesDivx(t *testing.T) {
	j := Job{Files: []File{{Name: "Show/Show - 01.divx"}, {Name: "Show/Show.nfo"}}}
	if got := torrentMediaFiles(j); len(got) != 1 || got[0].Name != "Show/Show - 01.divx" {
		t.Errorf("%+v", got)
	}
}
