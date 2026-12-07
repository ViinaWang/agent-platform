package workspace

import (
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	"github.com/ViinaWang/agent-platform/internal/pa/policy"
)

// RestoreForApply rebuilds the reviewed binding for a separate, trusted host
// invocation. It requires the exact prior approval and does not read README,
// create a decision or perform an edit. Only Apply rechecks and mutates the
// file. The returned proposal has no Before snapshot and must not be shown as
// a new preview.
func (w *Workspace) RestoreForApply(runID string, frame uint64, path, replacement, expectedVersion string) (Proposal, error) {
	id, err := policy.FrameID(runID, frame)
	if err != nil || path != target || !policy.Text(replacement) || len(expectedVersion) != 64 || strings.ToLower(expectedVersion) != expectedVersion {
		return Proposal{}, policy.ErrScope
	}
	if _, err := hex.DecodeString(expectedVersion); err != nil {
		return Proposal{}, policy.ErrScope
	}
	binding := policy.Binding(w.dir, id, path, expectedVersion, policy.Digest(replacement))
	s, err := w.log.Status(id, binding)
	if err != nil {
		return Proposal{}, err
	}
	if s != journal.Approved {
		return Proposal{}, fmt.Errorf("%w: state is %s", journal.ErrConflict, s)
	}
	return Proposal{owner: w, id: id, after: replacement, version: expectedVersion, binding: binding}, nil
}
