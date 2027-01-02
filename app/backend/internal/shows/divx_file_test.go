package shows

import (
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/library"
	"github.com/HolyArrs/holyarrs/app/backend/internal/metadata"
)

// Adding an existing Library reads a ".DIVX" named by a running number as it
// reads any other video: the number is seen, and a person links the file.
func TestMapEpisodeFilesDivxRunningNumber(t *testing.T) {
	sh := metadata.Show{Name: "Mashle"}
	for n := 1; n <= 12; n++ {
		sh.Episodes = append(sh.Episodes, metadata.Episode{Season: 1, Number: n})
	}
	why := func(name string) string {
		return mapEpisodeFiles([]library.AdoptVideo{{Path: name, Size: 1 << 30}}, sh, "aired")[0].Why
	}
	if got, want := why("[G] Mashle - 05.DIVX"), why("[G] Mashle - 05.avi"); got != want {
		t.Errorf("%q, want %q", got, want)
	}
}
