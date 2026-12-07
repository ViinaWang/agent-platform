package filereview

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/pa/filework"
	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	"github.com/ViinaWang/agent-platform/internal/pa/policy"
)

func TestDifferentDraftCannotUsePreviewAuthority(t *testing.T) {
	for _, backend := range []string{"files", "sqlite"} {
		t.Run(backend, func(t *testing.T) {
			root, state := t.TempDir(), t.TempDir()
			target := "docs/guide.md"
			file := filepath.Join(root, "docs", "guide.md")
			if err := os.Mkdir(filepath.Dir(file), 0700); err != nil {
				t.Fatal(err)
			}
			const old = "# Existing guide\n"
			if err := os.WriteFile(file, []byte(old), 0600); err != nil {
				t.Fatal(err)
			}
			s := Selection{Root: root, State: state, Target: target, Backend: backend, Create: true}
			draft, switched := old+"\nReviewed update.\n", old+"Unexpected replacement.\n"
			p, err := Execute(t.Context(), s, Request{Action: Preview, RunID: "review-one", Draft: &draft})
			if err != nil || p.Reference == nil || p.Before == nil || p.After == nil || p.Token == "" ||
				*p.Before != old || *p.After != draft || p.State != journal.Pending ||
				p.Reference.Version != policy.Digest(old) || p.Reference.ReplacementVersion != policy.Digest(draft) {
				t.Fatalf("invalid preview: %+v (%v)", p, err)
			}
			s.Create = false
			r, err := Decode(p.Token)
			if err != nil || r != *p.Reference {
				t.Fatal("preview token could not be decoded")
			}
			bad, err := Execute(t.Context(), s, Request{Action: Approve, Reference: &r, Draft: &switched})
			if !errors.Is(err, ErrRefMismatch) || bad.State != journal.Pending {
				t.Fatalf("draft was switched: %+v (%v)", bad, err)
			}
			ok, err := Execute(t.Context(), s, Request{Action: Approve, Reference: &r, Draft: &draft})
			if err != nil || ok.State != journal.Approved {
				t.Fatalf("explicit approval failed: %+v (%v)", ok, err)
			}
			checkFile(t, file, old)
			bad, err = Execute(t.Context(), s, Request{Action: Apply, Reference: &r, Draft: &switched})
			if !Refused(err) || bad.State != journal.Approved {
				t.Fatalf("switched apply used approval: %+v (%v)", bad, err)
			}
			checkFile(t, file, old)
			applied, err := Execute(t.Context(), s, Request{Action: Apply, Reference: &r, Draft: &draft})
			if err != nil || applied.State != journal.Applied {
				t.Fatalf("matching apply: %+v (%v)", applied, err)
			}
			checkFile(t, file, draft)
			again, err := Execute(t.Context(), s, Request{Action: Apply, Reference: &r, Draft: &draft})
			if !Refused(err) || again.State != journal.Applied {
				t.Fatalf("replayed apply: %+v (%v)", again, err)
			}
		})
	}
}

func checkFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("unexpected selected file: %q (%v)", got, err)
	}
}

func TestTokenRejectsAliasesAndStateOnlyCannotInitialize(t *testing.T) {
	id, err := policy.FrameID("review", Frame)
	if err != nil {
		t.Fatal(err)
	}
	r := Reference{RunID: "review", Frame: Frame, ID: id, Path: "docs/guide.md", Version: strings.Repeat("0", 64),
		ReplacementVersion: strings.Repeat("1", 64), Stamp: strings.Repeat("2", 64)}
	token, err := Encode(r)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		t.Fatal(err)
	}
	modified := strings.Replace(string(raw), `"frame":1`, `"Frame":1,"frame":1`, 1)
	if _, err := Decode(base64.RawURLEncoding.EncodeToString([]byte(modified))); !errors.Is(err, ErrRequest) {
		t.Fatal("ambiguous review token accepted")
	}
	if _, err := Execute(t.Context(), Selection{Create: true}, Request{Action: Status, RunID: "review"}); !errors.Is(err, ErrRequest) {
		t.Fatal("status accepted state creation")
	}
}

func TestStaleTargetPreservesExternalEdit(t *testing.T) {
	root, state := t.TempDir(), t.TempDir()
	file := filepath.Join(root, "selected.md")
	if err := os.WriteFile(file, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	src := Selection{Root: root, State: state, Target: "selected.md", Backend: "files", Create: true}
	draft := "proposed"
	preview, err := Execute(t.Context(), src, Request{Action: Preview, RunID: "stale-test", Draft: &draft})
	if err != nil {
		t.Fatal(err)
	}
	src.Create = false
	if _, err := Execute(t.Context(), src, Request{Action: Approve, Reference: preview.Reference, Draft: &draft}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("external edit"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := Execute(t.Context(), src, Request{Action: Apply, Reference: preview.Reference, Draft: &draft})
	if !errors.Is(err, filework.ErrStale) || out.State != journal.Stale {
		t.Fatalf("stale status: %+v (%v)", out, err)
	}
	checkFile(t, file, "external edit")
}

func TestCancelledPreviewDoesNotInitializeState(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	root, state := t.TempDir(), t.TempDir()
	target := filepath.Join(root, "guide.txt")
	if err := os.WriteFile(target, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	draft := "replacement"
	out, err := Execute(ctx, Selection{Root: root, State: state, Target: "guide.txt", Backend: "files", Create: true},
		Request{Action: Preview, RunID: "cancel-test", Draft: &draft})
	if !errors.Is(err, context.Canceled) || out.State != "" || out.Reference != nil {
		t.Fatalf("cancelled preview produced state: %+v (%v)", out, err)
	}
	files, err := os.ReadDir(state)
	if err != nil || len(files) != 0 {
		t.Fatalf("cancelled preview initialized state: %v (%v)", files, err)
	}
	checkFile(t, target, "original")
}
