package scopedread

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/ViinaWang/agent-platform/internal/pa/contracts"
)

var _ contracts.WorkspaceReader = (*Host)(nil)

func limit(value, fallback, maximum int) (int, bool) {
	if value == 0 {
		return fallback, true
	}
	return value, value > 0 && value <= maximum
}

func (o *operation) load(dir *os.Root, name string, before fs.FileInfo) (string, error) {
	f, fi, err := o.file(dir, name, before)
	if err != nil {
		return "", err
	}
	defer f.Close()
	budget := min(o.readLeft, MaxFileBytes)
	if fi.Size() > int64(budget) || fi.Size() < 0 {
		return "", ErrLimit
	}
	// A size sampled before a read is not a bound on a growing file.
	reader := io.LimitReader(f, int64(budget)+1)
	buf := make([]byte, 8192)
	data := make([]byte, 0, int(fi.Size()))
	for {
		if err := o.ctx.Err(); err != nil {
			return "", err
		}
		n, err := reader.Read(buf)
		o.readLeft -= n
		data = append(data, buf[:n]...)
		if len(data) > budget {
			return "", ErrLimit
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || n == 0 {
			return "", ErrScope
		}
	}
	end, err := f.Stat()
	if err != nil || !os.SameFile(fi, end) || end.Size() != fi.Size() ||
		!end.ModTime().Equal(fi.ModTime()) || int64(len(data)) != end.Size() || o.verify(f, true) != nil {
		return "", ErrChanged
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", ErrText
	}
	text := string(data)
	if strings.ContainsFunc(text, func(r rune) bool {
		return invalidRune(r) && r != '\t' && r != '\r' && r != '\n'
	}) {
		return "", ErrText
	}
	return text, nil
}

func cutLine(s string) (line, rest string) {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i+1], s[i+1:]
	}
	return s, ""
}

func (h *Host) Read(ctx context.Context, r contracts.ReadRequest) (contracts.ReadResult, error) {
	lines, okL := limit(r.MaxLines, 64, MaxReadLines)
	bytes, okB := limit(r.MaxBytes, MaxOutputBytes, MaxOutputBytes)
	start, okS := limit(r.StartLine, 1, MaxFileBytes+1)
	if !okL || !okB || !okS || !validPath(r.Path, false) {
		return contracts.ReadResult{}, ErrRequest
	}
	o, done := h.op(ctx)
	defer done()
	parent, name := ".", r.Path
	if i := strings.LastIndexByte(r.Path, '/'); i >= 0 {
		parent, name = r.Path[:i], r.Path[i+1:]
	}
	dir, close, err := o.directory(h.root, parent)
	if err != nil {
		return contracts.ReadResult{}, err
	}
	defer close()
	fi, err := o.exact(dir, name)
	if err != nil {
		return contracts.ReadResult{}, err
	}
	content, err := o.load(dir, name, fi)
	if err != nil {
		return contracts.ReadResult{}, err
	}
	digest := sha256.Sum256([]byte(content))
	out := contracts.ReadResult{Path: r.Path, Digest: hex.EncodeToString(digest[:]), Lines: make([]contracts.Line, 0, lines)}
	for n := 1; content != ""; n++ {
		if err := o.ctx.Err(); err != nil {
			return contracts.ReadResult{}, err
		}
		line, rest := cutLine(content)
		content = rest
		if n < start {
			continue
		}
		if len(line) > MaxLineBytes {
			if len(out.Lines) == 0 {
				return contracts.ReadResult{}, ErrLimit
			}
			out.Truncated, out.NextLine = true, n
			break
		}
		if len(out.Lines) == lines || len(line) > bytes {
			if len(out.Lines) == 0 {
				return contracts.ReadResult{}, ErrLimit
			}
			out.Truncated, out.NextLine = true, n
			break
		}
		bytes -= len(line)
		out.Lines = append(out.Lines, contracts.Line{Number: n, Text: line})
	}
	if err := o.ctx.Err(); err != nil {
		return contracts.ReadResult{}, err
	}
	return out, nil
}

