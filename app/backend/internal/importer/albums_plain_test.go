package importer

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// plainSetup is a download of one stereo 24-bit AIFF or WAV file that plays
// this many seconds, for a track of 10 seconds. Its samples hold what looks
// like two MP3 frames of 32 kbit/s, by which a track would play 4 minutes.
func plainSetup(t *testing.T, name string, seconds int) albumWorld {
	t.Helper()
	w := albumSetup(t, 1, name)
	if err := w.s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE items SET length_ms = 10000 WHERE kind = 'track'")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	const rate = 16000
	sound := make([]byte, seconds*rate*6)
	frame := []byte{0xFF, 0xFB, 0x10, 0x00}
	copy(sound[600:], frame)
	copy(sound[600+144*32000/44100:], frame)
	var b bytes.Buffer
	put := func(order binary.ByteOrder, v ...any) {
		for _, x := range v {
			if err := binary.Write(&b, order, x); err != nil {
				t.Fatal(err)
			}
		}
	}
	n := uint32(len(sound))
	if filepath.Ext(name) == ".wav" {
		put(binary.LittleEndian, []byte("RIFF"), n+36, []byte("WAVEfmt "), uint32(16), uint16(1), uint16(2), uint32(rate), uint32(rate*6), uint16(6), uint16(24), []byte("data"), n)
	} else {
		// 16000 as an 80-bit float is 0x400C and 0xFA00 with zeros after it.
		put(binary.BigEndian, []byte("FORM"), n+46, []byte("AIFFCOMM"), uint32(18), uint16(2), n/6, uint16(24), uint16(0x400C), uint64(0xFA00)<<48, []byte("SSND"), n+8, uint64(0))
	}
	b.Write(sound)
	if err := os.WriteFile(filepath.Join(w.dl, albumRel, name), b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return w
}

// A WAV or AIFF file as long as its track is taken, whatever its samples look like.
func TestAlbumImportTakesPlainTrack(t *testing.T) {
	for _, name := range []string{"Night Train.aiff", "Night Train.wav"} {
		t.Run(filepath.Ext(name), func(t *testing.T) {
			w := plainSetup(t, name, 10)
			imp, err := (&Importer{Store: w.s}).Import(context.Background(), w.dlID, false, domain.System)
			if err != nil {
				t.Fatal(err)
			}
			if st := w.state(t, 2); st != mediafiles.SlotInLibrary {
				t.Fatalf("track 3: %s, want in the library (%+v)", st, imp.Plan)
			}
		})
	}
}

// A whole album in one WAV or AIFF file is refused for a single track, as a FLAC is.
func TestAlbumImportRefusesWholeAlbumPlain(t *testing.T) {
	for _, name := range []string{"Night Train.aiff", "Night Train.wav"} {
		t.Run(filepath.Ext(name), func(t *testing.T) {
			plainSetup(t, name, 180).wholeAlbumRefused(t, "plays 3 minutes")
		})
	}
}
