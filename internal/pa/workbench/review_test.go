package workbench

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/pa/evidence"
	"github.com/ViinaWang/agent-platform/internal/pa/filework"
	"github.com/ViinaWang/agent-platform/internal/pa/journal"
)

const (
	sampleSourcePath = "docs/source.md"
	sampleTargetPath = "docs/draft.md"
	sampleSource     = "Human-selected evidence.\r\nOriginal context.\r\n"
	staleSource      = "Human-selected evidence.\r\nChanged outside the selected line.\r\n"
	sampleTarget     = "Original target.\r\n"
	sampleDraft      = "A human supplied this replacement.\r\n"
)

type reviewFixture struct {
	sourcePath, targetPath, root, state string
	pin                                 *evidence.Host
	descriptor                          evidence.Descriptor
	link                                *EvidenceReview
}

func writeReviewFixture(t *testing.T, path, s string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(s), 0600); err != nil {
		t.Fatal(err)
	}
}

func assertReviewFixture(t *testing.T, path, want string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("unexpected contents for %s: %q (%v)", filepath.Base(path), got, err)
	}
}

func setupReviewFixture(t *testing.T) reviewFixture {
	t.Helper()
	ctx := context.Background()
	base := t.TempDir()
	root, state := filepath.Join(base, "workspace"), filepath.Join(base, "private state")
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	source, target := filepath.Join(root, filepath.FromSlash(sampleSourcePath)), filepath.Join(root, filepath.FromSlash(sampleTargetPath))
	writeReviewFixture(t, source, sampleSource)
	writeReviewFixture(t, target, sampleTarget)
	pin, err := evidence.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pin.Close() })
	descriptor, err := pin.Capture(ctx, evidence.Selection{Path: sampleSourcePath, StartLine: 1, EndLine: 1})
	if err != nil {
		t.Fatal(err)
	}
	link, err := LinkReview(ctx, root, pin, descriptor)
	if err != nil {
		t.Fatal(err)
	}
	return reviewFixture{source, target, root, state, pin, descriptor, link}
}

func (f reviewFixture) target(backend string) ReviewTarget {
	return ReviewTarget{State: f.state, Path: sampleTargetPath, Backend: backend, Initialize: true}
}

func TestEvidenceReviewRechecksSourceBeforeSeparateApprovalAndApply(t *testing.T) {
	ctx := context.Background()
	for _, backend := range []string{"files", "sqlite"} {
		t.Run(backend, func(t *testing.T) {
			f := setupReviewFixture(t)
			const userID = "human-review-1"
			target := f.target(backend)
			preview, err := f.link.Preview(ctx, target, userID, sampleDraft)
			if err != nil || preview.State != journal.Pending || preview.Reference == nil ||
				preview.Before == nil || *preview.Before != sampleTarget || preview.After == nil || *preview.After != sampleDraft {
				t.Fatalf("wrong exact preview: %+v (%v)", preview, err)
			}
			if preview.RunID == userID || !strings.HasPrefix(preview.RunID, "evidence-") {
				t.Fatal("review missing its opaque evidence binding")
			}
			ref := *preview.Reference
			assertReviewFixture(t, f.targetPath, sampleTarget)
			if _, err := f.link.Apply(ctx, target, userID, ref, sampleDraft); err == nil {
				t.Fatal("applying without approval succeeded")
			}

			writeReviewFixture(t, f.sourcePath, staleSource)
			if _, err := f.link.Decide(ctx, target, userID, ref, sampleDraft, true); !errors.Is(err, ErrEvidenceStale) {
				t.Fatalf("changed unselected source line allowed approval: %v", err)
			}
			assertReviewFixture(t, f.targetPath, sampleTarget)
			writeReviewFixture(t, f.sourcePath, sampleSource)
			approved, err := f.link.Decide(ctx, target, userID, ref, sampleDraft, true)
			if err != nil || approved.State != journal.Approved {
				t.Fatalf("explicit approval failed: %+v %v", approved, err)
			}
			assertReviewFixture(t, f.targetPath, sampleTarget)

			writeReviewFixture(t, f.sourcePath, staleSource)
			if _, err := f.link.Apply(ctx, target, userID, ref, sampleDraft); !errors.Is(err, ErrEvidenceStale) {
				t.Fatalf("changed source allowed apply: %v", err)
			}
			assertReviewFixture(t, f.targetPath, sampleTarget)
			writeReviewFixture(t, f.sourcePath, sampleSource)
			applied, err := f.link.Apply(ctx, target, userID, ref, sampleDraft)
			if err != nil || applied.State != journal.Applied {
				t.Fatalf("separate apply failed: %+v %v", applied, err)
			}
			assertReviewFixture(t, f.targetPath, sampleDraft)
			assertReviewFixture(t, f.sourcePath, sampleSource)

			entries, err := os.ReadDir(f.state)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				data, err := os.ReadFile(filepath.Join(f.state, entry.Name()))
				if err != nil {
					t.Fatal(err)
				}
				for _, private := range []string{sampleSourcePath, f.descriptor.View().SourceDigest,
					f.descriptor.View().Excerpt, userID} {
					if strings.Contains(string(data), private) || strings.Contains(entry.Name(), private) {
						t.Fatalf("private evidence data leaked into %s state", backend)
					}
				}
			}
		})
	}
}

