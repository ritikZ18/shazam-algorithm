package audio

import (
	"bufio"
	"bytes"
	"errors"
	"math"
	"testing"
)

const testMaxBytes = 64 << 20

// TestDecodeWAVEncodings covers every sample encoding the parser claims to support.
// Tolerance scales with bit depth because quantisation error is the whole difference
// between an 8-bit and a 32-bit file.
func TestDecodeWAVEncodings(t *testing.T) {
	const rate = 44100
	signal := sine(440, 0.05, rate, 0.5)

	tests := []struct {
		name      string
		format    uint16
		bits      int
		tolerance float64
	}{
		{"pcm8", wavFormatPCM, 8, 1.0 / scale8},
		{"pcm16", wavFormatPCM, 16, 1.0 / scale16},
		{"pcm24", wavFormatPCM, 24, 1.0 / scale24},
		{"pcm32", wavFormatPCM, 32, 1.0 / scale32},
		{"float32", wavFormatIEEEFloat, 32, 1e-7},
		{"float64", wavFormatIEEEFloat, 64, 1e-12},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw := newWAVBuilder(rate, 1).encoding(tc.format, tc.bits).mono(signal).bytes(t)

			got, err := decodeWAV(bytes.NewReader(raw), testMaxBytes)
			if err != nil {
				t.Fatalf("decodeWAV: %v", err)
			}
			if got.SampleRate != rate {
				t.Errorf("SampleRate = %d, want %d", got.SampleRate, rate)
			}
			if got.Channels != 1 {
				t.Errorf("Channels = %d, want 1", got.Channels)
			}
			if len(got.Samples) != len(signal) {
				t.Fatalf("len(Samples) = %d, want %d", len(got.Samples), len(signal))
			}
			for i, want := range signal {
				if math.Abs(got.Samples[i]-want) > tc.tolerance {
					t.Fatalf("sample %d = %v, want %v (tolerance %v)", i, got.Samples[i], want, tc.tolerance)
				}
			}
		})
	}
}

// TestDecodeWAVExtensible checks WAVE_FORMAT_EXTENSIBLE, which 24-bit and
// multichannel files use routinely. Rejecting tag 0xFFFE would turn valid audio away.
func TestDecodeWAVExtensible(t *testing.T) {
	const rate = 44100
	signal := sine(440, 0.02, rate, 0.5)

	b := newWAVBuilder(rate, 1).encoding(wavFormatPCM, 24).mono(signal)
	b.extensible = true

	got, err := decodeWAV(bytes.NewReader(b.bytes(t)), testMaxBytes)
	if err != nil {
		t.Fatalf("decodeWAV: %v", err)
	}
	if len(got.Samples) != len(signal) {
		t.Fatalf("len(Samples) = %d, want %d", len(got.Samples), len(signal))
	}
	if math.Abs(got.Peak()-0.5) > 1e-3 {
		t.Errorf("Peak = %v, want ~0.5", got.Peak())
	}
}

// TestDecodeWAVChunkLayout is the golden case from the plan: the parser must walk
// the chunk list rather than assume fmt at 12 and data at 36. The odd-sized chunk
// also verifies the word-alignment pad byte is consumed.
func TestDecodeWAVChunkLayout(t *testing.T) {
	const rate = 22050
	signal := sine(1000, 0.02, rate, 0.25)

	b := newWAVBuilder(rate, 1).mono(signal)
	b.beforeFmt = []rawChunk{{"JUNK", bytes.Repeat([]byte{0}, 28)}}
	b.before = []rawChunk{
		{"LIST", []byte("INFOINAM\x04\x00\x00\x00test")},
		{"fact", []byte{0x10, 0x00, 0x00, 0x00}},
		{"bext", bytes.Repeat([]byte{0x41}, 7)}, // odd size: forces a pad byte
	}

	got, err := decodeWAV(bytes.NewReader(b.bytes(t)), testMaxBytes)
	if err != nil {
		t.Fatalf("decodeWAV: %v", err)
	}
	if got.SampleRate != rate {
		t.Errorf("SampleRate = %d, want %d", got.SampleRate, rate)
	}
	if len(got.Samples) != len(signal) {
		t.Errorf("len(Samples) = %d, want %d", len(got.Samples), len(signal))
	}
}

