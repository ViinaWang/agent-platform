// Package scopedread supplies only bounded local workspace reads. A host
// must explicitly choose a root before any request can be interpreted.
package scopedread

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	ErrScope   = errors.New("path or filesystem outside the local read scope")
	ErrRequest = errors.New("invalid bounded workspace read request")
	ErrLimit   = errors.New("workspace read limit exceeded")
	ErrText    = errors.New("workspace file is not bounded UTF-8 text")
	ErrChanged = errors.New("workspace object changed while being read")
)

const (
	MaxFileBytes = 256 << 10
	MaxLineBytes = 8 << 10
	MaxOutputBytes = 32 << 10
	MaxReadLines = 256
	MaxSearchHits = 128
	MaxListEntries = 128

	maxPathBytes = 1024
	maxComponent = 255
	maxDepth = 8
	maxDirectoryEntries = 512
	maxEntries = 4096
	maxRawBytes = 2 << 20
	operationTime = 3 * time.Second
)

type Host struct {
	root *os.Root
	volume uint64
}

// Open pins an explicitly selected absolute local directory. The host is
// responsible for selection and lifetime; a request cannot supply a new root.
func Open(ctx context.Context, absolute string) (*Host, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(absolute) > 4096 || !filepath.IsAbs(absolute) || !utf8.ValidString(absolute) || strings.HasPrefix(filepath.ToSlash(absolute), "//") {
		return nil, ErrScope
	}
	if err := pathVolume(absolute); err != nil {
		return nil, err
	}
	canonical, err := filepath.EvalSymlinks(filepath.Clean(absolute))
	if err != nil || !filepath.IsAbs(canonical) || filepath.Dir(canonical) == canonical || strings.HasPrefix(filepath.ToSlash(canonical), "//") {
		return nil, ErrScope
	}
	if err := pathVolume(canonical); err != nil {
		return nil, err
	}
	// Canonical root may live in hidden system directories (e.g. temp
	// storage), but it may not select any named protected subtree.
	for _, p := range strings.Split(filepath.ToSlash(strings.TrimPrefix(canonical, filepath.VolumeName(canonical))), "/") {
		if protected(p) || strings.ContainsFunc(p, invalidRune) {
			return nil, ErrScope
		}
	}
	r, err := os.OpenRoot(canonical)
	if err != nil {
		return nil, ErrScope
	}
	f, err := r.Open(".")
	if err != nil {
		r.Close()
		return nil, ErrScope
	}
	scopeErr := localVolume(f, canonical)
	volume, _, idErr := fileIdentity(f)
	_ = f.Close()
	if scopeErr != nil || idErr != nil || ctx.Err() != nil {
		r.Close()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, ErrScope
	}
	return &Host{root: r, volume: volume}, nil
}

func (h *Host) Close() error { return h.root.Close() }

// CheckRoot accepts only the filesystem identity of the opened directory
// behind this read pin. It does not expose a path or any root capability.
func (h *Host) CheckRoot(candidate fs.FileInfo) error {
	if h == nil || h.root == nil || candidate == nil || !candidate.IsDir() {
		return ErrScope
	}
	actual, err := h.root.Stat(".")
	if err != nil || !os.SameFile(actual, candidate) {
		return ErrScope
	}
	return nil
}

type operation struct {
	ctx context.Context
	volume uint64
	entryLeft, readLeft int
}

func (h *Host) op(ctx context.Context) (*operation, context.CancelFunc) {
	ctx, done := context.WithTimeout(ctx, operationTime)
	return &operation{ctx: ctx, volume: h.volume, entryLeft: maxEntries, readLeft: maxRawBytes}, done
}

func invalidRune(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }

func protected(name string) bool {
	lower := strings.ToLower(name)
	switch lower {
	case ".git", ".hg", ".svn", ".ssh", ".aws", ".gnupg", ".codex", ".kube", ".docker", ".secrets", ".env",
		"credentials.json", "secrets.json", "token.json", "tokens.json", "service-account.json":
		return true
	}
	stem := strings.SplitN(lower, ".", 2)[0]
	switch stem {
	case "id_rsa", "id_ed25519", "id_ecdsa", "id_dsa", "credentials", "secrets", "keychain", "keyring", "shadow":
		return true
	}
	switch filepath.Ext(lower) {
	case ".pem", ".key", ".pfx", ".p12", ".kdbx":
		return true
	}
	return false
}

func portable(name string) bool {
	if name == "" || len(name) > maxComponent || !utf8.ValidString(name) || strings.HasPrefix(name, ".") ||
		strings.TrimRight(name, " .") != name || strings.ContainsAny(name, `<>:"/\|?*`) ||
		strings.ContainsFunc(name, invalidRune) || protected(name) || !filepath.IsLocal(name) {
		return false
	}
	stem := strings.ToUpper(strings.TrimRight(strings.SplitN(name, ".", 2)[0], " "))
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return false
	}
	if after, ok := strings.CutPrefix(stem, "COM"); ok && utf8.RuneCountInString(after) == 1 && strings.Contains("123456789¹²³", after) {
		return false
	}
	if after, ok := strings.CutPrefix(stem, "LPT"); ok && strings.Contains("123456789¹²³", after) {
		return false
	}
	return true
}

