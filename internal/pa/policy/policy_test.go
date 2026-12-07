package policy

import (
	"strings"
	"testing"
)

func TestFrameAndBinding(t *testing.T) {
	for _, r := range []string{"", "x\x00y", strings.Repeat("x", 257)} {
		if _, err := FrameID(r, 1); err == nil {
			t.Fatalf("accepted invalid identity %q", r)
		}
	}
	if _, err := FrameID("run", 0); err == nil {
		t.Fatal("accepted zero frame")
	}
	id, _ := FrameID("run", 1)
	again, _ := FrameID("run", 1)
	next, _ := FrameID("run", 2)
	if id != again || id == next {
		t.Fatal("unstable or reused frame identity")
	}
	base := []string{"root", id, "README.md", "v1", "v2"}
	key := func(x []string) string { return Binding(x[0], x[1], x[2], x[3], x[4]) }
	for i := range base {
		copy := append([]string(nil), base...)
		copy[i] += "!"
		if key(copy) == key(base) {
			t.Fatalf("binding ignores component %d", i)
		}
	}
	if !Text(strings.Repeat("a", MaxBytes)) || Text(strings.Repeat("a", MaxBytes+1)) || Text("\xff") {
		t.Fatal("text boundary")
	}
}
