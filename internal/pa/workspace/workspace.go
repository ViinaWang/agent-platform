// Package workspace implements the host side of a bounded local README change.
package workspace

import (
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	"github.com/ViinaWang/agent-platform/internal/pa/policy"
)

const target = "README.md"

var ErrStale = errors.New("README has changed since review")

// Open requires two existing, host-selected, disjoint directories. Keep the
// state directory private and dedicated to this workspace across restarts.
func Open(dir, stateDir string) (*Workspace, error) {
	return open(dir, stateDir, func(stateDir string) (operationLog, error) { return journal.Open(stateDir) })
}

// OpenSQLite is the opt-in persistent backend for a private, dedicated host
// state directory. The provided identity is tied to the selected demo pair.
func OpenSQLite(dir, stateDir, identity string, initialize bool) (*Workspace, error) {
	return open(dir, stateDir, func(stateDir string) (operationLog, error) {
		return journal.OpenSQLite(stateDir, identity, initialize)
	})
}

type operationLog interface {
	Close() error
	Decide(id, binding string, approve bool) error
	Begin(id, binding string) error
	Finish(id, binding string, outcome journal.State) error
	Status(id, binding string) (journal.State, error)
	Inspect(id string) (journal.State, error)
}

func open(dir, stateDir string, openLog func(string) (operationLog, error)) (*Workspace, error) {
	canon := func(p string) (string, error) {
		p, err := filepath.Abs(p)
		if err != nil {
			return "", err
		}
		return filepath.EvalSymlinks(p)
	}
	dir, err := canon(dir)
	if err != nil {
		return nil, err
	}
	stateDir, err = canon(stateDir)
	if err != nil {
		return nil, err
	}
	if within(dir, stateDir) || within(stateDir, dir) {
		return nil, policy.ErrScope
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	l, err := openLog(stateDir)
	if err != nil {
		r.Close()
		return nil, err
	}
	return &Workspace{root: r, log: l, dir: dir}, nil
}

func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

type Workspace struct {
	mu   sync.Mutex
	root *os.Root
	log  operationLog
	dir  string
}

func (w *Workspace) Close() error { return errors.Join(w.log.Close(), w.root.Close()) }

type Proposal struct {
	owner                               *Workspace
	id, before, after, version, binding string
}

func (p Proposal) ID() string      { return p.id }
func (p Proposal) Path() string    { return target }
func (p Proposal) Before() string  { return p.before }
func (p Proposal) After() string   { return p.after }
func (p Proposal) Version() string { return p.version }

func (w *Workspace) snapshot(path string) (string, fs.FileInfo, error) {
	if path != target {
		return "", nil, policy.ErrScope
	}
	st, err := w.root.Lstat(path)
	if err != nil {
		return "", nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > policy.MaxBytes {
		return "", nil, policy.ErrScope
	}
	f, err := w.root.Open(path)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", nil, err
	}
	if !fi.Mode().IsRegular() || !os.SameFile(st, fi) {
		return "", nil, policy.ErrScope
	}
	b, err := io.ReadAll(io.LimitReader(f, policy.MaxBytes+1))
	if err != nil {
		return "", nil, err
	}
	s := string(b)
	if !policy.Text(s) {
		return "", nil, policy.ErrScope
	}
	return s, fi, nil
}

func (w *Workspace) Read(path string) (string, error) {
	s, _, err := w.snapshot(path)
	return s, err
}

func (w *Workspace) Prepare(runID string, frame uint64, path, replacement string) (Proposal, error) {
	id, err := policy.FrameID(runID, frame)
	if err != nil || !policy.Text(replacement) {
		return Proposal{}, policy.ErrScope
	}
	before, _, err := w.snapshot(path)
	if err != nil {
		return Proposal{}, err
	}
	version := policy.Digest(before)
	return Proposal{owner: w, id: id, before: before, after: replacement, version: version,
		binding: policy.Binding(w.dir, id, path, version, policy.Digest(replacement))}, nil
}

func (w *Workspace) Decide(p Proposal, approve bool) error {
	if p.owner != w {
		return policy.ErrScope
	}
	return w.log.Decide(p.id, p.binding, approve)
}

func (w *Workspace) Status(runID string, frame uint64) (journal.State, error) {
	id, err := policy.FrameID(runID, frame)
	if err != nil {
		return journal.Uncertain, err
	}
	return w.log.Inspect(id)
}

// Apply uses a same-directory staged file so an incomplete write never
// truncates the original. No model-facing interface should expose this method.
func (w *Workspace) Apply(p Proposal) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if p.owner != w {
		return policy.ErrScope
	}
	if err := w.log.Begin(p.id, p.binding); err != nil {
		return err
	}
	stale := func() error {
		return errors.Join(ErrStale, w.log.Finish(p.id, p.binding, journal.Stale))
	}
	before, fi, err := w.snapshot(target)
	if err != nil {
		return err // leave intent unresolved; do not retry
	}
	if policy.Digest(before) != p.version || fi.Mode().Perm()&0200 == 0 {
		return stale()
	}
	name := ".pa-readme-" + rand.Text()
	tmp, err := w.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer w.root.Remove(name)
	_, writeErr := io.WriteString(tmp, p.after)
	modeErr := tmp.Chmod(fi.Mode().Perm())
	syncErr := tmp.Sync()
	if err := errors.Join(writeErr, modeErr, syncErr, tmp.Close()); err != nil {
		return err
	}
	current, st, err := w.snapshot(target)
	if err != nil {
		return err
	}
	if !os.SameFile(fi, st) || st.Mode() != fi.Mode() || current != before {
		return stale()
	}
	if err := w.root.Rename(name, target); err != nil {
		return err
	}
	return w.log.Finish(p.id, p.binding, journal.Applied)
}
