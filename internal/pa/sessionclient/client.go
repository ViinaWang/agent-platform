// Package sessionclient is a narrow local client for committed conversations.
// It never calls a model, invokes tools, replays a turn, or reads a workspace.
package sessionclient

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
	"github.com/ViinaWang/agent-platform/internal/pa/sessionstore"
)

const (
	MaxTextBytes = sessionstore.MaxTextBytes
	MaxPage = sessionstore.MaxPage
	MockResponse = "[mock · local only] This is a fixed fixture reply. No model or tool was called."
)

var (
	ErrOptIn = errors.New("commit a mock turn only after explicit mock selection")
	ErrProjection = errors.New("unexpected local conversation page")
	ErrPrivateDirectory = errors.New("select an existing empty private directory to initialize")
)

type Client struct{ dir string }

func Select(dir string) (Client, error) {
	if !filepath.IsAbs(dir) || len(dir) > 4096 || strings.HasPrefix(filepath.ToSlash(dir), "//") {
		return Client{}, sessionstore.ErrInvalid
	}
	return Client{dir: dir}, nil
}

func using[T any](ctx context.Context, c Client, init bool, call func(*sessionstore.Store) (T, error)) (out T, err error) {
	s, err := sessionstore.Open(ctx, c.dir, init)
	if err != nil {
		return out, err
	}
	defer func() { err = errors.Join(err, s.Close()) }()
	return call(s)
}

// Initialize only considers a private directory explicitly selected by the
// host. An interrupted initialization may leave an incomplete claimed DB:
// do not erase it or retry automatically.
func (c Client) Initialize(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := os.OpenRoot(c.dir)
	if err != nil {
		return ErrPrivateDirectory
	}
	f, err := root.Open(".")
	if err != nil {
		root.Close()
		return ErrPrivateDirectory
	}
	rows, readErr := f.ReadDir(1)
	closeErr := errors.Join(f.Close(), root.Close())
	if len(rows) != 0 || readErr != io.EOF || closeErr != nil {
		return ErrPrivateDirectory
	}
	_, err = using(ctx, c, true, func(*sessionstore.Store) (bool, error) { return true, nil })
	return err
}

func session(v sessionstore.Session) contracts.Session {
	return contracts.Session{ID: contracts.SessionID(v.ID), Revision: contracts.Revision(v.Revision)}
}

func turn(v sessionstore.Turn) contracts.Turn {
	return contracts.Turn{
		SessionID: contracts.SessionID(v.SessionID), Revision: contracts.Revision(v.Revision),
		OperationID: contracts.OperationID(v.OperationID), UserText: v.UserText, AssistantText: v.AssistantText,
		ReviewReceiptRef: v.ReviewReceiptRef,
	}
}

func NewOperationID() contracts.OperationID {
	return contracts.OperationID(sessionstore.NewOperationID())
}

func (c Client) Create(ctx context.Context) (contracts.Session, error) {
	return using(ctx, c, false, func(s *sessionstore.Store) (contracts.Session, error) {
		v, err := s.Create(ctx)
		return session(v), err
	})
}

func (c Client) CommitMock(ctx context.Context, id contracts.SessionID, expected contracts.Revision, op contracts.OperationID, user string, selected bool) (contracts.Turn, error) {
	if !selected {
		return contracts.Turn{}, ErrOptIn
	}
	return using(ctx, c, false, func(s *sessionstore.Store) (contracts.Turn, error) {
		v, err := s.Append(ctx, sessionstore.SessionID(id), sessionstore.Revision(expected), sessionstore.TurnInput{
			OperationID: sessionstore.OperationID(op), UserText: user, AssistantText: MockResponse,
		})
		return turn(v), err
	})
}

func (c Client) Lookup(ctx context.Context, id contracts.SessionID, op contracts.OperationID) (contracts.Turn, error) {
	return using(ctx, c, false, func(s *sessionstore.Store) (contracts.Turn, error) {
		v, err := s.LookupOperation(ctx, sessionstore.SessionID(id), sessionstore.OperationID(op))
		return turn(v), err
	})
}

func (c Client) List(ctx context.Context, after contracts.SessionID, limit int) (contracts.SessionPage, error) {
	return using(ctx, c, false, func(s *sessionstore.Store) (contracts.SessionPage, error) {
		p, err := s.List(ctx, sessionstore.SessionID(after), limit)
		if err != nil {
			return contracts.SessionPage{}, err
		}
		if len(p.Sessions) > limit || (p.More && len(p.Sessions) == 0) {
			return contracts.SessionPage{}, ErrProjection
		}
		out := contracts.SessionPage{Sessions: make([]contracts.Session, 0, len(p.Sessions)), More: p.More}
		if p.More {
			out.Next = contracts.SessionID(p.Next)
			if out.Next == "" || out.Next == after {
				return contracts.SessionPage{}, ErrProjection
			}
		}
		for _, v := range p.Sessions {
			out.Sessions = append(out.Sessions, session(v))
		}
		return out, nil
	})
}

func (c Client) Read(ctx context.Context, id contracts.SessionID, after contracts.Revision, limit int) (contracts.TurnPage, error) {
	return using(ctx, c, false, func(s *sessionstore.Store) (contracts.TurnPage, error) {
		page, err := s.Read(ctx, sessionstore.SessionID(id), sessionstore.Revision(after), limit)
		if err != nil {
			return contracts.TurnPage{}, err
		}
		return checkedPage(page, id, after, limit)
	})
}

func checkedPage(p sessionstore.TurnPage, id contracts.SessionID, after contracts.Revision, limit int) (contracts.TurnPage, error) {
	ss := session(p.Session)
	out := contracts.TurnPage{Session: ss, Turns: make([]contracts.Turn, 0, len(p.Turns)), More: p.More}
	if ss.ID != id || ss.Revision < after || len(p.Turns) > limit || (p.More && len(p.Turns) == 0) {
		return contracts.TurnPage{}, ErrProjection
	}
	last := after
	for _, row := range p.Turns {
		value := turn(row)
		if value.SessionID != id || last >= ss.Revision || value.Revision != last+1 {
			return contracts.TurnPage{}, ErrProjection
		}
		out.Turns = append(out.Turns, value)
		last = value.Revision
	}
	if contracts.Revision(p.Next) != last || p.More != (last < ss.Revision) {
		return contracts.TurnPage{}, ErrProjection
	}
	if p.More {
		out.Next = last
	}
	return out, nil
}
