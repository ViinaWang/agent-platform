package filework

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	"github.com/ViinaWang/agent-platform/internal/pa/policy"
)

const testTarget = "notes/Review 记录.txt"

func config(t *testing.T, backend Backend) Config {
	t.Helper()
	c := Config{Root: t.TempDir(), State: t.TempDir(), Target: testTarget, Backend: backend, Create: true}
	if err := os.Mkdir(filepath.Join(c.Root, "notes"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.Root, filepath.FromSlash(c.Target)), []byte("ready\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return c
}

func openHost(t *testing.T, c Config) *Host {
	t.Helper()
	h, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	return h
}

func propose(t *testing.T, h *Host, id, text string) Review {
	t.Helper()
	p, err := h.Prepare(t.Context(), id, 1, text)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func wantState(t *testing.T, h *Host, id string, want journal.State) {
	t.Helper()
	if got, err := h.Status(t.Context(), id, 1); err != nil || got != want {
		t.Fatalf("state = %q %v; want %q", got, err, want)
	}
}

func wantBytes(t *testing.T, c Config, expected string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(c.Root, filepath.FromSlash(c.Target)))
	if err != nil || string(b) != expected {
		t.Fatalf("target = %q %v; want %q", b, err, expected)
	}
}

func TestSelectedFileApprovalAcrossReopen(t *testing.T) {
	for _, backend := range []Backend{Files, SQLite} {
		t.Run(string(backend), func(t *testing.T) {
			ctx := t.Context()
			c := config(t, backend)
			h := openHost(t, c)
			p := propose(t, h, "host-run", "reviewed\r\n")
			if p.Path() != c.Target || p.Before() != "ready\r\n" || p.After() != "reviewed\r\n" || p.Version() != policy.Digest(p.Before()) || p.ReplacementVersion() != policy.Digest(p.After()) || len(p.Stamp()) != 64 {
				t.Fatal("preview changed bytes or lost binding")
			}
			if err := h.Apply(ctx, p); !errors.Is(err, journal.ErrConflict) {
				t.Fatalf("unauthorized apply: %v", err)
			}
			if err := h.Decide(ctx, p, true); err != nil {
				t.Fatal(err)
			}
			wantBytes(t, c, p.Before())
			c.Create = false
			reopened := openHost(t, c)
			if err := reopened.Apply(ctx, p); !errors.Is(err, policy.ErrScope) {
				t.Fatalf("foreign proposal: %v", err)
			}
			if _, err := reopened.RestoreForApply(ctx, "host-run", 1, "changed replacement", p.Version()); !errors.Is(err, journal.ErrConflict) {
				t.Fatalf("mismatched restore: %v", err)
			}
			q, err := reopened.RestoreForApply(ctx, "host-run", 1, p.After(), p.Version())
			if err != nil || p.Stamp() != q.Stamp() || q.Before() != "" {
				t.Fatalf("reopened stamp/snapshot: %v", err)
			}
			if err := reopened.Decide(ctx, q, true); !errors.Is(err, policy.ErrScope) {
				t.Fatalf("restored proposal can decide: %v", err)
			}
			if err := reopened.Apply(ctx, q); err != nil {
				t.Fatal(err)
			}
			wantBytes(t, c, p.After())
			wantState(t, reopened, "host-run", journal.Applied)
			if err := reopened.Apply(ctx, q); !errors.Is(err, journal.ErrConflict) {
				t.Fatalf("second apply: %v", err)
			}
		})
	}
}

func TestStaleOrRejectedDoesNotWrite(t *testing.T) {
	for _, backend := range []Backend{Files, SQLite} {
		t.Run(string(backend), func(t *testing.T) {
			c := config(t, backend)
			h := openHost(t, c)
			ctx := t.Context()
			r := propose(t, h, "reject", "replacement")
			if err := h.Decide(ctx, r, false); err != nil {
				t.Fatal(err)
			}
			if err := h.Apply(ctx, r); !errors.Is(err, journal.ErrConflict) {
				t.Fatalf("rejected apply: %v", err)
			}
			wantState(t, h, "reject", journal.Rejected)
			p := propose(t, h, "stale", "replacement")
			if err := h.Decide(ctx, p, true); err != nil {
				t.Fatal(err)
			}
			const manual = "manually modified"
			if err := os.WriteFile(filepath.Join(c.Root, filepath.FromSlash(c.Target)), []byte(manual), 0600); err != nil {
				t.Fatal(err)
			}
			if err := h.Apply(ctx, p); !errors.Is(err, ErrStale) {
				t.Fatalf("stale apply: %v", err)
			}
			wantState(t, h, "stale", journal.Stale)
			wantBytes(t, c, manual)
		})
	}
}

func TestConfigScopeBindsRootStateTargetBackend(t *testing.T) {
	c := config(t, Files)
	h := openHost(t, c)
	p := propose(t, h, "run", "replacement")
	base := c
	base.Create = false
	for _, candidate := range []Config{
		{c.Root, c.State, "other.txt", c.Backend, false},
		{c.Root, c.State, c.Target, SQLite, false},
		{t.TempDir(), c.State, c.Target, Files, false},
		{c.Root, c.Root, c.Target, Files, true},
	} {
		if unexpected, err := Open(candidate); err == nil {
			unexpected.Close()
			t.Fatal("accepted different scope")
		}
	}
	if q := propose(t, openHost(t, base), "run", p.After()); q.Stamp() != p.Stamp() {
		t.Fatal("same scope gave different stamps")
	}
	c.State = t.TempDir()
	if q := propose(t, openHost(t, c), "run", p.After()); q.Stamp() == p.Stamp() {
		t.Fatal("different state directory shared a stamp")
	}
}

func TestMalformedPathsLinksAndTextRejected(t *testing.T) {
	for _, p := range []string{"", ".", "/absolute", "../notes", "a/../b", "a/./b", "a//b", `a\b`, "notes/.Git/config", "a:alt", "one.", "two ", "notes/CON.txt", "notes/a\u202e.txt"} {
		if validTarget(p) {
			t.Fatalf("accepted path %q", p)
		}
	}
	c := config(t, Files)
	h := openHost(t, c)
	for _, bad := range []string{"\xff", "a\x00b", strings.Repeat("a", policy.MaxBytes+1)} {
		if _, err := h.Prepare(t.Context(), "bad", 1, bad); !errors.Is(err, policy.ErrScope) {
			t.Fatalf("bad replacement: %v", err)
		}
	}
	file := filepath.Join(c.Root, filepath.FromSlash(c.Target))
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Prepare(t.Context(), "directory", 1, "text"); !errors.Is(err, policy.ErrScope) {
		t.Fatalf("accepted directory: %v", err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte{0xff, 0}, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Prepare(t.Context(), "binary", 1, "text"); !errors.Is(err, policy.ErrScope) {
		t.Fatalf("accepted binary: %v", err)
	}
}

func TestLinkedTargetAndParentRejected(t *testing.T) {
	ctx := t.Context()
	for _, leaf := range []bool{true, false} {
		c := config(t, Files)
		h := openHost(t, c)
		other := config(t, Files)
		local := filepath.Join(c.Root, "notes")
		external := filepath.Join(other.Root, "notes")
		if leaf {
			local = filepath.Join(c.Root, filepath.FromSlash(c.Target))
			external = filepath.Join(other.Root, filepath.FromSlash(c.Target))
		}
		if err := os.RemoveAll(local); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(external, local); err != nil {
			t.Skipf("test host cannot create a symlink: %v", err)
		}
		if _, err := h.Prepare(ctx, "link", 1, "proposed"); !errors.Is(err, policy.ErrScope) {
			t.Fatalf("accepted linked target (leaf=%v): %v", leaf, err)
		}
		wantBytes(t, other, "ready\r\n")
	}
}

type testJournal struct {
	operationLog
	onBegin func()
	onFinish error
}

func (l testJournal) Begin(id, bind string) error {
	if err := l.operationLog.Begin(id, bind); err != nil {
		return err
	}
	if l.onBegin != nil {
		l.onBegin()
	}
	return nil
}

func (l testJournal) Finish(id, bind string, s journal.State) error {
	if l.onFinish != nil {
		return l.onFinish
	}
	return l.operationLog.Finish(id, bind, s)
}

func TestCancellationAndOutcomeFailureLeaveNoReplay(t *testing.T) {
	for _, mode := range []string{"cancel-before-intent", "cancel-after-intent", "outcome-failure"} {
		t.Run(mode, func(t *testing.T) {
			c := config(t, SQLite)
			h := openHost(t, c)
			p := propose(t, h, "retry", "replacement")
			if err := h.Decide(t.Context(), p, true); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			want, body := journal.Uncertain, p.Before()
			var wantErr = ErrUncertain
			switch mode {
			case "cancel-before-intent":
				cancel()
				want, wantErr = journal.Approved, context.Canceled
			case "cancel-after-intent":
				h.log = testJournal{operationLog: h.log, onBegin: cancel}
			case "outcome-failure":
				h.log = testJournal{operationLog: h.log, onFinish: errors.New("synthetic outcome write failure")}
				body = p.After()
			}
			if err := h.Apply(ctx, p); !errors.Is(err, wantErr) {
				t.Fatalf("apply: %v", err)
			}
			c.Create = false
			reopened := openHost(t, c)
			wantState(t, reopened, "retry", want)
			wantBytes(t, c, body)
			if want == journal.Uncertain {
				if _, err := reopened.RestoreForApply(t.Context(), "retry", 1, p.After(), p.Version()); !errors.Is(err, ErrUncertain) {
					t.Fatalf("uncertain intent restored: %v", err)
				}
			}
		})
	}
}

func TestExistingApplyLockIsNeverClearedByNextHost(t *testing.T) {
	c := config(t, Files)
	h := openHost(t, c)
	p := propose(t, h, "run", "draft")
	if err := h.Decide(t.Context(), p, true); err != nil {
		t.Fatal(err)
	}
	fi := filepath.Join(c.State, applyLock)
	if err := os.WriteFile(fi, []byte("interrupted apply"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := h.Apply(t.Context(), p); !errors.Is(err, ErrBusy) {
		t.Fatalf("existing lock: %v", err)
	}
	if _, err := os.Stat(fi); err != nil {
		t.Fatalf("existing lock disappeared: %v", err)
	}
	wantState(t, h, "run", journal.Approved)
	wantBytes(t, c, p.Before())
}

func TestProtectedMetadataIdentity(t *testing.T) {
	t.Run("metadata-directory-and-ordinary-file", func(t *testing.T) {
		c := config(t, Files)
		h := openHost(t, c)
		if err := os.Mkdir(filepath.Join(c.Root, ".git"), 0700); err != nil {
			t.Fatal(err)
		}
		fi, err := h.root.Lstat(".git")
		if err != nil {
			t.Fatal(err)
		}
		if err := rejectProtectedIdentity(h.root, fi); !errors.Is(err, policy.ErrScope) {
			t.Fatalf("protected directory identity not rejected: %v", err)
		}
		if p := propose(t, h, "ordinary", "draft"); p.Before() != "ready\r\n" {
			t.Fatal("ordinary nested file should remain reviewable")
		}
	})
	t.Run("metadata-file-identity", func(t *testing.T) {
		c := config(t, Files)
		protected := filepath.Join(c.Root, "notes", ".git")
		if err := os.WriteFile(protected, []byte("synthetic metadata marker"), 0600); err != nil {
			t.Fatal(err)
		}
		// A second name for the same synthetic file tests identity on
		// filesystems supporting hard links; no platform alias is required.
		c.Target = "notes/selected.txt"
		if err := os.Link(protected, filepath.Join(c.Root, filepath.FromSlash(c.Target))); err != nil {
			t.Skipf("test filesystem does not support this link fixture: %v", err)
		}
		if h, err := Open(c); !errors.Is(err, policy.ErrScope) {
			if h != nil {
				h.Close()
			}
			t.Fatalf("protected file identity not rejected: %v", err)
		}
		if _, err := os.Stat(filepath.Join(c.State, scopeFile)); !os.IsNotExist(err) {
			t.Fatal("invalid selection initialized state")
		}
	})
}
