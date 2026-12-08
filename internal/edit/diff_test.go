package edit_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hakastein/catnip/internal/edit"
)

func TestLineAfter(t *testing.T) {
	tests := []struct {
		name          string
		before, after string
		line          int
		want          int
	}{
		{"unchanged", "a\nb\nc\n", "a\nb\nc\n", 2, 2},
		{"inserted line before shifts down", "a\nb\nc\n", "x\na\nb\nc\n", 2, 3},
		{"replaced line stays on same number", "a\nb\nc\n", "a\nB\nc\n", 2, 2},
		{"two lines replaced by one clamps to replacement", "a\nb1\nb2\nc\n", "a\nB\nc\n", 3, 2},
		{"deleted middle line points to next", "a\nb\nc\n", "a\nc\n", 2, 2},
		{"deleted last line clamps to end", "a\nb\nc\n", "a\nb\n", 3, 2},
		{"empty after returns 0", "a\nb\n", "", 1, 0},
		{"BOM and CRLF decoded", "\ufeffa\r\nb\r\n", "\ufeffx\r\na\r\nb\r\n", 2, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, edit.LineAfter([]byte(tt.before), []byte(tt.after), tt.line))
		})
	}
}
