package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ViinaWang/agent-platform/experiments/desktop/internal/sessionview"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionclient"
)

func waitLocalAction(t *testing.T, s *sessionPanel) {
	t.Helper()
	deadline := time.After(8*time.Second)
	for s.local.pending != nil {
		select {
		case <-deadline:
			t.Fatal("local session action did not finish")
		default:
			s.pollLocal(t.Context())
			time.Sleep(time.Millisecond)
		}
	}
}

func waitSessionRead(t *testing.T, s *sessionPanel) {
	t.Helper()
	deadline := time.After(8*time.Second)
	for s.pending != nil {
		select {
		case <-deadline:
			t.Fatal("local session read did not finish")
		default:
			s.poll()
			time.Sleep(time.Millisecond)
		}
	}
}

func TestLocalSessionPanelCommitsOnlyExplicitMock(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s := &sessionPanel{local: &localSessionPanel{dir: dir}}
	s.connectLocal(t.Context(), true)
	waitLocalAction(t, s)
	if s.source == nil || s.local.status != "Private local sessions opened." {
		t.Fatalf("did not open private local sessions: %s", s.local.status)
	}
	s.createLocal(t.Context())
	waitLocalAction(t, s)
	waitSessionRead(t, s)
	if len(s.model.SessionList.Sessions) != 1 {
		t.Fatal("created session was not listed")
	}
	id := s.model.SessionList.Sessions[0].ID
	s.load(t.Context(), id, 0)
	waitSessionRead(t, s)
	if !s.model.Loaded || len(s.model.History.Turns) != 0 {
		t.Fatal("local preview wrote a turn")
	}
	s.local.input = "local test message 仓颉"
	s.commitLocalMock(t.Context())
	waitLocalAction(t, s)
	waitSessionRead(t, s)
	p := s.model.History
	if !s.model.Loaded || len(p.Turns) != 1 || p.Revision != 1 ||
		p.Turns[0].AssistantText != sessionclient.MockResponse || p.Turns[0].UserText != "local test message 仓颉" {
		t.Fatalf("committed mock turn was not projected: %+v", p)
	}
	fresh := &sessionPanel{local: &localSessionPanel{dir: dir}}
	fresh.connectLocal(t.Context(), false)
	waitLocalAction(t, fresh)
	fresh.request(t.Context(), fresh.model.BeginList(""))
	waitSessionRead(t, fresh)
	fresh.load(t.Context(), sessionview.ID(id), 0)
	waitSessionRead(t, fresh)
	if !fresh.model.Loaded || len(fresh.model.History.Turns) != 1 || fresh.model.History.Revision != 1 {
		t.Fatalf("reopen did not show exact committed history: %+v", fresh.model.History)
	}
}

func TestLocalDraftNeverFollowsSessionSelection(t *testing.T) {
	s := &sessionPanel{source: sessionview.Fixture{}, local: &localSessionPanel{}}
	s.request(t.Context(), s.model.BeginList(""))
	waitSessionRead(t, s)
	s.load(t.Context(), "research", 0)
	waitSessionRead(t, s)
	s.local.input = "Unsent text for the first session only"
	s.load(t.Context(), "research", 0)
	waitSessionRead(t, s)
	if s.local.draftOwner != "research" || s.local.input == "" {
		t.Fatal("same-session reopen lost the draft")
	}
	s.load(t.Context(), "builds", 0)
	waitSessionRead(t, s)
	if s.local.draftOwner != "builds" || s.local.input != "" {
		t.Fatal("draft followed the selection into another session")
	}
}