func TestEvidenceReviewBindsSelectionRefusesStaleTargetAndProtectedTarget(t *testing.T) {
	ctx := context.Background()
	f := setupReviewFixture(t)
	const userID = "human-review-2"
	target := f.target("files")
	// The read scope excludes hidden or protected targets even when the host
	// chooses their names explicitly. No journal may be initialized.
	protected := target
	protected.Path = ".env"
	writeReviewFixture(t, filepath.Join(f.root, ".env"), "Synthetic denied target.\n")
	if _, err := f.link.Preview(ctx, protected, userID, sampleDraft); !errors.Is(err, ErrReviewTarget) {
		t.Fatalf("protected target was not refused: %v", err)
	}
	if entries, err := os.ReadDir(f.state); err != nil || len(entries) != 0 {
		t.Fatalf("refusal touched private state: %v, %v", entries, err)
	}

	p, err := f.link.Preview(ctx, target, userID, sampleDraft)
	if err != nil || p.Reference == nil {
		t.Fatalf("preview failed: %v", err)
	}
	otherDescriptor, err := f.pin.Capture(ctx, evidence.Selection{Path: sampleSourcePath, StartLine: 2, EndLine: 2})
	if err != nil {
		t.Fatal(err)
	}
	other, err := LinkReview(ctx, f.root, f.pin, otherDescriptor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Decide(ctx, target, userID, *p.Reference, sampleDraft, true); !errors.Is(err, ErrReviewBinding) {
		t.Fatalf("different selected range reused the approval binding: %v", err)
	}
	if _, err := f.link.Decide(ctx, target, userID, *p.Reference, sampleDraft, true); err != nil {
		t.Fatal(err)
	}
	const independent = "Manual edit to target only.\r\n"
	writeReviewFixture(t, f.targetPath, independent)
	reply, err := f.link.Apply(ctx, target, userID, *p.Reference, sampleDraft)
	if !errors.Is(err, filework.ErrStale) || reply.State != journal.Stale {
		t.Fatalf("independently stale target was not protected: %+v %v", reply, err)
	}
	assertReviewFixture(t, f.targetPath, independent)
	assertReviewFixture(t, f.sourcePath, sampleSource)
}

func TestEvidenceReviewCannotUseDifferentOpenedRoot(t *testing.T) {
	ctx := context.Background()
	f := setupReviewFixture(t)
	// The actual evidence remains valid in f.root, but a different ordinary
	// destination root is not the read pin and must never initialize state.
	other := filepath.Join(t.TempDir(), "other project")
	if err := os.MkdirAll(filepath.Join(other, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	otherTarget := filepath.Join(other, filepath.FromSlash(sampleTargetPath))
	writeReviewFixture(t, otherTarget, sampleTarget)
	link, err := LinkReview(ctx, other, f.pin, f.descriptor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := link.Preview(ctx, f.target("files"), "wrong-root", sampleDraft); !errors.Is(err, ErrReviewTarget) {
		t.Fatalf("mismatched opened root was not refused: %v", err)
	}
	if entries, err := os.ReadDir(f.state); err != nil || len(entries) != 0 {
		t.Fatalf("mismatched opened root initialized state: %v, %v", entries, err)
	}
	assertReviewFixture(t, f.targetPath, sampleTarget)
	assertReviewFixture(t, otherTarget, sampleTarget)
}
