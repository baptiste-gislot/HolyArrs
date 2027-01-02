package tags

import (
	"encoding/binary"
	"io"
	"math"
)

// maxChunks is how many chunks of a WAV or AIFF file are looked at.
const maxChunks = 256

// chunkLength is the play length of the WAV or AIFF file that starts at start;
// 0 for any other file, and for sound that is packed other than MP3 in a WAV.
// may tells whether to search it for MP3 frames: only a file named so, unless it
// is plain sound.
func chunkLength(r io.ReadSeeker, start, size int64, named bool) (ms int, may bool) {
	var h [12]byte
	if _, err := r.Seek(start, io.SeekStart); err != nil {
		return 0, named
	}
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, named
	}
	switch id, kind := string(h[:4]), string(h[8:]); {
	case id == "FORM" && (kind == "AIFF" || kind == "AIFC"):
		return aiffLength(r, start+12, size, kind == "AIFC"), false
	case (id == "RIFF" || id == "RF64" || id == "BW64") && kind == "WAVE":
		ms, mp3 := wavLength(r, start+12, size)
		return ms, mp3 && named
	}
	return 0, named
}

// eachChunk calls f with the name and size of every chunk from at on, with r
// at the chunk's data, until f says stop or the file ends.
func eachChunk(r io.ReadSeeker, at, size int64, order binary.ByteOrder, f func(name string, at, n int64) (stop bool)) {
	for i := 0; i < maxChunks && at+8 <= size; i++ {
		var h [8]byte
		if _, err := r.Seek(at, io.SeekStart); err != nil {
			return
		}
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return
		}
		n := int64(order.Uint32(h[4:]))
		if f(string(h[:4]), at+8, n) {
			return
		}
		at += 8 + n + n&1 // chunks start on even bytes
	}
}

// aiffLength reads the COMM chunk: the number of sample frames and the sample
// rate. A packed AIFC codec counts packets there, so its length is not told.
func aiffLength(r io.ReadSeeker, at, size int64, packed bool) int {
	ms := 0
	eachChunk(r, at, size, binary.BigEndian, func(name string, _, n int64) bool {
		if name != "COMM" {
			return false
		}
		var c [22]byte
		want := 18
		if packed {
			want = 22
		}
		if n < int64(want) {
			return true
		}
		if _, err := io.ReadFull(r, c[:want]); err != nil {
			return true
		}
		width := (int64(binary.BigEndian.Uint16(c[6:8])) + 7) / 8 // bytes a sample
		if packed {
			// Some codecs tell the bits of the sound before packing.
			switch string(c[18:22]) {
			case "NONE", "twos", "sowt":
			case "raw ", "alaw", "ALAW", "ulaw", "ULAW":
				width = 1
			case "in24":
				width = 3
			case "in32", "fl32", "FL32":
				width = 4
			case "fl64", "FL64":
				width = 8
			default:
				return true
			}
		}
		// A program that wrote to a pipe puts a stand-in here, more frames than
		// the file can hold.
		frame := int64(binary.BigEndian.Uint16(c[:2])) * width
		if frames := int64(binary.BigEndian.Uint32(c[2:6])); frame > 0 && frames <= (size-at)/frame {
			ms = playMS(frames, extended(c[8:18]))
		}
		return true
	})
	return ms
}

// extended reads the whole part of an 80-bit float, as AIFF writes its sample
// rate; 0 for one that is negative or no sample rate.
func extended(b []byte) int64 {
	exp := int(binary.BigEndian.Uint16(b)) - 16383
	if exp < 0 || exp > 31 {
		return 0
	}
	return int64(binary.BigEndian.Uint64(b[2:]) >> (63 - exp))
}

// longerForm is what follows the codec in the sub-format GUID of a fmt chunk in
// its longer form, WAVE_FORMAT_EXTENSIBLE.
const longerForm = "\x00\x00\x00\x00\x10\x00\x80\x00\x00\xaa\x00\x38\x9b\x71"

// wavLength divides the size of the data chunk by the bytes a second the fmt
// chunk tells. For a packed codec that number is often made up. MPEG audio has
// the number of samples in a fact chunk, right whatever its bitrate; the length
// of other packed codecs is not told. mp3 is set when the codec is MPEG audio.
func wavLength(r io.ReadSeeker, at, size int64) (ms int, mp3 bool) {
	var perSecond, rate, samples int64
	eachChunk(r, at, size, binary.LittleEndian, func(name string, at, n int64) bool {
		switch name {
		case "fact":
			var c [4]byte
			if n >= 4 {
				if _, err := io.ReadFull(r, c[:]); err == nil {
					samples = int64(binary.LittleEndian.Uint32(c[:]))
				}
			}
		case "fmt ":
			var c [40]byte
			if n < 16 {
				return true
			}
			if _, err := io.ReadFull(r, c[:min(n, 40)]); err != nil {
				return true
			}
			codec := binary.LittleEndian.Uint16(c[:2])
			if codec == 0xFFFE && string(c[26:]) == longerForm {
				codec = binary.LittleEndian.Uint16(c[24:26])
			}
			switch codec {
			case 1, 3, 6, 7: // whole numbers, floats, A-law, mu-law
			case 0x50, 0x55: // MPEG audio, MP3
				mp3, rate = true, int64(binary.LittleEndian.Uint32(c[4:8]))
				return false
			default:
				return true
			}
			perSecond = int64(binary.LittleEndian.Uint32(c[8:12]))
			if rate, frame := binary.LittleEndian.Uint32(c[4:8]), binary.LittleEndian.Uint16(c[12:14]); int64(rate)*int64(frame) != perSecond {
				return true
			}
		case "data":
			// A program that wrote to a pipe puts a stand-in or nothing here, and
			// over 4 GB the size does not fit: the data runs to the end of the file.
			if n == 0 || size-at > math.MaxUint32 {
				n = size
			}
			if !mp3 {
				ms = playMS(min(n, size-at), perSecond)
			} else if ms = playMS(samples, rate); int64(ms) > min(n, size-at) {
				ms = 0 // under 8 kbit/s, the lowest MP3 has: a made-up number
			}
			return true
		}
		return false
	})
	return ms, mp3
}

// maxPlayMS is 12 days: no sound plays longer, and twice as much, which the
// importer's check for a whole album in one file takes, still fits a 32-bit int.
const maxPlayMS = math.MaxInt32 / 2

// playMS is n things at so many a second in milliseconds; 0 when it cannot be.
func playMS(n, perSecond int64) int {
	if n <= 0 || n > math.MaxInt64/1000 || perSecond <= 0 {
		return 0
	}
	ms := n * 1000 / perSecond
	if ms > maxPlayMS {
		return 0
	}
	return int(ms)
}
