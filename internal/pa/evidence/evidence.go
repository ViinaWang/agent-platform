// Package evidence captures explicitly selected bounded text for the local
// host. It creates no approvals, writes or model attachments.
package evidence

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/scopedread"
)

const (
	MaxLines        = 32
	MaxExcerptBytes = 8 << 10
)

var (
	ErrSelection  = errors.New("invalid evidence path, line selection or digest")
	ErrRange      = errors.New("selected lines do not exist")
	ErrLimit      = errors.New("selected excerpt is too large")
	ErrStale      = errors.New("source no longer matches the captured digest")
	ErrUnverified = errors.New("cannot verify evidence against its original source")
)

// Selection is supplied by the trusted host after explicit human selection.
// ExpectedDigest, if nonempty, guards against changes since a rendered preview.
type Selection struct {
	Path           string
	StartLine      int
	EndLine        int
	ExpectedDigest string
}

// Snapshot is a display/copy value, not an authorization or proof of origin.
// Excerpt preserves the selected line endings. SourceDigest covers the entire
// accepted file, not only the excerpt. Absolute root paths are never exposed.
type Snapshot struct {
	Path         string
	StartLine    int
	EndLine      int
	SourceDigest string
	Excerpt      string
}

// Descriptor retains a captured immutable value and its process-local owner.
// It cannot be restored from a Snapshot; cross-host verification must capture
// again from an explicit selection.
type Descriptor struct {
	owner *Host
	view  Snapshot
}

func (d Descriptor) View() Snapshot { return d.view }

type Host struct{ reader *scopedread.Host }

// Open only accepts the existing local workspace scope of the bounded reader.
// The directory is selected by the trusted host, never by a provider.
func Open(ctx context.Context, absoluteRoot string) (*Host, error) {
	r, err := scopedread.Open(ctx, absoluteRoot)
	if err != nil {
		return nil, err
	}
	return &Host{reader: r}, nil
}

func (h *Host) Close() error { return h.reader.Close() }

func validDigest(s string) bool {
	if len(s) != 64 || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func (s Selection) valid() bool {
	return s.Path != "" && s.StartLine > 0 && s.EndLine >= s.StartLine &&
		s.EndLine <= scopedread.MaxFileBytes && s.EndLine-s.StartLine < MaxLines &&
		(s.ExpectedDigest == "" || validDigest(s.ExpectedDigest))
}

// Capture reads one complete bounded text snapshot and returns exactly the
// selected inclusive lines or an error. It never returns a partial excerpt.
func (h *Host) Capture(ctx context.Context, s Selection) (Descriptor, error) {
	if err := ctx.Err(); err != nil {
		return Descriptor{}, err
	}
	if !s.valid() {
		return Descriptor{}, ErrSelection
	}
	out, err := h.reader.Read(ctx, contracts.ReadRequest{
		Path: s.Path, StartLine: s.StartLine, MaxLines: s.EndLine - s.StartLine + 1,
		MaxBytes: MaxExcerptBytes,
	})
	if err != nil {
		if errors.Is(err, scopedread.ErrLimit) {
			return Descriptor{}, ErrLimit
		}
		return Descriptor{}, err
	}
	view, err := snapshot(s, out)
	if err != nil {
		return Descriptor{}, err
	}
	if err := ctx.Err(); err != nil {
		return Descriptor{}, err
	}
	return Descriptor{owner: h, view: view}, nil
}

func snapshot(s Selection, out contracts.ReadResult) (Snapshot, error) {
	if out.Path != s.Path || !validDigest(out.Digest) {
		return Snapshot{}, ErrUnverified
	}
	if s.ExpectedDigest != "" && out.Digest != s.ExpectedDigest {
		return Snapshot{}, ErrStale
	}
	n := s.EndLine - s.StartLine + 1
	switch {
	case len(out.Lines) < n && out.Truncated:
		return Snapshot{}, ErrLimit
	case len(out.Lines) < n:
		return Snapshot{}, ErrRange
	case len(out.Lines) > n:
		return Snapshot{}, ErrUnverified
	}
	var text strings.Builder
	for i, line := range out.Lines {
		if line.Number != s.StartLine+i || line.Text == "" {
			return Snapshot{}, ErrUnverified
		}
		if len(line.Text) > MaxExcerptBytes-text.Len() {
			return Snapshot{}, ErrLimit
		}
		text.WriteString(line.Text)
	}
	return Snapshot{Path: s.Path, StartLine: s.StartLine, EndLine: s.EndLine,
		SourceDigest: out.Digest, Excerpt: text.String()}, nil
}

// Recheck accepts only a descriptor captured by this host. A source which
// cannot be boundedly read, or whose digest changed anywhere, cannot verify.
// A successful check only describes that observation; it authorizes nothing
// and does not lock against subsequent external changes.
func (h *Host) Recheck(ctx context.Context, d Descriptor) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.owner == nil || d.owner != h {
		return ErrUnverified
	}
	out, err := h.Capture(ctx, Selection{Path: d.view.Path, StartLine: d.view.StartLine,
		EndLine: d.view.EndLine, ExpectedDigest: d.view.SourceDigest})
	switch {
	case err == nil && out.view == d.view:
		return nil
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded), errors.Is(err, ErrStale):
		return err
	default:
		return errors.Join(ErrUnverified, err)
	}
}
