package sessionclient

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionstore"
)

// CommitText saves an already finalized, explicitly selected user/assistant
// pair. Its caller owns the decision to persist, the expected local revision
// and a stable operation ID. No separate runtime or review data is accepted.
// On an uncertain commit, use Lookup with the same session and operation
// IDs. Never rerun a model or tool just to recover text or a commit outcome.
func (c Client) CommitText(ctx context.Context, id contracts.SessionID, expected contracts.Revision, op contracts.OperationID, user, assistant string) (contracts.Turn, error) {
	if err := ctx.Err(); err != nil {
		return contracts.Turn{}, err
	}
	if id == "" || op == "" || !completeText(user) || !completeText(assistant) {
		return contracts.Turn{}, sessionstore.ErrInvalid
	}
	return using(ctx, c, false, func(s *sessionstore.Store) (contracts.Turn, error) {
		v, err := s.Append(ctx, sessionstore.SessionID(id), sessionstore.Revision(expected), sessionstore.TurnInput{
			OperationID: sessionstore.OperationID(op), UserText: user, AssistantText: assistant,
		})
		return turn(v), err
	})
}

func completeText(s string) bool {
	return len(s) <= MaxTextBytes && utf8.ValidString(s) && !strings.ContainsRune(s, 0) && strings.TrimSpace(s) != ""
}
