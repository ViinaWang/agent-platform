package sessionview

import (
	"context"
	"errors"
)

// Source is a committed-history reader, not a model, tool, writer or
// approval store. Implementations must honor cancellation and page bounds.
type Source interface {
	List(context.Context, string, int) (ListPage, error)
	Read(context.Context, ID, uint64, int) (TurnPage, error)
}

// Fixture is immutable local mock data. Nothing is written by the desktop;
// a future host will inject a committed session reader in its place.
type Fixture struct{}

func (Fixture) List(ctx context.Context, cursor string, limit int) (ListPage, error) {
	if err := ctx.Err(); err != nil {
		return ListPage{}, err
	}
	if cursor != "" || limit < 2 {
		return ListPage{}, errors.New("invalid mock session list request")
	}
	return ListPage{Sessions: []Summary{
		{ID: "research", Title: "Research log", Revision: 2},
		{ID: "builds", Title: "Build notes", Revision: 1},
	}}, nil
}

func (Fixture) Read(ctx context.Context, id ID, after uint64, limit int) (TurnPage, error) {
	if err := ctx.Err(); err != nil {
		return TurnPage{}, err
	}
	var rows []Turn
	switch id {
	case "research":
		rows = []Turn{
			{SessionID: id, Revision: 1, OperationID: "demo-1", UserText: "Show the saved note. 你好，世界。",
				AssistantText: "Saved research note. 这是已保存的内容。", Read: ReadResult{State: "completed", Name: "sample.txt", Bytes: 24}},
			{SessionID: id, Revision: 2, OperationID: "demo-2", UserText: "Check recorded review.",
				AssistantText: "The reference is informational only.", ReviewReceiptRef: "fixture-receipt"},
		}
	case "builds":
		rows = []Turn{{SessionID: id, Revision: 1, OperationID: "demo-3",
			UserText: "Show the build summary.", AssistantText: "Saved build summary. 构建完成。"}}
	default:
		return TurnPage{}, errors.New("no mock session")
	}
	if limit <= 0 || after > uint64(len(rows)) {
		return TurnPage{}, errors.New("invalid mock history page")
	}
	page := TurnPage{SessionID: id, Revision: uint64(len(rows))}
	rows = rows[after:]
	if len(rows) > limit {
		rows = rows[:limit]
		page.Next = rows[len(rows)-1].Revision
	}
	page.Turns = rows
	return page, nil
}
