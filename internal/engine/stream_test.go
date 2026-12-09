package engine

import "testing"

func TestWindow(t *testing.T) {
	const ahead = 256 << 20
	tests := []struct {
		name        string
		read, ahead int64
		want        int64
	}{
		{"just opened", 0, ahead, firstAhead},
		{"grows as it reads", 4 << 20, ahead, firstAhead + 16<<20},
		{"stops at the buffer asked for", 1 << 30, ahead, ahead},
		{"a small buffer is not exceeded", 0, 1 << 20, 1 << 20},
		{"no buffer", 64 << 20, 0, 0},
		{"a seek back is a fresh start", -5, ahead, firstAhead},
	}
	for _, tt := range tests {
		if got := window(tt.read, tt.ahead); got != tt.want {
			t.Errorf("%s: window(%d, %d) = %d, want %d", tt.name, tt.read, tt.ahead, got, tt.want)
		}
	}
}
