package demo

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestBoundedUnicodeTail(t *testing.T) {
	var v Tail
	const chunk = "你🙂á。"
	for i := 0; i < 100000; i++ {
		v.Add(chunk)
	}
	want := []rune(strings.Repeat(chunk, TailRunes))
	got := v.String()
	if v.size != TailRunes || !v.clipped || !utf8.ValidString(got) || got != string(want[len(want)-TailRunes:]) {
		t.Fatal("ring lost ordering, split a code point, or exceeded the bound")
	}
}

