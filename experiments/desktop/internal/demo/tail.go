// Package demo owns the bounded transcript of the synthetic review UI.
package demo

import "strings"

const TailRunes = 512

// A ring of Unicode code points bounds both copying and retained memory.
// The transcript intentionally does not promise grapheme-cluster boundaries.
type Tail struct {
	data    [TailRunes]rune
	pos     int
	size    int
	clipped bool
}

func (t *Tail) Add(s string) {
	for _, r := range s {
		t.data[t.pos] = r
		t.pos = (t.pos + 1) % len(t.data)
		if t.size < len(t.data) {
			t.size++
		} else {
			t.clipped = true
		}
	}
}

func (t *Tail) String() string {
	if t.size < len(t.data) {
		return string(t.data[:t.size])
	}
	var b strings.Builder
	for i := range t.size {
		b.WriteRune(t.data[(t.pos+i)%len(t.data)])
	}
	return b.String()
}

// Clipped is true once older code points were discarded.
func (t *Tail) Clipped() bool { return t.clipped }