func (h *Host) List(ctx context.Context, r contracts.ListRequest) (contracts.ListResult, error) {
	cap, ok := limit(r.MaxEntries, 64, MaxListEntries)
	if !ok || !validPath(r.Path, true) {
		return contracts.ListResult{}, ErrRequest
	}
	o, done := h.op(ctx)
	defer done()
	dir, close, err := o.directory(h.root, r.Path)
	if err != nil {
		return contracts.ListResult{}, err
	}
	defer close()
	entries, err := o.entries(dir)
	if err != nil {
		return contracts.ListResult{}, err
	}
	out := contracts.ListResult{Entries: make([]contracts.Entry, 0, cap)}
	for _, entry := range entries {
		if err := o.ctx.Err(); err != nil {
			return contracts.ListResult{}, err
		}
		name := entry.Name()
		p := joined(r.Path, name)
		if !validPath(p, false) {
			continue
		}
		fi, err := o.inspect(dir, entry)
		if err != nil {
			continue
		}
		kind := "file"
		if fi.IsDir() {
			next, err := o.child(dir, name, fi)
			if err != nil {
				continue
			}
			next.Close()
			kind = "directory"
		} else {
			if fi.Size() > MaxFileBytes {
				continue
			}
			f, _, err := o.file(dir, name, fi)
			if err != nil {
				continue
			}
			f.Close()
		}
		if len(out.Entries) == cap {
			out.Truncated = true
			break
		}
		out.Entries = append(out.Entries, contracts.Entry{Path: p, Kind: kind})
	}
	if err := o.ctx.Err(); err != nil {
		return contracts.ListResult{}, err
	}
	return out, nil
}

type search struct {
	op *operation
	query string
	hitsLeft, outputLeft int
	out contracts.SearchResult
	stopped bool
}

func (h *Host) Search(ctx context.Context, r contracts.SearchRequest) (contracts.SearchResult, error) {
	hits, okH := limit(r.MaxHits, 32, MaxSearchHits)
	bytes, okB := limit(r.MaxBytes, MaxOutputBytes, MaxOutputBytes)
	if !okH || !okB || !validPath(r.Path, true) || r.Query == "" || len(r.Query) > 256 ||
		!utf8.ValidString(r.Query) || strings.ContainsFunc(r.Query, invalidRune) {
		return contracts.SearchResult{}, ErrRequest
	}
	o, done := h.op(ctx)
	defer done()
	dir, close, err := o.directory(h.root, r.Path)
	if err != nil {
		return contracts.SearchResult{}, err
	}
	defer close()
	s := search{op: o, query: r.Query, hitsLeft: hits, outputLeft: bytes,
		out: contracts.SearchResult{Hits: make([]contracts.Match, 0, hits)}}
	if err := s.visit(dir, r.Path); err != nil {
		return contracts.SearchResult{}, err
	}
	if err := o.ctx.Err(); err != nil {
		return contracts.SearchResult{}, err
	}
	return s.out, nil
}

func (s *search) visit(dir *os.Root, path string) error {
	if err := s.op.ctx.Err(); err != nil {
		return err
	}
	if s.op.entryLeft <= 0 {
		s.out.Truncated, s.stopped = true, true
		return nil
	}
	entries, err := s.op.entries(dir)
	if errors.Is(err, ErrLimit) {
		// The raw directory cannot be completely enumerated within the
		// budget. Never sort a platform-dependent partial enumeration.
		s.out.Truncated = true
		s.stopped = s.op.entryLeft <= 0
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := s.op.ctx.Err(); err != nil {
			return err
		}
		if s.op.entryLeft <= 0 {
			s.out.Truncated, s.stopped = true, true
			return nil
		}
		name := entry.Name()
		p := joined(path, name)
		if !validPath(p, false) {
			if portable(name) && entry.IsDir() {
				s.out.Truncated = true
			}
			continue
		}
		fi, err := s.op.inspect(dir, entry)
		if err != nil {
			continue
		}
		if fi.IsDir() {
			if descent, err := s.op.child(dir, name, fi); err == nil {
				err := s.visit(descent, p)
				descent.Close()
				if err != nil && !errors.Is(err, ErrScope) {
					return err
				}
			}
		} else if fi.Size() > MaxFileBytes {
			s.out.Truncated = true
		} else if content, err := s.op.load(dir, name, fi); err == nil {
			if err := s.match(p, content); err != nil {
				return err
			}
		} else if errors.Is(err, ErrLimit) {
			s.out.Truncated, s.stopped = true, true
		}
		if s.stopped {
			return nil
		}
	}
	return nil
}

func (s *search) match(path, value string) error {
	for n := 1; value != ""; n++ {
		if err := s.op.ctx.Err(); err != nil {
			return err
		}
		line, rest := cutLine(value)
		value = rest
		if len(line) > MaxLineBytes {
			s.out.Truncated = true
			continue
		}
		if !strings.Contains(line, s.query) {
			continue
		}
		if s.hitsLeft == 0 || len(line) > s.outputLeft {
			s.out.Truncated, s.stopped = true, true
			break
		}
		s.hitsLeft--
		s.outputLeft -= len(line)
		s.out.Hits = append(s.out.Hits, contracts.Match{Path: path, Line: contracts.Line{Number: n, Text: line}})
	}
	return nil
}
