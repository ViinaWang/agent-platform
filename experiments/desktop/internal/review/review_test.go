package review

import (
	"context"
	"strings"
	"testing"
	"time"
)

func await(t *testing.T, s *Session, want func(Update) bool) Update {
	t.Helper()
	deadline, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		if u, ok := s.Poll(); ok {
			if want(u) {
				return u
			}
			if u.Terminal != "" {
				t.Fatalf("unexpected terminal: %s", u.Terminal)
			}
		} else {
			select {
			case <-deadline.Done():
				t.Fatal("timed out waiting for review bridge")
			case <-tick.C:
			}
		}
	}
}

func gate(t *testing.T, s *Session) Snapshot {
	t.Helper()
	return await(t, s, func(u Update) bool { return u.Review.Digest != "" }).Review
}

func terminal(t *testing.T, s *Session) Phase {
	t.Helper()
	return await(t, s, func(u Update) bool { return u.Terminal != "" }).Terminal
}

func TestExactOneShotReview(t *testing.T) {
	a := Start(t.Context(), "first", Fixture())
	defer a.Cancel()
	if a.Decide("not shown yet", true) {
		t.Fatal("an unseen proposal accepted a decision")
	}
	first := gate(t, a)
	if first.Path != Path || first.Before != Before || first.After != After {
		t.Fatalf("wrong observed snapshot: %+v", first)
	}
	if a.Decide(first.Digest+"?", true) || !a.Decide(first.Digest, true) || a.Decide(first.Digest, false) {
		t.Fatal("mismatched or repeat decision was not guarded")
	}
	await(t, a, func(u Update) bool { return strings.Contains(u.Text, "Review complete") })
	if got := terminal(t, a); got != Approved {
		t.Fatalf("got %v", got)
	}

	b := Start(t.Context(), "second", Fixture())
	defer b.Cancel()
	second := gate(t, b)
	if first.Digest == second.Digest || b.Decide(first.Digest, true) || !b.Decide(second.Digest, false) {
		t.Fatal("stale decision crossed review boundaries")
	}
	u := await(t, b, func(Update) bool { return true })
	if u.Text != "" || u.Terminal != Declined {
		t.Fatalf("declined fixture leaked a continuation: %+v", u)
	}
}

func TestCancelReleasesBlockedWorker(t *testing.T) {
	for _, atGate := range []bool{false, true} {
		s := Start(t.Context(), "cancel", Fixture())
		defer s.Cancel()
		if atGate {
			r := gate(t, s)
			s.Cancel()
			if s.Decide(r.Digest, true) {
				t.Fatal("canceled gate accepted approval")
			}
		} else {
			// Leave the one-slot host bridge unread; cancellation must
			// still release its producer while the sink is backed up.
			s.Cancel()
		}
		if got := terminal(t, s); got != Canceled {
			t.Fatalf("got %v", got)
		}
	}
}

func TestRefusesNonFixtureAndUnreviewedTerminal(t *testing.T) {
	for _, frame := range []string{
		"{\"seq\":3,\"type\":\"proposal\",\"path\":\"notes.md\",\"replacement\":\"other\"}\n",
		"{\"seq\":3,\"type\":\"stop\"}\n",
	} {
		p := Fixture()
		p.Fragments[2] = frame
		s := Start(t.Context(), "invalid", p)
		defer s.Cancel()
		u := await(t, s, func(u Update) bool {
			return u.Review.Digest != "" || u.Terminal != ""
		})
		if u.Review.Digest != "" || u.Terminal != Failed {
			t.Fatalf("unreviewed fixture was accepted: %+v", u)
		}
	}
}