func validPath(path string, dot bool) bool {
	if path == "." {
		return dot
	}
	if len(path) > maxPathBytes || !fs.ValidPath(path) {
		return false
	}
	parts := strings.Split(path, "/")
	if len(parts) > maxDepth {
		return false
	}
	for _, p := range parts {
		if !portable(p) {
			return false
		}
	}
	return true
}

func joined(parent, name string) string {
	if parent == "." {
		return name
	}
	return parent + "/" + name
}

func (o *operation) verify(f *os.File, singleFile bool) error {
	vol, links, err := fileIdentity(f)
	if err != nil || vol != o.volume || (singleFile && links != 1) {
		return ErrScope
	}
	return nil
}

func (o *operation) entries(dir *os.Root) ([]fs.DirEntry, error) {
	if err := o.ctx.Err(); err != nil {
		return nil, err
	}
	if o.entryLeft <= 0 {
		return nil, ErrLimit
	}
	f, err := dir.Open(".")
	if err != nil {
		return nil, ErrScope
	}
	defer f.Close()
	if err := o.verify(f, false); err != nil {
		return nil, err
	}
	var all []fs.DirEntry
	for {
		if err := o.ctx.Err(); err != nil {
			return nil, err
		}
		// ReadDir(0) means unbounded enumeration, not "read nothing".
		// The per-directory sentinel is permitted only inside the global budget.
		n := min(64, o.entryLeft, maxDirectoryEntries-len(all)+1)
		if n <= 0 {
			return nil, ErrLimit
		}
		batch, err := f.ReadDir(n)
		if len(batch) > n {
			return nil, ErrLimit
		}
		o.entryLeft -= len(batch)
		if len(all)+len(batch) > maxDirectoryEntries {
			return nil, ErrLimit
		}
		all = append(all, batch...)
		if errors.Is(err, io.EOF) {
			sort.Slice(all, func(i, j int) bool { return all[i].Name() < all[j].Name() })
			return all, nil
		}
		if err != nil || len(batch) == 0 {
			return nil, ErrScope
		}
	}
}

func (o *operation) exact(dir *os.Root, name string) (fs.FileInfo, error) {
	entries, err := o.entries(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Name() == name {
			return o.inspect(dir, e)
		}
	}
	// Open only the on-disk spelling, never a Windows short-name alias.
	return nil, ErrScope
}

func (o *operation) inspect(dir *os.Root, entry fs.DirEntry) (fs.FileInfo, error) {
	if err := o.ctx.Err(); err != nil {
		return nil, err
	}
	if !portable(entry.Name()) || (entry.Type() != 0 && entry.Type() != fs.ModeDir) {
		return nil, ErrScope
	}
	fi, err := dir.Lstat(entry.Name())
	if err != nil || (!fi.Mode().IsRegular() && fi.Mode().Type() != fs.ModeDir) {
		return nil, ErrScope
	}
	return fi, nil
}

func (o *operation) child(dir *os.Root, name string, before fs.FileInfo) (*os.Root, error) {
	if err := o.ctx.Err(); err != nil {
		return nil, err
	}
	if before.Mode().Type() != fs.ModeDir {
		return nil, ErrScope
	}
	next, err := dir.OpenRoot(name)
	if err != nil {
		return nil, ErrScope
	}
	f, err := next.Open(".")
	if err != nil {
		next.Close()
		return nil, ErrScope
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !os.SameFile(before, fi) || o.verify(f, false) != nil {
		next.Close()
		return nil, ErrScope
	}
	return next, nil
}

func (o *operation) directory(root *os.Root, path string) (*os.Root, func(), error) {
	if path == "." {
		return root, func() {}, nil
	}
	current := root
	for _, name := range strings.Split(path, "/") {
		fi, err := o.exact(current, name)
		var next *os.Root
		if err == nil {
			next, err = o.child(current, name, fi)
		}
		if current != root {
			current.Close()
		}
		if err != nil {
			return nil, nil, err
		}
		current = next
	}
	return current, func() { _ = current.Close() }, nil
}

func (o *operation) file(dir *os.Root, name string, before fs.FileInfo) (*os.File, fs.FileInfo, error) {
	if err := o.ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil, ErrScope
	}
	f, err := dir.OpenFile(name, readFlags, 0)
	if err != nil {
		return nil, nil, ErrScope
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || !os.SameFile(before, fi) || o.verify(f, true) != nil {
		f.Close()
		return nil, nil, ErrScope
	}
	return f, fi, nil
}
