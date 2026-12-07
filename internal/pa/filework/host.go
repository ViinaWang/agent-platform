// Package filework is a trusted host's explicit, single-file review and write
// boundary. It is not a provider-facing tool.
package filework

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	"github.com/ViinaWang/agent-platform/internal/pa/policy"
)

type Backend string

const (
	Files  Backend = "files"
	SQLite Backend = "sqlite"
)

var (
	ErrStale     = errors.New("selected file no longer matches the review")
	ErrBusy      = errors.New("an existing file apply lock requires completion or manual inspection")
	ErrUncertain = errors.New("write intent has no confirmed outcome; inspect manually")
)

const (
	scopeFile = ".pa-file-review-v1"
	applyLock = ".pa-file-apply-lock"
)

// Config is selected by the human/host, never by a provider. Root and State
// are absolute trusted local directories; State must be outside Root and
// dedicated to this one target. Create explicitly initializes empty State.
type Config struct {
	Root, State, Target string
	Backend             Backend
	Create              bool
}

type operationLog interface {
	Close() error
	Decide(id, binding string, approve bool) error
	Begin(id, binding string) error
	Finish(id, binding string, outcome journal.State) error
	Status(id, binding string) (journal.State, error)
	Inspect(id string) (journal.State, error)
}

type Host struct {
	root, state   *os.Root
	target, scope string
	log           operationLog
}

func canonical(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", policy.ErrScope
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err == nil && strings.HasPrefix(filepath.ToSlash(dir), "//") {
		return "", policy.ErrScope
	}
	return dir, err
}

func contains(parent, child string) bool {
	r, err := filepath.Rel(parent, child)
	return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
}

func key(fields ...string) string {
	b, _ := json.Marshal(fields)
	return policy.Digest(string(b))
}

func Open(c Config) (*Host, error) {
	return open(c, nil)
}

// OpenChecked is reserved for a trusted host coordinating a local read pin
// with this existing review boundary. It verifies the actually opened root
// and calls check before inspecting or initializing the external state.
func OpenChecked(c Config, check func(fs.FileInfo) error) (*Host, error) {
	if check == nil {
		return nil, policy.ErrScope
	}
	return open(c, check)
}

func open(c Config, check func(fs.FileInfo) error) (*Host, error) {
	if !validTarget(c.Target) || (c.Backend != Files && c.Backend != SQLite) {
		return nil, policy.ErrScope
	}
	rootPath, err := canonical(c.Root)
	if err != nil {
		return nil, err
	}
	var root *os.Root
	if check != nil {
		root, err = os.OpenRoot(rootPath)
		if err != nil {
			return nil, err
		}
		info, err := root.Stat(".")
		if err == nil {
			err = check(info)
		}
		if err != nil {
			root.Close()
			return nil, err
		}
	}
	statePath, err := canonical(c.State)
	if err == nil && (contains(rootPath, statePath) || contains(statePath, rootPath)) {
		err = policy.ErrScope
	}
	if err != nil {
		if root != nil {
			root.Close()
		}
		return nil, err
	}
	if root == nil {
		root, err = os.OpenRoot(rootPath)
		if err != nil {
			return nil, err
		}
	}
	state, err := os.OpenRoot(statePath)
	if err != nil {
		root.Close()
		return nil, err
	}
	h := &Host{root: root, state: state, target: c.Target,
		scope: key("selected-file-scope/v1", rootPath, statePath, c.Target, string(c.Backend))}
	if err := h.openState(statePath, c.Backend, c.Create); err != nil {
		h.Close()
		return nil, err
	}
	return h, nil
}

func (h *Host) openState(path string, backend Backend, create bool) error {
	want := h.scope + "\n"
	if create {
		entries, err := fs.ReadDir(h.state.FS(), ".")
		if err != nil {
			return err
		}
		if len(entries) != 0 {
			return journal.ErrConflict
		}
		if _, err := h.readSelected(); err != nil {
			return err
		}
		f, err := h.state.OpenFile(scopeFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, err = io.WriteString(f, want)
		if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
			return err
		}
	} else {
		got, _, err := textFile(h.state, scopeFile, false)
		if err != nil {
			return err
		}
		if got != want {
			return journal.ErrConflict
		}
	}
	if backend == SQLite {
		l, err := journal.OpenSQLite(path, h.scope, create)
		if err != nil {
			return err
		}
		h.log = l
		return nil
	}
	l, err := journal.Open(path)
	if err != nil {
		return err
	}
	h.log = l
	return nil
}

