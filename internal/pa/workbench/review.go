package workbench

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/evidence"
	"github.com/ViinaWang/agent-platform/internal/pa/filereview"
)

var (
	ErrEvidenceStale       = errors.New("the selected evidence changed; read and attach it again")
	ErrEvidenceUnavailable = errors.New("the selected evidence can no longer be verified")
	ErrReviewTarget        = errors.New("the selected review target is outside the active scope or unavailable")
	ErrReviewBinding       = errors.New("the review does not match the attached evidence or request identity")
)

// ReviewTarget is selected explicitly by the host. State is the existing
// trusted external state directory. Initialize has effect only in Preview.
type ReviewTarget struct {
	State, Path, Backend string
	Initialize          bool
}

// EvidenceReview is a volatile attachment. It borrows the existing read pin,
// keeps an opaque descriptor rather than a reusable approval, and never closes
// the pin. Neither the excerpt nor its path/digest is written to the journal.
type EvidenceReview struct {
	root string
	pin  *evidence.Host
	desc evidence.Descriptor
}

// LinkReview should be called only in response to the user's separate attach
// decision. The root string will never override the verified directory pin.
func LinkReview(ctx context.Context, absoluteRoot string, pin *evidence.Host, d evidence.Descriptor) (*EvidenceReview, error) {
	if pin == nil || !filepath.IsAbs(absoluteRoot) {
		return nil, ErrEvidenceUnavailable
	}
	r := &EvidenceReview{root: absoluteRoot, pin: pin, desc: d}
	if err := r.checkEvidence(ctx); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *EvidenceReview) checkEvidence(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r == nil || r.pin == nil {
		return ErrEvidenceUnavailable
	}
	err := r.pin.Recheck(ctx, r.desc)
	switch {
	case err == nil, errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, evidence.ErrStale):
		return ErrEvidenceStale
	default:
		return ErrEvidenceUnavailable
	}
}

// A caller chooses a fresh run ID per preview. Only a domain-separated opaque
// binding (not a source excerpt, path or digest) is passed to the existing
// journal. A receipt from another evidence selection cannot approve or apply.
func (r *EvidenceReview) boundID(userRunID string) (string, error) {
	if r == nil || r.pin == nil || len(userRunID) < 1 || len(userRunID) > 128 ||
		strings.ContainsFunc(userRunID, func(ch rune) bool {
			return !((ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_')
		}) {
		return "", ErrReviewBinding
	}
	v := r.desc.View()
	b, _ := json.Marshal(struct {
		Domain, UserID, SourcePath, SourceDigest string
		StartLine, EndLine                       int
	}{"pa-local-evidence-review/v1", userRunID, v.Path, v.SourceDigest, v.StartLine, v.EndLine})
	sum := sha256.Sum256(b)
	return "evidence-" + hex.EncodeToString(sum[:]), nil
}

func (r *EvidenceReview) Preview(ctx context.Context, target ReviewTarget, userRunID, draft string) (filereview.Reply, error) {
	id, err := r.boundID(userRunID)
	if err != nil {
		return filereview.Reply{}, err
	}
	return r.execute(ctx, target, filereview.Request{Action: filereview.Preview, RunID: id, Draft: &draft})
}

func (r *EvidenceReview) Decide(ctx context.Context, target ReviewTarget, userRunID string, ref filereview.Reference, draft string, approve bool) (filereview.Reply, error) {
	action := filereview.Reject
	if approve {
		action = filereview.Approve
	}
	return r.withReference(ctx, target, userRunID, ref, draft, action)
}

func (r *EvidenceReview) Apply(ctx context.Context, target ReviewTarget, userRunID string, ref filereview.Reference, draft string) (filereview.Reply, error) {
	return r.withReference(ctx, target, userRunID, ref, draft, filereview.Apply)
}

func (r *EvidenceReview) withReference(ctx context.Context, target ReviewTarget, userRunID string, ref filereview.Reference, draft string, action filereview.Action) (filereview.Reply, error) {
	id, err := r.boundID(userRunID)
	if err != nil || ref.RunID != id || ref.Path != target.Path {
		return filereview.Reply{}, ErrReviewBinding
	}
	// Only a separate explicit preview can initialize a journal. Approval
	// and Apply never initialize and never infer missing state.
	target.Initialize = false
	return r.execute(ctx, target, filereview.Request{Action: action, Reference: &ref, Draft: &draft})
}

func (r *EvidenceReview) execute(ctx context.Context, target ReviewTarget, req filereview.Request) (filereview.Reply, error) {
	if !filepath.IsAbs(target.State) || (target.Backend != "files" && target.Backend != "sqlite") {
		return filereview.Reply{}, ErrReviewTarget
	}
	// Restrict the writable target to the intersection of the existing
	// review policy and what this read pin can actually inspect. This does
	// not approve it; filereview still owns digest, state, and write rules.
	if _, err := r.pin.Read(ctx, contracts.ReadRequest{Path: target.Path, MaxLines: 1}); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return filereview.Reply{}, err
		}
		if err := r.checkEvidence(ctx); err != nil {
			return filereview.Reply{}, err
		}
		return filereview.Reply{}, ErrReviewTarget
	}
	if err := r.checkEvidence(ctx); err != nil {
		return filereview.Reply{}, err
	}
	// This open-time identity check applies to the actual write root after
	// opening it and before the host touches state. Evidence freshness is
	// an observation, not an inter-file lock against concurrent user edits.
	return filereview.ExecuteChecked(ctx, filereview.Selection{
		Root: r.root, State: target.State, Target: target.Path,
		Backend: target.Backend, Create: target.Initialize,
	}, req, func(candidate fs.FileInfo) error {
		if err := r.pin.CheckRoot(candidate); err != nil {
			return ErrReviewTarget
		}
		return nil
	})
}
