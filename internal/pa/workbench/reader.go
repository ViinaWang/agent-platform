// Package workbench is the typed bridge for explicit local, read-only
// workspace actions. It never receives a session, provider, or write host.
package workbench

import (
	"context"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/scopedread"
)

// Reader pins one workspace. Its only operations return inert data.
type Reader struct {
	host *scopedread.Host
}

var _ contracts.WorkspaceReader = (*Reader)(nil)

// Open selects an absolute local root. The caller owns the handle and must
// close it when the user is done or selects a different workspace. Nothing
// is opened implicitly from the working directory.
func Open(ctx context.Context, absoluteRoot string) (*Reader, error) {
	host, err := scopedread.Open(ctx, absoluteRoot)
	if err != nil {
		return nil, err
	}
	return &Reader{host: host}, nil
}

func (r *Reader) Close() error {
	return r.host.Close()
}

func (r *Reader) Read(ctx context.Context, req contracts.ReadRequest) (contracts.ReadResult, error) {
	return r.host.Read(ctx, req)
}

func (r *Reader) List(ctx context.Context, req contracts.ListRequest) (contracts.ListResult, error) {
	return r.host.List(ctx, req)
}

func (r *Reader) Search(ctx context.Context, req contracts.SearchRequest) (contracts.SearchResult, error) {
	return r.host.Search(ctx, req)
}
