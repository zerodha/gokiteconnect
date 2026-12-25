package kiteticker

import (
	"testing"
)

// Malformed binary frames must not panic.
func TestSplitPacketsTruncated(t *testing.T) {
	tk := &Ticker{}
	cases := [][]byte{
		{0x00, 0x01},                   // count 1, no packet header
		{0x00, 0x01, 0x00},             // truncated length
		{0x00, 0x01, 0x00, 0x08, 0x00}, // length runs past the buffer
		{0x00, 0x05, 0x00, 0x01, 0xaa}, // count larger than the data
	}
	for _, c := range cases {
		_ = tk.splitPackets(c)
	}
}

// Packets shorter than the minimum must return an error, not panic.
func TestParsePacketShort(t *testing.T) {
	for _, b := range [][]byte{nil, {0x00}, {0x00, 0x01, 0x02}, make([]byte, 12), make([]byte, 43)} {
		if _, err := parsePacket(b); err == nil {
			t.Fatalf("expected an error for a %d byte packet", len(b))
		}
	}
}

// A non-string error payload must reach OnError without panicking.
func TestProcessTextMessageNonStringError(t *testing.T) {
	tk := &Ticker{}
	var got error
	tk.OnError(func(err error) { got = err })
	tk.processTextMessage([]byte(`{"type":"error","data":null}`))
	tk.processTextMessage([]byte(`{"type":"error","data":{"a":1}}`))
	if got == nil {
		t.Fatal("expected OnError to be called")
	}
}
