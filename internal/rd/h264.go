package rd

// Annex-B H.264 stream splitting into access units (one video
// frame each) for TrackLocalStaticSample. The encoder's output is
// a byte stream whose chunk boundaries mean nothing, so the
// splitter scans for start codes and groups NAL units: an access
// unit ends where the next frame begins — at an AUD, at a slice
// while the current unit already holds one, or at parameter sets
// that follow a slice.
//
// Invariant: buf holds at most one incomplete NAL (starting with
// its start code) plus, before the first code ever seen, a short
// unaligned tail.

type h264Splitter struct {
	buf []byte
	au  []byte // current access unit, start codes included
	vcl bool   // current unit already holds a slice
}

func startCodeLen(b []byte, i int) int {
	if i+3 < len(b) && b[i] == 0 && b[i+1] == 0 && b[i+2] == 0 && b[i+3] == 1 {
		return 4
	}
	if i+2 < len(b) && b[i] == 0 && b[i+1] == 0 && b[i+2] == 1 {
		return 3
	}
	return 0
}

// findStart returns the first complete start code at or after
// from, or -1. A code straddling the buffer end is not complete
// and correctly reports -1: the caller then waits for more bytes.
func findStart(b []byte, from int) (int, int) {
	for i := from; i+2 < len(b); i++ {
		if b[i] == 0 && b[i+1] == 0 {
			if l := startCodeLen(b, i); l > 0 {
				return i, l
			}
		}
	}
	return -1, 0
}

// Feed consumes one chunk and returns every access unit it
// completes. Call Flush at end of stream for the trailing unit.
func (s *h264Splitter) Feed(chunk []byte) [][]byte {
	s.buf = append(s.buf, chunk...)
	var out [][]byte
	for len(s.buf) > 0 {
		if startCodeLen(s.buf, 0) == 0 {
			// Not aligned (only possible before the first NAL):
			// skip to the first start code, keeping a possible
			// straddled prefix when there is none yet.
			i, _ := findStart(s.buf, 1)
			if i < 0 {
				if len(s.buf) > 3 {
					s.buf = append([]byte(nil), s.buf[len(s.buf)-3:]...)
				}
				return out
			}
			s.buf = s.buf[i:]
			continue
		}
		hdr := startCodeLen(s.buf, 0)
		j, _ := findStart(s.buf, hdr+1)
		if j < 0 {
			return out // NAL incomplete; wait for more bytes
		}
		nal := s.buf[:j]
		s.buf = s.buf[j:]
		if au := s.addNAL(nal); au != nil {
			out = append(out, au)
		}
	}
	return out
}

// addNAL appends one complete NAL (start code included) to the
// current access unit, returning the finished unit when the NAL
// starts a new frame.
func (s *h264Splitter) addNAL(nal []byte) []byte {
	hdr := startCodeLen(nal, 0)
	if hdr == 0 || len(nal) <= hdr {
		return nil
	}
	typ := nal[hdr] & 0x1f
	isVCL := typ == 1 || typ == 5
	var done []byte
	switch {
	case typ == 9 && len(s.au) > 0: // AUD starts a new unit
		done = s.au
	case isVCL && s.vcl: // second slice = next frame
		done = s.au
	case (typ == 7 || typ == 8) && s.vcl: // SPS/PPS after a slice
		done = s.au
	}
	if done != nil {
		s.au = nil
		s.vcl = false
	}
	s.au = append(s.au, nal...)
	if isVCL {
		s.vcl = true
	}
	return done
}

// Flush returns the trailing access units at end of stream:
// the unit the final NAL completes, plus the final NAL's own
// unit, as separate entries.
func (s *h264Splitter) Flush() [][]byte {
	var out [][]byte
	if len(s.buf) > 0 {
		nal := s.buf
		s.buf = nil
		if done := s.addNAL(nal); done != nil {
			out = append(out, done)
		}
	}
	if len(s.au) > 0 {
		out = append(out, s.au)
		s.au = nil
		s.vcl = false
	}
	return out
}
