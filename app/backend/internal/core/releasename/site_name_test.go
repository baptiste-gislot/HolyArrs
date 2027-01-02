package releasename

import "testing"

// A site's address before a video or music extension is part of the name, not
// a program (#3571). A name that ends in a program extension still is one.
func TestSiteNameBeforeTheExtension(t *testing.T) {
	for _, c := range []struct {
		name    string
		music   bool
		program bool
	}{
		{"The.Lantern.Keepers.S01E01.The.Beach.1080p.BluRay.10bit.HEVC.6CH-Quillsite.com.mkv", false, false},
		{"The.Lantern.Keepers.2021.1080p.WEB-DL.H.264-Quillsite.COM.mp4", false, false},
		{"The.Lantern.Keepers.S01E01.1080p.HDTV.H.264-Quillsite.com.ts", false, false},
		{"The.Lantern.Keepers.2021.1080p.BluRay.H.264-Quillsite.com.m2ts", false, false},
		{"The.Lantern.Keepers.2021.1080p.WEB-DL.H.264-Quillsite.com.strm", false, false},
		{"Artist - Album (2019) [Quillsite.com].com.mp3", true, false},
		{"Artist - Album (2019) [Quillsite.com].com.flac", true, false},
		{"The.Lantern.Keepers.2021.1080p.WEB-DL.H.264-QUILL.com", false, true},
		{"The.Lantern.Keepers.2021.1080p.WEB-DL.H.264-QUILL.mkv.com", false, true},
		{"The.Lantern.Keepers.2021.1080p.WEB-DL.H.264-QUILL.exe.mkv", false, true},
		{"The.Lantern.Keepers.2021.1080p.WEB-DL.H.264-QUILL.exe.com.mkv", false, true},
		{"The.Lantern.Keepers.2021.1080p.WEB-DL.H.264-QUILL.com.mkv.exe", false, true},
		{"Artist - Album (2019) x.mp3.com", true, true},
		{"Artist - Album (2019) x.exe.mp3", true, true},
	} {
		p := Parse(c.name, Hints{Music: c.music})
		if got := p.Has("executable") || p.Has("double_extension"); got != c.program {
			t.Errorf("%s: read as a program: %v, want %v", c.name, got, c.program)
		}
	}
	p := Parse("The.Lantern.Keepers.S01E01.1080p.BluRay.HEVC-Quillsite.com.mkv", Hints{})
	if p.Title.Value != "The Lantern Keepers" || !p.IsShow() || p.Group.Value != "Quillsite" {
		t.Errorf("title %q, show %v, group %q", p.Title.Value, p.IsShow(), p.Group.Value)
	}
	// A program in the file list still counts.
	p = Parse("The.Lantern.Keepers.2021.1080p.WEB-DL.H.264-Quillsite.com.mkv", Hints{FileList: []string{"setup.com"}})
	if !p.Has("executable") {
		t.Error("a program in the file list was missed")
	}
}
