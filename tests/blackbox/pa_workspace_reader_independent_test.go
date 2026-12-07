package blackbox

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

type independentWorkspaceLine struct {
	Number int `json:"number"`
	Text string `json:"text"`
}

type independentWorkspaceRead struct {
	Path string `json:"path"`
	Digest string `json:"digest"`
	Lines []independentWorkspaceLine `json:"lines"`
	Next int `json:"next_line"`
	Truncated bool `json:"truncated"`
}

type independentWorkspaceSearch struct {
	Hits []struct {
		Path string `json:"path"`
		Line independentWorkspaceLine `json:"line"`
	} `json:"hits"`
	Truncated bool `json:"truncated"`
}

type independentWorkspaceList struct {
	Entries []struct {
		Path string `json:"path"`
		Kind string `json:"kind"`
	} `json:"entries"`
	Truncated bool `json:"truncated"`
}

func oneIndependentWorkspaceResult[T any](t *testing.T, b []byte) T {
	t.Helper()
	x := lines[T](t, b)
	if len(x) != 1 {
		t.Fatalf("wanted one workspace result, got %d", len(x))
	}
	return x[0]
}

func TestPAWorkspaceExplicitRootsAndBoundsAcrossProcesses(t *testing.T) {
	const (
		aName = "qa-selected-workbench-目录"
		bName = "qa-other-workbench"
		path = "docs/guide.md"
		literal = "Needle=[.*]"
		line2 = "Needle=[.*] 仓颉\r\n"
		body = "needle=[.*] lowercase\r\n" + line2 + "Needle=[.*] later\r\nUnused last line"
		other = "Other selected copy only\r\n"
	)
	base := t.TempDir()
	a, b := filepath.Join(base, aName), filepath.Join(base, bName)
	put := func(root, content string) string {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	fileA, fileB := put(a, body), put(b, other)
	call := func(want int, args ...string) []byte {
		t.Helper()
		got := execute(t, "pa", append([]string{"workspace"}, args...)...)
		if got.code != want || (len(got.stderr) == 0) != (want == 0) || (want != 0 && len(got.stdout) != 0) ||
			bytes.Contains(got.stdout, []byte(aName)) || bytes.Contains(got.stdout, []byte(bName)) ||
			bytes.Contains(got.stderr, []byte(aName)) || bytes.Contains(got.stderr, []byte(bName)) ||
			bytes.Contains(got.stderr, []byte(path)) || bytes.Contains(got.stderr, []byte(literal)) {
			t.Fatalf("%v: exit=%d want=%d stdout=%q stderr=%q", args, got.code, want, got.stdout, got.stderr)
		}
		return got.stdout
	}
	call(2, "search", "-path=docs", "-query="+literal)
	call(2, "read", "-root="+a)
	call(3, "read", "-root="+a, "-path="+path, "-start-line=2", "-max-bytes=1")

	listed := oneIndependentWorkspaceResult[independentWorkspaceList](t, call(0, "list", "-root="+a, "-path=docs", "-max-entries=1"))
	if listed.Truncated || len(listed.Entries) != 1 || listed.Entries[0].Path != path || listed.Entries[0].Kind != "file" {
		t.Fatalf("unexpected scoped listing: %+v", listed)
	}
	read := oneIndependentWorkspaceResult[independentWorkspaceRead](t, call(0, "read", "-root="+a, "-path="+path, "-start-line=2", "-max-lines=1"))
	if read.Path != path || read.Digest != fmt.Sprintf("%x", sha256.Sum256([]byte(body))) || !read.Truncated || read.Next != 3 ||
		len(read.Lines) != 1 || read.Lines[0] != (independentWorkspaceLine{Number: 2, Text: line2}) {
		t.Fatalf("wrong original line bytes, bounds or full-file digest: %+v", read)
	}
	hits := oneIndependentWorkspaceResult[independentWorkspaceSearch](t, call(0, "search", "-root="+a, "-path=docs", "-query="+literal, "-max-hits=1"))
	if !hits.Truncated || len(hits.Hits) != 1 || hits.Hits[0].Path != path ||
		hits.Hits[0].Line != (independentWorkspaceLine{Number: 2, Text: line2}) {
		t.Fatalf("literal, case, or capped search mismatch: %+v", hits)
	}
	isolated := oneIndependentWorkspaceResult[independentWorkspaceRead](t, call(0, "read", "-root="+b, "-path="+path))
	if isolated.Truncated || isolated.Path != path || isolated.Digest != fmt.Sprintf("%x", sha256.Sum256([]byte(other))) ||
		len(isolated.Lines) != 1 || isolated.Lines[0] != (independentWorkspaceLine{Number: 1, Text: other}) {
		t.Fatalf("explicitly selecting a different root did not isolate the result: %+v", isolated)
	}
	for p, want := range map[string]string{fileA: body, fileB: other} {
		data, err := os.ReadFile(p)
		children, dirErr := os.ReadDir(filepath.Dir(p))
		if err != nil || string(data) != want || dirErr != nil || len(children) != 1 {
			t.Fatalf("read-only actions changed an ordinary fixture: %v %v", err, dirErr)
		}
	}
}
