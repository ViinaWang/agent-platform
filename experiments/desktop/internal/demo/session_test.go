package demo

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestBoundedUnicodeTail(t *testing.T) {
	var v tail
	const chunk = "你🙂á。"
	for i := 0; i < 100000; i++ {
		v.add(chunk)
	}
	want := []rune(strings.Repeat(chunk, TailRunes))
	got := v.String()
	if v.size != TailRunes || !v.clipped || !utf8.ValidString(got) || got != string(want[len(want)-TailRunes:]) {
		t.Fatal("ring lost ordering, split a code point, or exceeded the bound")
	}
}

func TestFixtureGuards(t *testing.T) {
	for _, action := range []Phase{Canceled, Denied, Done} {
		var s Session
		s.Tick()
		s.Cancel()
		s.Decide(true)
		if s.Phase() != Ready || !s.Start() || s.Start() {
			t.Fatal("invalid start transition")
		}
		s.Decide(false)
		s.Tick()
		s.Tick()
		before := s.Text()
		s.Tick()
		if s.Phase() != Waiting || s.Text() != before || s.Start() {
			t.Fatal("stream ran through the approval gate")
		}
		switch action {
		case Canceled:
			s.Cancel()
		case Denied:
			s.Decide(false)
		case Done:
			s.Decide(true)
			s.Decide(false)
			s.Tick()
			s.Tick()
		}
		last := s.Text()
		s.Cancel()
		s.Decide(true)
		s.Tick()
		if s.Phase() != action || s.Text() != last || s.Clipped() != (action == Done) {
			t.Fatal("late event changed a terminal state")
		}
		if !s.Start() || s.Text() != "" || s.Clipped() {
			t.Fatal("new fixture retained old text")
		}
	}
}

func TestCancelBeforeFirstDelta(t *testing.T) {
	var s Session
	s.Start()
	s.Cancel()
	s.Tick()
	if s.Phase() != Canceled || s.Text() != "" {
		t.Fatal("canceled run received a late delta")
	}
}
