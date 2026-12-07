package evidence

import (
	"context"
	"io/fs"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
)

var _ contracts.WorkspaceReader = (*Host)(nil)

// A single Host lets display, evidence capture, and evidence rechecks all use
// one actual pinned directory, rather than independently resolving a string.
func (h *Host) Read(ctx context.Context, r contracts.ReadRequest) (contracts.ReadResult, error) {
	return h.reader.Read(ctx, r)
}

func (h *Host) List(ctx context.Context, r contracts.ListRequest) (contracts.ListResult, error) {
	return h.reader.List(ctx, r)
}

func (h *Host) Search(ctx context.Context, r contracts.SearchRequest) (contracts.SearchResult, error) {
	return h.reader.Search(ctx, r)
}

func (h *Host) CheckRoot(candidate fs.FileInfo) error {
	if h == nil {
		return ErrUnverified
	}
	return h.reader.CheckRoot(candidate)
}