func (h *Host) Close() error {
	var journalErr error
	if h.log != nil {
		journalErr = h.log.Close()
	}
	return errors.Join(journalErr, h.state.Close(), h.root.Close())
}

// Review is bound to its host and cannot be assembled by a caller. A restored
// review is apply-only and does not contain the previous file's text.
type Review struct {
	owner                                   *Host
	id, before, after, oldDigest, newDigest string
	stamp                                   string
	restored                                bool
}

func (p Review) ID() string                 { return p.id }
func (p Review) Path() string {
	if p.owner == nil {
		return ""
	}
	return p.owner.target
}
func (p Review) Before() string             { return p.before }
func (p Review) After() string              { return p.after }
func (p Review) Version() string            { return p.oldDigest }
func (p Review) ReplacementVersion() string { return p.newDigest }
func (p Review) Stamp() string              { return p.stamp }

func validDigest(s string) bool {
	_, err := hex.DecodeString(s)
	return len(s) == 64 && strings.ToLower(s) == s && err == nil
}

func (h *Host) review(run string, frame uint64, replacement, digest string) (Review, error) {
	id, err := policy.FrameID(run, frame)
	if err != nil || !policy.Text(replacement) || !validDigest(digest) {
		return Review{}, policy.ErrScope
	}
	after := policy.Digest(replacement)
	return Review{owner: h, id: id, after: replacement, oldDigest: digest, newDigest: after,
		stamp: key("replace-selected-file/v1", h.scope, id, digest, after)}, nil
}

func (h *Host) Prepare(ctx context.Context, run string, frame uint64, replacement string) (Review, error) {
	if err := ctx.Err(); err != nil {
		return Review{}, err
	}
	if _, err := policy.FrameID(run, frame); err != nil || !policy.Text(replacement) {
		return Review{}, policy.ErrScope
	}
	before, err := h.readSelected()
	if err != nil {
		return Review{}, err
	}
	if err := ctx.Err(); err != nil {
		return Review{}, err
	}
	p, err := h.review(run, frame, replacement, policy.Digest(before))
	if err != nil {
		return Review{}, err
	}
	p.before = before
	return p, nil
}

func (h *Host) Decide(ctx context.Context, p Review, approve bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.owner != h || p.restored {
		return policy.ErrScope
	}
	return h.log.Decide(p.id, p.stamp, approve)
}

func (h *Host) RestoreForApply(ctx context.Context, run string, frame uint64, replacement, oldDigest string) (Review, error) {
	if err := ctx.Err(); err != nil {
		return Review{}, err
	}
	p, err := h.review(run, frame, replacement, oldDigest)
	if err != nil {
		return Review{}, err
	}
	if err := h.approved(p); err != nil {
		return Review{}, err
	}
	if err := ctx.Err(); err != nil {
		return Review{}, err
	}
	p.restored = true
	return p, nil
}

func (h *Host) approved(p Review) error {
	s, err := h.log.Status(p.id, p.stamp)
	if err != nil {
		if s == journal.Uncertain && !errors.Is(err, journal.ErrConflict) {
			return errors.Join(ErrUncertain, err)
		}
		return err
	}
	if s == journal.Uncertain {
		return errors.Join(ErrUncertain, journal.ErrConflict)
	}
	if s != journal.Approved {
		return fmt.Errorf("%w: state is %s", journal.ErrConflict, s)
	}
	return nil
}

func (h *Host) Status(ctx context.Context, run string, frame uint64) (journal.State, error) {
	if err := ctx.Err(); err != nil {
		return journal.Uncertain, err
	}
	id, err := policy.FrameID(run, frame)
	if err != nil {
		return journal.Uncertain, err
	}
	return h.log.Inspect(id)
}
