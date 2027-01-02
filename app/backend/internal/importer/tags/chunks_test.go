package tags

import (
	"bytes"
	"encoding/binary"
	"math"
	"math/bits"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func chunk(order binary.AppendByteOrder, name string, data []byte) []byte {
	b := append(order.AppendUint32([]byte(name), uint32(len(data))), data...)
	if len(data)%2 == 1 {
		b = append(b, 0)
	}
	return b
}

// aiff is a stereo 24-bit AIFF file, or an AIFC file of this codec; the
// chunks of before come ahead of the sound, and COMM after it when last.
func aiff(rate, frames uint32, codec string, sound []byte, last bool, before ...[]byte) []byte {
	be := binary.BigEndian
	exp := bits.Len32(rate) - 1
	comm := be.AppendUint32([]byte{0, 2}, frames)
	comm = append(comm, 0, 24)
	comm = be.AppendUint16(comm, uint16(16383+exp))
	comm = be.AppendUint64(comm, uint64(rate)<<(63-exp))
	kind := "AIFF"
	if codec != "" {
		kind, comm = "AIFC", append(append(comm, codec...), 0, 0)
	}
	parts := append(before, chunk(be, "COMM", comm), chunk(be, "SSND", append(make([]byte, 8), sound...)))
	if last {
		n := len(parts)
		parts[n-1], parts[n-2] = parts[n-2], parts[n-1]
	}
	return chunk(be, "FORM", append([]byte(kind), bytes.Join(parts, nil)...))
}

// wav is a stereo 24-bit WAV file.
func wav(rate uint32, sound []byte, before ...[]byte) []byte {
	le := binary.LittleEndian
	f := le.AppendUint32([]byte{1, 0, 2, 0}, rate)
	f = le.AppendUint32(f, rate*6)
	f = append(f, 6, 0, 24, 0)
	parts := append(before, chunk(le, "fmt ", f), chunk(le, "data", sound))
	return chunk(le, "RIFF", append([]byte("WAVE"), bytes.Join(parts, nil)...))
}

// quiet is seconds of soft stereo 24-bit noise at 44.1 kHz. The high byte of
// every small negative sample is 0xFF, which is how an MP3 frame starts.
func quiet(seconds int, order binary.ByteOrder) []byte {
	rng := rand.New(rand.NewPCG(1, 2))
	out := make([]byte, 0, seconds*44100*6)
	for range seconds * 44100 * 2 {
		v := uint32(rng.IntN(1<<17) - 1<<16)
		if order == binary.BigEndian {
			out = append(out, byte(v>>16), byte(v>>8), byte(v))
		} else {
			out = append(out, byte(v), byte(v>>8), byte(v>>16))
		}
	}
	return out
}

func lengthOf(t *testing.T, name string, b []byte) int {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return LengthFile(p)
}

// The sound of a WAV or AIFF file is never taken for MP3 frames.
func TestLengthFilePlainSound(t *testing.T) {
	be, le := quiet(10, binary.BigEndian), quiet(10, binary.LittleEndian)
	// Without this the files below would not show the mistake.
	if mp3Length(be[:maxSync], int64(len(be))) == 0 || mp3Length(le[:maxSync], int64(len(le))) == 0 {
		t.Fatal("the sound holds nothing that looks like an MP3 frame")
	}
	for _, c := range []struct {
		name string
		b    []byte
		want int
	}{
		{"song.aiff", aiff(44100, 441000, "", be, false), 10_000},
		{"song.aif", aiff(44100, 441000, "sowt", le, false), 10_000},
		{"song.wav", wav(44100, le), 10_000},
		{"cut.aiff", aiff(44100, 441000, "", be, false)[12:], 0},
		{"song.ape", append([]byte("MAC "), be...), 0},
		{"song.wv", append([]byte("wvpk"), be...), 0},
	} {
		if got := lengthOf(t, c.name, c.b); got != c.want {
			t.Errorf("%s: %d ms, want %d", c.name, got, c.want)
		}
	}
	// Nor in a file that is only named .mp3.
	adpcm := wav(44100, le)
	adpcm[20] = 2
	for _, c := range []struct {
		name string
		b    []byte
		want int
	}{
		{"wav", wav(44100, le), 10_000},
		{"wav packed", adpcm, 0},
		{"aiff from a pipe", aiff(44100, 0x7F000000/6, "", be, false), 0},
	} {
		if got := lengthOf(t, "song.mp3", c.b); got != c.want {
			t.Errorf("%s named .mp3: %d ms, want %d", c.name, got, c.want)
		}
	}
	// An .mp3 file is still searched, whatever case its name is in.
	cbr := cbrMP3(200)
	if got, want := lengthOf(t, "song.MP3", cbr), len(cbr)*8/128; got != want {
		t.Errorf("song.MP3: %d ms, want %d", got, want)
	}
}

func TestLengthChunks(t *testing.T) {
	sound := make([]byte, 44100*6) // a second
	odd := chunk(binary.BigEndian, "NAME", []byte("odd"))
	oddLE := chunk(binary.LittleEndian, "LIST", []byte("odd"))
	size := func(b []byte, name string, n uint32) []byte {
		b = bytes.Clone(b)
		binary.LittleEndian.PutUint32(b[bytes.Index(b, []byte(name))+4:], n)
		return b
	}
	rf64 := size(wav(44100, sound, chunk(binary.LittleEndian, "ds64", make([]byte, 28))), "data", 0xFFFFFFFF)
	copy(rf64, "RF64")
	bw64 := bytes.Clone(rf64)
	copy(bw64, "BW64")
	noRate := wav(44100, sound)
	clear(noRate[28:32])
	minus := aiff(44100, 44100, "", sound, false)
	minus[bytes.Index(minus, []byte("COMM"))+16] |= 0x80
	tagged := func(tag uint16) []byte {
		b := wav(44100, sound)
		binary.LittleEndian.PutUint16(b[20:], tag)
		return b
	}
	// What comes after the sound is not part of it.
	art := chunk(binary.LittleEndian, "id3 ", sound)
	wrongRate := wav(44100, sound)
	binary.LittleEndian.PutUint32(wrongRate[28:], 44100)
	noChannels := aiff(44100, 0x7F000000, "", sound, false)
	clear(noChannels[20:22])
	infinite := aiff(44100, 44100, "", sound, false)
	copy(infinite[28:], []byte{0x7F, 0xFF})
	// Too short to hold what is read from them.
	shortFmt := append([]byte("RIFF\x00\x00\x00\x00WAVE"), chunk(binary.LittleEndian, "fmt ", wav(44100, nil)[20:34])...)
	shortFmt = append(shortFmt, chunk(binary.LittleEndian, "data", sound)...)
	shortCOMM := append([]byte("FORM\x00\x00\x00\x00AIFF"), chunk(binary.BigEndian, "COMM", []byte{0, 2, 0, 0, 0xAC, 0x44, 0, 24})...)
	shortCOMM = append(shortCOMM, chunk(binary.BigEndian, "@\x0e\xacD", sound)...)
	var many [][]byte
	for range maxChunks {
		many = append(many, chunk(binary.LittleEndian, "JUNK", nil))
	}
	avi := wav(44100, sound)
	copy(avi[8:], "AVI ")
	for codec, width := range map[string]int{
		"NONE": 3, "twos": 3, "sowt": 3, "in24": 3, "in32": 4, "fl32": 4, "FL32": 4, "fl64": 8, "FL64": 8,
		"raw ": 1, "alaw": 1, "ALAW": 1, "ulaw": 1, "ULAW": 1,
	} {
		// The second has a few more frames than the file can hold.
		for frames, want := range map[uint32]int{44100: 1000, 44200: 0} {
			b := aiff(44100, frames, codec, make([]byte, 44100*2*width), false)
			if got := length(bytes.NewReader(b), int64(len(b)), false); got != want {
				t.Errorf("aifc %s, %d frames: %d ms, want %d", codec, frames, got, want)
			}
		}
	}
	for tag, want := range map[uint16]int{1: 1000, 2: 0, 3: 1000, 6: 1000, 7: 1000, 0x11: 0, 0x55: 0, 0xFFFE: 0} {
		b := tagged(tag)
		if got := length(bytes.NewReader(b), int64(len(b)), false); got != want {
			t.Errorf("wav codec %#x: %d ms, want %d", tag, got, want)
		}
	}
	// The longer form tells the codec further on.
	longer := func(tag uint16, tail string) []byte {
		le := binary.LittleEndian
		f := bytes.Clone(wav(44100, nil)[20:36])
		le.PutUint16(f, 0xFFFE)
		f = append(f, 22, 0, 24, 0, 3, 0, 0, 0)
		f = append(le.AppendUint16(f, tag), tail...)
		return chunk(le, "RIFF", append([]byte("WAVE"), append(chunk(le, "fmt ", f), chunk(le, "data", sound)...)...))
	}
	const guid = "\x00\x00\x00\x00\x10\x00\x80\x00\x00\xaa\x00\x38\x9b\x71"
	for tag, want := range map[uint16]int{1: 1000, 2: 0, 3: 1000, 0x55: 0} {
		b := longer(tag, guid)
		if got := length(bytes.NewReader(b), int64(len(b)), false); got != want {
			t.Errorf("wav longer form, codec %#x: %d ms, want %d", tag, got, want)
		}
	}
	other := longer(1, "another codec!")
	if got := length(bytes.NewReader(other), int64(len(other)), false); got != 0 {
		t.Errorf("wav longer form, unknown codec: %d ms, want 0", got)
	}
	// Only the start of a file over 4 GB is needed.
	for _, n := range []uint32{0xFFFFFFFE, 0xFFFFFFFF} {
		big := size(wav(44100, sound), "data", n)
		if got, want := length(bytes.NewReader(big), 44+264600*20000, false), 20_000_000; got != want {
			t.Errorf("wav over 4 GB, size %#x: %d ms, want %d", n, got, want)
		}
	}
	// ds64 is not read: over 4 GB the sound runs to the end of the file.
	bigRF64 := bytes.Clone(rf64)
	if got, want := length(bytes.NewReader(bigRF64), 264600*20001, false), 20_000_999; got != want {
		t.Errorf("rf64 over 4 GB: %d ms, want %d", got, want)
	}
	// A size that did not fit, 65 minutes at 192 kHz, and art after a smaller one.
	for name, c := range map[string]struct {
		b    []byte
		size int64
		want int
	}{
		"wav size that wrapped round":       {size(wav(192000, sound), "data", uint32(1152000*3900%(1<<32))), 44 + 1152000*3900, 3_900_000},
		"wav over 2 GB with art at the end": {size(wav(44100, sound), "data", 264600*10000), 264600 * 11000, 10_000_000},
		"wav of 10 hours":                   {size(wav(44100, sound), "data", 0xFFFFFFFF), 44 + 264600*36000, 36_000_000},
	} {
		if got := length(bytes.NewReader(c.b), c.size, false); got != c.want {
			t.Errorf("%s: %d ms, want %d", name, got, c.want)
		}
	}
	if got := playMS(math.MaxInt64/264600*264600, 264600); got != 0 {
		t.Errorf("more bytes than can be counted: %d ms, want 0", got)
	}
	// A length that no sound has, and that is too big for a 32-bit int.
	slow := wav(1, sound)
	copy(slow[28:], []byte{1, 0, 0, 0, 1, 0})
	if got := length(bytes.NewReader(size(slow, "data", 0xFFFFFFFF)), 5_000_000, false); got != 0 {
		t.Errorf("wav of a byte a second: %d ms, want 0", got)
	}
	// A stand-in can be fewer frames than a big file has bytes.
	for _, codec := range []string{"", "sowt"} {
		piped := aiff(192000, 0x7F000000/6, codec, sound, false)
		if got := length(bytes.NewReader(piped), 192000*6*1000, false); got != 0 {
			t.Errorf("big aiff %s from a pipe: %d ms, want 0", codec, got)
		}
	}
	// Headers of other shapes.
	be, le := binary.BigEndian, binary.LittleEndian
	hdr := func(channels, bits uint16, frames uint32, codec string) []byte {
		b := aiff(44100, frames, codec, sound, false)
		be.PutUint16(b[20:], channels)
		be.PutUint16(b[26:], bits)
		return b
	}
	fmtN := func(n int) []byte {
		f := append(bytes.Clone(wav(44100, nil)[20:36]), make([]byte, n-16)...)
		return chunk(le, "RIFF", append([]byte("WAVE"), append(chunk(le, "fmt ", f), chunk(le, "data", sound)...)...))
	}
	at := func(b []byte, off int, v uint32) []byte { le.PutUint32(b[off:], v); return b }
	name := func(b []byte, off int, s string) []byte { copy(b[off:], s); return b }
	var junk [][]byte
	for range 100 {
		junk = append(junk, chunk(le, "JUNK", nil))
	}
	overflow := wav(44100, sound)
	at(overflow, 24, 1<<31+22050)
	at(overflow, 28, 44100)
	overflow[32] = 2
	for _, c := range []struct {
		name string
		b    []byte
		want int
	}{
		{"aiff", aiff(44100, 44100, "", sound, false), 1000},
		{"aiff 192 kHz", aiff(192000, 38400, "", sound, false), 200},
		{"aiff 8 kHz", aiff(8000, 4000, "", sound, false), 500},
		{"aiff from a pipe", aiff(44100, 0x7F000000/6, "", sound, false), 0},
		{"aiff odd chunk first", aiff(44100, 44100, "", sound, false, odd), 1000},
		{"aiff COMM last", aiff(44100, 44100, "", sound, true), 1000},
		{"aiff after id3", append(id3(3, [2]string{"TIT2", "x"}), aiff(44100, 44100, "", sound, false)...), 1000},
		{"aifc packed", aiff(44100, 44100, "ima4", sound, false), 0},
		{"aiff no frames", aiff(44100, 0, "", sound, false), 0},
		{"aiff negative rate", minus, 0},
		{"aiff cut in COMM", aiff(44100, 44100, "", nil, false)[:30], 0},
		{"wav", wav(44100, sound), 1000},
		{"wav after id3", append(id3(3, [2]string{"TIT2", "x"}), wav(44100, sound)...), 1000},
		{"wav odd chunk first", wav(44100, sound, oddLE), 1000},
		{"wav from a pipe", size(wav(44100, sound), "data", 0xFFFFFFFF), 1000},
		{"wav size not filled in", size(wav(44100, sound), "data", 0), 1000},
		{"wav cut short", wav(44100, sound)[:44+len(sound)/2], 500},
		{"wav cut from a pipe", size(wav(44100, sound), "data", 0xFFFFFFFF)[:44+len(sound)-1], 999},
		{"wav with art at the end", append(wav(44100, sound), art...), 1000},
		{"rf64", rf64, 1000},
		{"bw64", bw64, 1000},
		{"wav wrong bytes a second", wrongRate, 0},
		{"wav short fmt", shortFmt, 0},
		{"wav too many chunks", wav(44100, sound, many...), 0},
		{"aiff no channels", noChannels, 0},
		{"aiff endless rate", infinite, 0},
		{"aiff short COMM", shortCOMM, 0},
		{"wav no bytes a second", noRate, 0},
		{"wav no fmt", append([]byte("RIFF\x00\x00\x00\x00WAVE"), chunk(binary.LittleEndian, "data", sound)...), 0},
		{"riff of another kind", avi, 0},
		{"only a name", []byte("FORM"), 0},
		{"aiff mono 8-bit", hdr(1, 8, 264600, ""), 6000},
		{"aiff mono 16-bit", hdr(1, 16, 132300, ""), 3000},
		{"aiff 16-bit", hdr(2, 16, 66150, ""), 1500},
		{"aiff 20-bit, too many frames", hdr(2, 20, 55125, ""), 0},
		{"aifc in24 that says 16-bit, too many frames", hdr(2, 16, 55125, "in24"), 0},
		{"aiff 384 kHz", aiff(384000, 38400, "", sound, false), 100},
		{"aiff COMM last after a long id3", append(id3(3, [2]string{"TIT2", strings.Repeat("x", 5000)}), aiff(44100, 44100, "", sound, true)...), 1000},
		{"cut aiff after a big id3", append(append([]byte("ID3\x03\x00\x00\x00\x7A\x09\x00"), make([]byte, 0x7A<<14|9<<7)...), hdr(2, 24, 300000, "")...), 0},
		{"wav fmt of 18 bytes", fmtN(18), 1000},
		{"wav fmt of 60 bytes", fmtN(60), 1000},
		{"wav too many bytes a second", at(wav(44100, sound), 28, 529200), 0},
		{"wav rate past 32 bits", overflow, 0},
		{"big-endian wav", name(wav(44100, sound), 0, "RIFX"), 0},
		{"iff of another kind", name(aiff(44100, 44100, "", sound, false), 8, "8SVX"), 0},
		{"aiff without FORM", name(aiff(44100, 44100, "", sound, false), 0, "XXXX"), 0},
		{"wav 100 chunks first", wav(44100, sound, junk...), 1000},
	} {
		if got := length(bytes.NewReader(c.b), int64(len(c.b)), false); got != c.want {
			t.Errorf("%s: %d ms, want %d", c.name, got, c.want)
		}
	}
}

// An .mp3 file can carry its frames in a RIFF file; they are still found there.
func TestLengthMP3InRIFF(t *testing.T) {
	cbr := cbrMP3(200)
	inWAV := wav(44100, cbr)
	binary.LittleEndian.PutUint16(inWAV[20:], 0x55)
	for name, b := range map[string][]byte{
		"RMP3": append([]byte("RIFF\x00\x00\x00\x00RMP3data\x00\x00\x00\x00"), cbr...),
		"WAVE": inWAV,
	} {
		if got, want := lengthOf(t, "song.mp3", b), len(cbr)*8/128; got != want {
			t.Errorf("%s: %d ms, want %d", name, got, want)
		}
	}
}

// MP3 in a WAV file is not searched: its bitrate may vary, with a quiet start
// far under the rest. The fact chunk tells the samples.
func TestLengthWAVHoldingMP3(t *testing.T) {
	fact := func(samples uint32) []byte {
		return chunk(binary.LittleEndian, "fact", binary.LittleEndian.AppendUint32(nil, samples))
	}
	for _, c := range []struct {
		name  string
		extra [][]byte
		want  int
	}{
		// By the first frame's bitrate these frames would play 5212 ms.
		{"variable bitrate, quiet start", [][]byte{fact(441000)}, 10_000},
		{"no fact", nil, 0},
		{"fact 0", [][]byte{fact(0)}, 0},
		{"fact no sound has", [][]byte{fact(0xFFFFFFFF)}, 0},
		{"fact cut short", [][]byte{chunk(binary.LittleEndian, "fact", []byte{1, 2})}, 0},
	} {
		b := wav(44100, cbrMP3(200), c.extra...)
		binary.LittleEndian.PutUint16(b[bytes.Index(b, []byte("fmt "))+8:], 0x55)
		if got := lengthOf(t, "song.wav", b); got != c.want {
			t.Errorf("%s: %d ms, want %d", c.name, got, c.want)
		}
	}
}
