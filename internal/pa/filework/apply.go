package filework

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	"github.com/ViinaWang/agent-platform/internal/pa/policy"
)

func validTarget(p string) bool {
	if !fs.ValidPath(p) || p == "." || len(p) > 2048 || !utf8.ValidString(p) ||
		strings.ContainsAny(p, `\:*?"<>|`) || strings.ContainsFunc(p, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if strings.HasSuffix(part, " ") || strings.HasSuffix(part, ".") || strings.EqualFold(part, ".git") {
			return false
		}
		// Exclude Windows device spellings on every platform so a saved
		// relative target cannot mean something different after a move.
		stem, _, _ := strings.Cut(part, ".")
		stem = strings.ToUpper(strings.TrimRight(stem, " "))
		switch stem {
		case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
			return false
		}
		if strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT") {
			switch stem[3:] {
			case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³":
				return false
			}
		}
	}
	return true
}

// Walk through scoped root handles, not a joined ambient path. Each directory
// and leaf must be an ordinary child, with no symlink traversal.
func (h *Host) openParent() (*os.Root, string, error) {
	base, err := h.root.OpenRoot(".")
	if err != nil {
		return nil, "", err
	}
	parts := strings.Split(h.target, "/")
	for _, part := range parts[:len(parts)-1] {
		fi, err := base.Lstat(part)
		if err != nil {
			base.Close()
			return nil, "", err
		}
		if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			base.Close()
			return nil, "", policy.ErrScope
		}
		if err := rejectProtectedIdentity(base, fi); err != nil {
			base.Close()
			return nil, "", err
		}
		next, err := base.OpenRoot(part)
		base.Close()
		if err != nil {
			return nil, "", err
		}
		st, err := next.Stat(".")
		if err != nil {
			next.Close()
			return nil, "", err
		}
		if !os.SameFile(fi, st) {
			next.Close()
			return nil, "", policy.ErrScope
		}
		base = next
	}
	return base, parts[len(parts)-1], nil
}

// Root.Lstat supplies handle-based identity on Windows. Compare identity, not
// only spelling: an alternate filename must not authorize Git metadata.
func rejectProtectedIdentity(parent *os.Root, selected fs.FileInfo) error {
	git, err := parent.Lstat(".git")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !git.IsDir() && !git.Mode().IsRegular() || os.SameFile(selected, git) {
		return policy.ErrScope
	}
	return nil
}

func textFile(parent *os.Root, leaf string, selected bool) (string, fs.FileInfo, error) {
	fi, err := parent.Lstat(leaf)
	if err != nil {
		return "", nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > policy.MaxBytes {
		return "", nil, policy.ErrScope
	}
	if selected {
		if err := rejectProtectedIdentity(parent, fi); err != nil {
			return "", nil, err
		}
	}
	f, err := parent.Open(leaf)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil {
		return "", nil, err
	}
	if !actual.Mode().IsRegular() || !os.SameFile(fi, actual) {
		return "", nil, policy.ErrScope
	}
	b, err := io.ReadAll(io.LimitReader(f, policy.MaxBytes+1))
	if err != nil {
		return "", nil, err
	}
	final, err := f.Stat()
	if err != nil {
		return "", nil, err
	}
	if !policy.Text(string(b)) || !unchanged(actual, final) || int64(len(b)) != final.Size() {
		return "", nil, policy.ErrScope
	}
	return string(b), final, nil
}

func unchanged(a, b fs.FileInfo) bool {
	return os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func (h *Host) readSelected() (string, error) {
	parent, leaf, err := h.openParent()
	if err != nil {
		return "", err
	}
	defer parent.Close()
	s, _, err := textFile(parent, leaf, true)
	return s, err
}

// Apply uses an exclusive state claim to serialize authorized writers that
// share this host state. After Begin, all failures except a confirmed stale
// input deliberately leave the durable intent unresolved.
func (h *Host) Apply(ctx context.Context, p Review) (result error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.owner != h {
		return policy.ErrScope
	}
	if err := h.approved(p); err != nil {
		return err
	}
	lock, err := h.state.OpenFile(applyLock, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, fs.ErrExist) {
		return ErrBusy
	}
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, h.state.Remove(applyLock)) }()
	_, err = io.WriteString(lock, p.id+"\n")
	if err := errors.Join(err, lock.Sync(), lock.Close()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := h.log.Begin(p.id, p.stamp); err != nil {
		s, inspectErr := h.log.Status(p.id, p.stamp)
		if s == journal.Uncertain {
			return errors.Join(ErrUncertain, err, inspectErr)
		}
		return errors.Join(err, inspectErr)
	}
	stale := func() error {
		if err := h.log.Finish(p.id, p.stamp, journal.Stale); err != nil {
			return errors.Join(ErrUncertain, ErrStale, err)
		}
		return ErrStale
	}
	beforeReplaceError := func(err error) error {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, policy.ErrScope) {
			return stale()
		}
		return errors.Join(ErrUncertain, err)
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(ErrUncertain, err)
	}
	parent, leaf, err := h.openParent()
	if err != nil {
		return beforeReplaceError(err)
	}
	defer parent.Close()
	before, info, err := textFile(parent, leaf, true)
	if err != nil {
		return beforeReplaceError(err)
	}
	if policy.Digest(before) != p.oldDigest || info.Mode().Perm()&0200 == 0 {
		return stale()
	}
	tmp := ".pa-file-" + rand.Text()
	f, err := parent.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.Join(ErrUncertain, err)
	}
	defer parent.Remove(tmp)
	_, err = io.WriteString(f, p.after)
	if err := errors.Join(err, f.Chmod(info.Mode().Perm()), f.Sync(), f.Close()); err != nil {
		return errors.Join(ErrUncertain, err)
	}
	current, currentLeaf, err := h.openParent()
	if err != nil {
		return beforeReplaceError(err)
	}
	defer current.Close()
	a, err1 := parent.Stat(".")
	b, err2 := current.Stat(".")
	if err := errors.Join(err1, err2); err != nil {
		return errors.Join(ErrUncertain, err)
	}
	if !os.SameFile(a, b) {
		return stale()
	}
	now, nowInfo, err := textFile(current, currentLeaf, true)
	if err != nil {
		return beforeReplaceError(err)
	}
	if now != before || !unchanged(info, nowInfo) {
		return stale()
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(ErrUncertain, err)
	}
	// From this boundary, complete outcome accounting even if ctx is
	// canceled: a returned cancellation must not imply no write occurred.
	if err := parent.Rename(tmp, leaf); err != nil {
		return errors.Join(ErrUncertain, err)
	}
	if err := h.log.Finish(p.id, p.stamp, journal.Applied); err != nil {
		return errors.Join(ErrUncertain, err)
	}
	return nil
}
