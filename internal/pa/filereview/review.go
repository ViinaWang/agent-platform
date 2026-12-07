// Package filereview is the shared typed approval boundary for a single
// existing host-selected text file. CLI and desktop callers use the same
// review stamp; it is a matching precondition, not a permission grant.
package filereview

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"unicode/utf8"

	"github.com/ViinaWang/agent-platform/internal/pa/filework"
	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	"github.com/ViinaWang/agent-platform/internal/pa/policy"
)

const Frame = uint64(1)
const MaxDraftBytes = policy.MaxBytes
const maxToken = 4096

type Action string

const (
	Preview Action = "preview"
	Approve Action = "approve"
	Reject  Action = "reject"
	Apply   Action = "apply"
	Status  Action = "status"
)

var (
	ErrRequest = errors.New("invalid file review request")
	ErrRefMismatch = errors.New("review reference no longer matches the selected file and exact draft")
)

// Selection is explicitly chosen by the host. Target must be a bounded,
// relative slash-form path; State is a dedicated private directory outside Root.
type Selection struct {
	Root    string
	State   string
	Target  string
	Backend string
	Create  bool
}

// Reference binds both digests and the host-specific stamp. It contains no
// reviewed contents, and possessing it never substitutes for the journal.
type Reference struct {
	RunID             string `json:"run_id"`
	Frame             uint64 `json:"frame"`
	ID                string `json:"id"`
	Path              string `json:"path"`
	Version           string `json:"version"`
	ReplacementVersion string `json:"replacement_version"`
	Stamp             string `json:"stamp"`
}

type Request struct {
	Action    Action
	RunID     string
	Reference *Reference
	Draft     *string // Exact host-supplied bytes; nil means not supplied.
}

type Reply struct {
	State      journal.State `json:"state"`
	RunID      string        `json:"run_id"`
	Reference  *Reference    `json:"reference,omitempty"`
	Token      string        `json:"review_token,omitempty"`
	Before     *string       `json:"before,omitempty"`
	After      *string       `json:"after,omitempty"`
}

