package sessionclient

import (
	"context"
	"errors"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionstore"
)

// Describe observes only the ID and current committed revision of the
// selected session in the existing private store. It never initializes,
// enumerates sessions, reads turn bodies or authorizes a later operation.
func (c Client) Describe(ctx context.Context, id contracts.SessionID) (contracts.Session, error) {
	if err := ctx.Err(); err != nil {
		return contracts.Session{}, err
	}
	if id == "" {
		return contracts.Session{}, sessionstore.ErrInvalid
	}
	queried := false
	out, err := using(ctx, c, false, func(s *sessionstore.Store) (contracts.Session, error) {
		queried = true
		got, err := s.Status(ctx, sessionstore.SessionID(id))
		if err != nil {
			return contracts.Session{}, err
		}
		if got.ID != sessionstore.SessionID(id) {
			return contracts.Session{}, ErrProjection
		}
		return session(got), nil
	})
	if ctxErr := ctx.Err(); ctxErr != nil {
		return contracts.Session{}, ctxErr
	}
	if errors.Is(err, sessionstore.ErrUnavailable) ||
		(!queried && (errors.Is(err, sessionstore.ErrNotFound) || errors.Is(err, sessionstore.ErrInvalid))) {
		// An absent or unusable database is not an unknown session.
		return contracts.Session{}, sessionstore.ErrUnavailable
	}
	if err != nil {
		return contracts.Session{}, err
	}
	return out, nil
}