// TestDecodeWAVStereoDownmix checks that channels are averaged, not dropped.
// Opposed channels must cancel; that is the property that proves interleaving is
// being read correctly rather than the left channel simply being taken.
func TestDecodeWAVStereoDownmix(t *testing.T) {
	const rate = 8000
	left := sine(440, 0.02, rate, 0.5)
	right := make([]float64, len(left))
	for i, v := range left {
		right[i] = -v
	}

	raw := newWAVBuilder(rate, 2).interleave(left, right).bytes(t)
	got, err := decodeWAV(bytes.NewReader(raw), testMaxBytes)
	if err != nil {
		t.Fatalf("decodeWAV: %v", err)
	}
	if got.Channels != 2 {
		t.Errorf("Channels = %d, want 2 (the original count, pre-downmix)", got.Channels)
	}
	if len(got.Samples) != len(left) {
		t.Fatalf("len(Samples) = %d, want %d frames", len(got.Samples), len(left))
	}
	if peak := got.Peak(); peak > 1.0/scale16 {
		t.Errorf("Peak = %v, want ~0: opposed channels should cancel", peak)
	}
}

// TestDecodeWAVUnsizedData covers WAV written to a pipe, where the writer could not
// seek back to patch in the real length. ffmpeg's output always looks like this, so
// getting it wrong breaks every non-WAV format at once.
func TestDecodeWAVUnsizedData(t *testing.T) {
	const rate = 44100
	signal := sine(440, 0.02, rate, 0.5)

	for _, tc := range []struct {
		name string
		size int64
	}{
		{"streaming_sentinel", streamingSize},
		{"zero", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newWAVBuilder(rate, 1).mono(signal)
			b.sizeField = tc.size

			got, err := decodeWAV(bytes.NewReader(b.bytes(t)), testMaxBytes)
			if err != nil {
				t.Fatalf("decodeWAV: %v", err)
			}
			if len(got.Samples) != len(signal) {
				t.Errorf("len(Samples) = %d, want %d", len(got.Samples), len(signal))
			}
		})
	}
}

// TestDecodeWAVTruncatedData keeps a file that was cut short usable: it should yield
// the audio it does contain rather than failing outright.
func TestDecodeWAVTruncatedData(t *testing.T) {
	const rate = 44100
	signal := sine(440, 0.02, rate, 0.5)

	b := newWAVBuilder(rate, 1).mono(signal)
	b.sizeField = int64(len(signal)*2 + 5000) // claims more data than follows

	got, err := decodeWAV(bytes.NewReader(b.bytes(t)), testMaxBytes)
	if err != nil {
		t.Fatalf("decodeWAV: %v", err)
	}
	if len(got.Samples) != len(signal) {
		t.Errorf("len(Samples) = %d, want %d", len(got.Samples), len(signal))
	}
}

// TestDecodeWAVPartialFrame checks that a byte-level truncation drops the incomplete
// frame instead of shifting every channel by one sample.
func TestDecodeWAVPartialFrame(t *testing.T) {
	const rate = 8000
	left := sine(440, 0.01, rate, 0.5)
	right := sine(880, 0.01, rate, 0.5)

	raw := newWAVBuilder(rate, 2).interleave(left, right).bytes(t)
	raw = raw[:len(raw)-3] // cut mid-frame

	got, err := decodeWAV(bytes.NewReader(raw), testMaxBytes)
	if err != nil {
		t.Fatalf("decodeWAV: %v", err)
	}
	if len(got.Samples) != len(left)-1 {
		t.Errorf("len(Samples) = %d, want %d", len(got.Samples), len(left)-1)
	}
}

func TestDecodeWAVErrors(t *testing.T) {
	valid := newWAVBuilder(44100, 1).mono(sine(440, 0.01, 44100, 0.5)).bytes(t)

	tests := []struct {
		name  string
		input []byte
		want  error
	}{
		{"empty", nil, ErrMalformedWAV},
		{"truncated_header", valid[:8], ErrMalformedWAV},
		{"not_riff", append([]byte("XXXX"), valid[4:]...), ErrMalformedWAV},
		{"not_wave", func() []byte {
			b := append([]byte(nil), valid...)
			copy(b[8:12], "AVI ")
			return b
		}(), ErrMalformedWAV},
		{"no_data_chunk", valid[:36], ErrMalformedWAV},
		{"header_only", valid[:12], ErrMalformedWAV},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decodeWAV(bytes.NewReader(tc.input), testMaxBytes); !errors.Is(err, tc.want) {
				t.Errorf("decodeWAV error = %v, want %v", err, tc.want)
			}
		})
	}
}

// TestDecodeWAVDataBeforeFmt rejects a stream whose data chunk arrives first: the
// bytes cannot be interpreted without a format, and guessing would be worse.
func TestDecodeWAVDataBeforeFmt(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	buf.Write([]byte{0x24, 0x00, 0x00, 0x00})
	buf.WriteString("WAVE")
	writeChunk(&buf, "data", []byte{1, 2, 3, 4})

	if _, err := decodeWAV(bytes.NewReader(buf.Bytes()), testMaxBytes); !errors.Is(err, ErrMalformedWAV) {
		t.Errorf("decodeWAV error = %v, want ErrMalformedWAV", err)
	}
}

