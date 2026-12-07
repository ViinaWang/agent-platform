package journal

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

var id, bind = strings.Repeat("a", 64), strings.Repeat("b", 64)

func TestIntentSurvivesProcessReopenAndPreventsReplay(t *testing.T) {
	dir := t.TempDir()
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Decide(id, bind, true); err != nil {
		t.Fatal(err)
	}
	var n atomic.Int32
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if err := l.Begin(id, bind); err == nil {
				n.Add(1)
			}
		})
	}
	wg.Wait()
	if n.Load() != 1 {
		t.Fatalf("%d claimants", n.Load())
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	l, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s, err := l.Inspect(id)
	if err != nil || s != Uncertain || l.Begin(id, bind) == nil {
		t.Fatalf("uncertain intent was not fenced: %q, %v", s, err)
	}
}

func TestMalformedDecisionIsNotPermission(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, id+".decision"), []byte("approved "), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if s, err := l.Inspect(id); s != Uncertain || !errors.Is(err, ErrCorrupt) {
		t.Fatalf("%q %v", s, err)
	}
	if l.Decide(id, bind, true) == nil || l.Begin(id, bind) == nil {
		t.Fatal("overwrote incomplete decision")
	}
}
