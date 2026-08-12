package audio

import (
	"bytes"
	"testing"
)

// FuzzDecodeWAV exercises the RIFF parser against arbitrary bytes.
//
// The parser reads sizes, offsets and channel counts straight out of untrusted input
// and uses them to index and allocate, which is exactly the shape that produces
// slice-bounds panics and enormous allocations. Any input is allowed to fail; none
// is allowed to panic or hang.
func FuzzDecodeWAV(f *testing.F) {
	const rate = 44100

	f.Add(newWAVBuilder(rate, 1).mono(sine(440, 0.01, rate, 0.5)).bytes(f))
	f.Add(newWAVBuilder(rate, 2).interleave(
		sine(440, 0.01, rate, 0.5), sine(880, 0.01, rate, 0.5)).bytes(f))
	f.Add(newWAVBuilder(rate, 1).encoding(wavFormatIEEEFloat, 32).mono(sine(440, 0.01, rate, 0.5)).bytes(f))
	f.Add(newWAVBuilder(rate, 1).encoding(wavFormatPCM, 24).mono(sine(440, 0.01, rate, 0.5)).bytes(f))

	unsized := newWAVBuilder(rate, 1).mono(sine(440, 0.01, rate, 0.5))
	unsized.sizeField = streamingSize
	f.Add(unsized.bytes(f))

	extensible := newWAVBuilder(rate, 1).mono(sine(440, 0.01, rate, 0.5))
	extensible.extensible = true
	f.Add(extensible.bytes(f))

	f.Add([]byte("RIFF"))
	f.Add([]byte("RIFF\x00\x00\x00\x00WAVE"))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		// A modest cap keeps a fuzz-generated size field from turning into a
		// gigabyte allocation and masking real crashes as OOM kills.
		const maxBytes = 1 << 20

		a, err := decodeWAV(bytes.NewReader(data), maxBytes)
		if err != nil {
			return
		}
		if a.SampleRate <= 0 {
			t.Fatalf("decoded a non-positive sample rate %d", a.SampleRate)
		}
		if a.Channels <= 0 {
			t.Fatalf("decoded a non-positive channel count %d", a.Channels)
		}
		for i, s := range a.Samples {
			if s < -1 || s > 1 || s != s {
				t.Fatalf("sample %d = %v, outside [-1, 1]", i, s)
			}
		}
	})
}

// FuzzPeekWAVFormat covers the header scan separately. It walks the same untrusted
// chunk sizes as the parser but over a fixed buffer, where an arithmetic slip is a
// bounds panic rather than a read error.
func FuzzPeekWAVFormat(f *testing.F) {
	const rate = 44100

	f.Add(newWAVBuilder(rate, 1).mono(sine(440, 0.01, rate, 0.5)).bytes(f))
	f.Add([]byte("RIFF\xff\xff\xff\xffWAVEfmt \xff\xff\xff\xff"))
	f.Add([]byte("RIFF____WAVEjunk"))

	f.Fuzz(func(t *testing.T, data []byte) {
		br := newTestReader(data)
		if _, err := peekWAVFormat(br); err != nil {
			return
		}
		// Peek must never consume, whatever it decided about the bytes.
		if br.Buffered() != len(data) && len(data) <= br.Size() {
			t.Fatalf("peekWAVFormat consumed input: %d of %d bytes buffered", br.Buffered(), len(data))
		}
	})
}
