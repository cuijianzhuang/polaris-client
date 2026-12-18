package natprobe

import (
	"encoding/binary"
	"net"
	"testing"
)

func TestParseBindingResponse(t *testing.T) {
	var txid [12]byte
	for i := range txid {
		txid[i] = byte(i + 1)
	}
	ip := net.ParseIP("203.0.113.7").To4()
	port := uint16(54321)
	xip := make([]byte, 4)
	cookie := []byte{0x21, 0x12, 0xA4, 0x42}
	for i := 0; i < 4; i++ {
		xip[i] = ip[i] ^ cookie[i]
	}
	msg := make([]byte, 20+4+8)
	binary.BigEndian.PutUint16(msg[0:2], 0x0101)
	binary.BigEndian.PutUint16(msg[2:4], 12)
	binary.BigEndian.PutUint32(msg[4:8], 0x2112A442)
	copy(msg[8:20], txid[:])
	binary.BigEndian.PutUint16(msg[20:22], 0x0020)
	binary.BigEndian.PutUint16(msg[22:24], 8)
	attr := msg[24:32]
	attr[1] = 0x01
	binary.BigEndian.PutUint16(attr[2:4], port^0x2112)
	copy(attr[4:8], xip)
	got, err := parseBindingResponse(msg, txid)
	if err != nil {
		t.Fatal(err)
	}
	if got != "203.0.113.7:54321" {
		t.Fatalf("mapped = %q", got)
	}
	if _, err := parseBindingResponse(msg[:10], txid); err == nil {
		t.Fatal("short message must fail")
	}
}
