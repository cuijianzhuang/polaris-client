package rd

import (
	"bytes"
	"testing"
)

func nal(typ byte, payload ...byte) []byte {
	out := []byte{0, 0, 0, 1, typ}
	return append(out, payload...)
}

func TestH264SplitterAccessUnits(t *testing.T) {
	sps := nal(7, 0x64, 0x00)
	pps := nal(8, 0xee)
	idr := nal(5, 0x88, 0x84)
	p1 := nal(1, 0x9a)
	p2 := nal(1, 0x9b)
	stream := bytes.Join([][]byte{sps, pps, idr, p1, p2}, nil)

	// Feed in awkward chunks, including splits inside start codes.
	sp := &h264Splitter{}
	var units [][]byte
	for i := 0; i < len(stream); i += 3 {
		end := i + 3
		if end > len(stream) {
			end = len(stream)
		}
		units = append(units, sp.Feed(stream[i:end])...)
	}
	units = append(units, sp.Flush()...)
	if len(units) != 3 {
		t.Fatalf("want 3 access units (keyframe + 2 frames), got %d", len(units))
	}
	if !bytes.Equal(units[0], bytes.Join([][]byte{sps, pps, idr}, nil)) {
		t.Fatalf("first unit should group SPS+PPS+IDR: %x", units[0])
	}
	if !bytes.Equal(units[1], p1) || !bytes.Equal(units[2], p2) {
		t.Fatalf("frame units wrong: %x / %x", units[1], units[2])
	}
}

func TestH264SplitterAUD(t *testing.T) {
	aud := nal(9, 0xf0)
	idr := nal(5, 0x88)
	p1 := nal(1, 0x9a)
	stream := bytes.Join([][]byte{aud, idr, aud, p1}, nil)
	sp := &h264Splitter{}
	units := sp.Feed(stream)
	units = append(units, sp.Flush()...)
	if len(units) != 2 {
		t.Fatalf("AUD-delimited stream: want 2 units, got %d", len(units))
	}
}

func TestPickEncoder(t *testing.T) {
	withNVENC := " V..... h264_nvenc             NVIDIA NVENC\n V..... libx264              x264\n"
	if got := pickEncoder(withNVENC); got != "h264_nvenc" {
		t.Fatalf("want h264_nvenc, got %s", got)
	}
	onlySoft := " V..... libx264              x264\n"
	if got := pickEncoder(onlySoft); got != "libx264" {
		t.Fatalf("want libx264, got %s", got)
	}
	if got := pickEncoder(""); got != "libx264" {
		t.Fatalf("empty probe should fall back to libx264, got %s", got)
	}
}

func TestParseAVFoundationScreen(t *testing.T) {
	out := "[AVFoundation indev @ 0x7f9] AVFoundation video devices:\n" +
		"[AVFoundation indev @ 0x7f9] [0] FaceTime HD Camera\n" +
		"[AVFoundation indev @ 0x7f9] [2] Capture screen 0\n" +
		"[AVFoundation indev @ 0x7f9] AVFoundation audio devices:\n"
	idx, err := parseAVFoundationScreen(out)
	if err != nil || idx != 2 {
		t.Fatalf("want screen index 2, got %d, %v", idx, err)
	}
	if _, err := parseAVFoundationScreen("no devices"); err == nil {
		t.Fatal("missing screen should error")
	}
}

func TestEncoderArgsMatchEncoder(t *testing.T) {
	// videotoolbox must not get libx264's private options.
	for _, a := range encoderArgs("h264_videotoolbox", "6M") {
		if a == "-preset" || a == "-tune" {
			t.Fatalf("videotoolbox got libx264 arg %q", a)
		}
	}
	if got := encoderArgs("libx264", "6M"); len(got) == 0 {
		t.Fatal("libx264 should keep its low-latency args")
	}
	if got := encoderArgs("something-else", "6M"); got != nil {
		t.Fatalf("unknown encoder should get no private args, got %v", got)
	}
}

func TestTailBufferKeepsTail(t *testing.T) {
	tb := &tailBuffer{max: 8}
	_, _ = tb.Write([]byte("0123456789abcdef"))
	if got := tb.String(); got != "89abcdef" {
		t.Fatalf("tail = %q", got)
	}
}

func TestQualityTiers(t *testing.T) {
	if !validTier(TierSmooth) || !validTier(TierBalanced) || !validTier(TierClear) {
		t.Fatal("known tiers must validate")
	}
	if validTier("auto") || validTier("") || validTier("ultra") {
		t.Fatal("auto/unknown must not validate as tiers")
	}
	smooth, clear := paramsForTier(TierSmooth), paramsForTier(TierClear)
	if smooth.bitrate == clear.bitrate || smooth.fps >= clear.fps || smooth.maxWidth >= clear.maxWidth {
		t.Fatalf("smooth must be cheaper than clear: %+v vs %+v", smooth, clear)
	}
	// Bitrate reaches every encoder's args.
	for _, enc := range []string{"h264_nvenc", "h264_qsv", "h264_amf", "h264_videotoolbox", "libx264"} {
		found := false
		for _, a := range encoderArgs(enc, "900k") {
			if a == "900k" {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s args missing tier bitrate", enc)
		}
	}
}