func TestDecodeWAVUnsupportedEncoding(t *testing.T) {
	b := newWAVBuilder(44100, 1).mono(sine(440, 0.01, 44100, 0.5))
	b.bits = 16
	raw := b.bytes(t)
	raw[20] = 0x63 // an unknown format tag in the fmt chunk

	_, err := decodeWAV(bytes.NewReader(raw), testMaxBytes)
	if err == nil {
		t.Fatal("decodeWAV: want an error for an unknown format tag")
	}
}

// TestDecodeWAVEmptyData is separated from the malformed cases: the file is
// structurally fine, it simply carries no audio.
func TestDecodeWAVEmptyData(t *testing.T) {
	raw := newWAVBuilder(44100, 1).mono(nil).bytes(t)
	if _, err := decodeWAV(bytes.NewReader(raw), testMaxBytes); !errors.Is(err, ErrNoAudio) {
		t.Errorf("decodeWAV error = %v, want ErrNoAudio", err)
	}
}

// TestWriteWAVRoundTrip is exact, not approximate: the conversion scales are powers
// of two in both directions, so a value that survived a 16-bit decode must re-encode
// to the identical float.
func TestWriteWAVRoundTrip(t *testing.T) {
	const rate = 44100
	original := newAudioData(sine(440, 0.1, rate, 0.8), rate, 1)

	var buf bytes.Buffer
	if err := WriteWAV(&buf, original); err != nil {
		t.Fatalf("WriteWAV: %v", err)
	}
	first, err := decodeWAV(bytes.NewReader(buf.Bytes()), testMaxBytes)
	if err != nil {
		t.Fatalf("decodeWAV: %v", err)
	}

	var second bytes.Buffer
	if err := WriteWAV(&second, first); err != nil {
		t.Fatalf("WriteWAV (second): %v", err)
	}
	again, err := decodeWAV(bytes.NewReader(second.Bytes()), testMaxBytes)
	if err != nil {
		t.Fatalf("decodeWAV (second): %v", err)
	}

	if first.SampleRate != rate || first.Channels != 1 {
		t.Errorf("round-trip changed format: rate %d, channels %d", first.SampleRate, first.Channels)
	}
	if len(again.Samples) != len(first.Samples) {
		t.Fatalf("len changed: %d then %d", len(first.Samples), len(again.Samples))
	}
	for i := range first.Samples {
		if first.Samples[i] != again.Samples[i] {
			t.Fatalf("sample %d changed on re-encode: %v then %v", i, first.Samples[i], again.Samples[i])
		}
	}
	// The first pass quantises, so it is only accurate to one 16-bit step.
	for i, want := range original.Samples {
		if math.Abs(first.Samples[i]-want) > 1.0/scale16 {
			t.Fatalf("sample %d = %v, want %v within one LSB", i, first.Samples[i], want)
		}
	}
}

func TestWriteWAVRejectsBadRate(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteWAV(&buf, &AudioData{Samples: []float64{0.1}, SampleRate: 0}); err == nil {
		t.Error("WriteWAV: want an error for a zero sample rate")
	}
}

// TestPeekWAVFormatDoesNotConsume is the property the ffmpeg fallback depends on:
// after inspecting the header, the stream must still be complete.
func TestPeekWAVFormatDoesNotConsume(t *testing.T) {
	const rate = 22050
	signal := sine(440, 0.02, rate, 0.5)
	raw := newWAVBuilder(rate, 1).mono(signal).bytes(t)

	br := bufio.NewReaderSize(bytes.NewReader(raw), 64<<10)
	f, err := peekWAVFormat(br)
	if err != nil {
		t.Fatalf("peekWAVFormat: %v", err)
	}
	if f.SampleRate != rate || f.Channels != 1 || f.BitsPerSample != 16 {
		t.Errorf("peeked format = %+v", f)
	}

	got, err := decodeWAV(br, testMaxBytes)
	if err != nil {
		t.Fatalf("decodeWAV after peek: %v", err)
	}
	if len(got.Samples) != len(signal) {
		t.Errorf("len(Samples) = %d, want %d: peek consumed input", len(got.Samples), len(signal))
	}
}

func TestPeekWAVFormatRejectsNonWAV(t *testing.T) {
	br := bufio.NewReaderSize(bytes.NewReader([]byte("ID3\x04\x00\x00\x00\x00\x00\x00fake mp3")), 64<<10)
	if _, err := peekWAVFormat(br); !errors.Is(err, ErrMalformedWAV) {
		t.Errorf("peekWAVFormat error = %v, want ErrMalformedWAV", err)
	}
}
