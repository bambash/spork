package llamacpp

import "testing"

func TestCappedBufferKeepsTheStart(t *testing.T) {
	var b cappedBuffer
	chunk := make([]byte, maxOutputBytes/2+10)
	for i := range chunk {
		chunk[i] = 'a'
	}
	for range 4 {
		n, err := b.Write(chunk)
		if err != nil || n != len(chunk) {
			t.Fatalf("Write = %d, %v: a full buffer must still accept the writes of the program", n, err)
		}
	}
	if got := len(b.Bytes()); got != maxOutputBytes {
		t.Errorf("kept %d bytes, want %d", got, maxOutputBytes)
	}
}
