package components

import (
	"context"
	"testing"
)

func TestFileSize(t *testing.T) {
	for bytes, want := range map[int64]string{
		0: "0 o", 820: "820 o", 1024: "1 Ko", 1025: "2 Ko", 12 << 10: "12 Ko",
		1 << 20: "1 Mo", 3 << 19: "1,5 Mo", 10 << 20: "10 Mo",
	} {
		if got := FileSize(context.Background(), bytes); got != want {
			t.Errorf("FileSize(context.Background(), %d) = %q, want %q", bytes, got, want)
		}
	}
}