func validDigest(s string) bool {
	if len(s) != 64 || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func validReference(r Reference) bool {
	id, err := policy.FrameID(r.RunID, r.Frame)
	return err == nil && r.Frame == Frame && r.ID == id && len(r.Path) <= 1024 &&
		fs.ValidPath(r.Path) && r.Path != "." && validDigest(r.Version) &&
		validDigest(r.ReplacementVersion) && len(r.Stamp) <= 256 && r.Stamp != "" &&
		utf8.ValidString(r.Stamp) && !strings.ContainsRune(r.Stamp, 0)
}

func Encode(r Reference) (string, error) {
	if !validReference(r) {
		return "", ErrRequest
	}
	b, err := json.Marshal(r)
	if err != nil {
		return "", ErrRequest
	}
	encoded := base64.RawURLEncoding.EncodeToString(b)
	if len(encoded) > maxToken {
		return "", ErrRequest
	}
	return encoded, nil
}

func Decode(raw string) (Reference, error) {
	if len(raw) == 0 || len(raw) > maxToken {
		return Reference{}, ErrRequest
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return Reference{}, ErrRequest
	}
	var r Reference
	if json.Unmarshal(b, &r) != nil {
		return Reference{}, ErrRequest
	}
	// Only the exact form previously emitted by Encode is accepted; reject
	// extra fields, ambiguous aliases, non-canonical base64 and duplicates.
	canonical, err := Encode(r)
	if err != nil || canonical != raw {
		return Reference{}, ErrRequest
	}
	return r, nil
}

func ref(runID string, p filework.Review) Reference {
	return Reference{RunID: runID, Frame: Frame, ID: p.ID(), Path: p.Path(), Version: p.Version(),
		ReplacementVersion: p.ReplacementVersion(), Stamp: p.Stamp()}
}

func (r Request) runID() string {
	if r.Reference != nil {
		return r.Reference.RunID
	}
	return r.RunID
}

func (r Request) validate(s Selection) error {
	if len(s.Target) > 1024 || (s.Create && r.Action != Preview) {
		return ErrRequest
	}
	if _, err := policy.FrameID(r.runID(), Frame); err != nil {
		return ErrRequest
	}
	switch r.Action {
	case Status:
		if r.Reference == nil && r.Draft == nil {
			return nil
		}
	case Preview:
		if r.Reference == nil && r.Draft != nil && policy.Text(*r.Draft) {
			return nil
		}
	case Approve, Reject, Apply:
		if r.RunID == "" && r.Reference != nil && validReference(*r.Reference) && r.Draft != nil && policy.Text(*r.Draft) &&
			r.Reference.Path == s.Target {
			return nil
		}
	}
	return ErrRequest
}

func Execute(ctx context.Context, s Selection, r Request) (Reply, error) {
	return executeSelection(ctx, s, r, filework.Open)
}

// ExecuteChecked keeps the same explicit preview/approve/apply semantics,
// while requiring the trusted caller to verify the opened workspace identity.
func ExecuteChecked(ctx context.Context, s Selection, r Request, check func(fs.FileInfo) error) (Reply, error) {
	if check == nil {
		return Reply{}, ErrRequest
	}
	return executeSelection(ctx, s, r, func(c filework.Config) (*filework.Host, error) {
		return filework.OpenChecked(c, check)
	})
}

func executeSelection(ctx context.Context, s Selection, r Request, open func(filework.Config) (*filework.Host, error)) (reply Reply, err error) {
	if err := r.validate(s); err != nil {
		return Reply{}, err
	}
	if err := ctx.Err(); err != nil {
		return Reply{}, err
	}
	h, err := open(filework.Config{Root: s.Root, State: s.State, Target: s.Target, Backend: filework.Backend(s.Backend), Create: s.Create})
	if err != nil {
		return Reply{}, err
	}
	defer func() { err = errors.Join(err, h.Close()) }()
	return execute(ctx, h, r)
}

func execute(ctx context.Context, h *filework.Host, r Request) (Reply, error) {
	id := r.runID()
	out := Reply{RunID: id}
	var actionErr error
	applyStarted := false
	switch r.Action {
	case Status:
	case Preview:
		p, err := h.Prepare(ctx, id, Frame, *r.Draft)
		if err != nil {
			actionErr = err
			break
		}
		exact := ref(id, p)
		token, err := Encode(exact)
		if err != nil {
			actionErr = err
			break
		}
		before, after := p.Before(), p.After()
		out.Reference, out.Token, out.Before, out.After = &exact, token, &before, &after
	case Approve, Reject:
		p, err := h.Prepare(ctx, id, Frame, *r.Draft)
		if err == nil && ref(id, p) != *r.Reference {
			err = ErrRefMismatch
		}
		if err == nil {
			err = h.Decide(ctx, p, r.Action == Approve)
		}
		actionErr = err
	case Apply:
		p, err := h.RestoreForApply(ctx, id, Frame, *r.Draft, r.Reference.Version)
		if err == nil && ref(id, p) != *r.Reference {
			err = ErrRefMismatch
		}
		if err == nil {
			applyStarted = true
			err = h.Apply(ctx, p)
		}
		actionErr = err
	}
	if cause := ctx.Err(); cause != nil {
		if applyStarted {
			out.State = journal.Uncertain
		}
		return out, errors.Join(actionErr, cause)
	}
	state, statusErr := h.Status(ctx, id, Frame)
	out.State = state
	return out, errors.Join(actionErr, statusErr)
}

func Refused(err error) bool {
	return errors.Is(err, ErrRefMismatch) || errors.Is(err, filework.ErrStale) ||
		errors.Is(err, journal.ErrConflict) || errors.Is(err, policy.ErrScope) ||
		errors.Is(err, filework.ErrBusy) || errors.Is(err, filework.ErrUncertain)
}
