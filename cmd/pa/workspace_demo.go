package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/ViinaWang/agent-platform/internal/contract"
	"github.com/ViinaWang/agent-platform/internal/pa/journal"
	"github.com/ViinaWang/agent-platform/internal/pa/policy"
	"github.com/ViinaWang/agent-platform/internal/pa/run"
	"github.com/ViinaWang/agent-platform/internal/pa/team"
	"github.com/ViinaWang/agent-platform/internal/pa/workspace"
)

const (
	fixturePath     = "README.md"
	fixtureBefore   = "# Demo README\n\nOriginal mock documentation.\n"
	fixtureAfter    = team.Text
	fixtureFrame    = uint64(2)
	pairMarker      = ".pa-review-demo"
	markerPrefix    = "pa-demo-v1:"
	workspaceRefuse = 3
)

var errReviewVersion = errors.New("README version does not match the review")

type workspaceArgs struct {
	action, dir, state, runID, version, backend string
	useTeam                                     bool
}

type workspaceReply struct {
	State          string  `json:"state"`
	RunID          string  `json:"run_id,omitempty"`
	Frame          uint64  `json:"frame,omitempty"`
	ID             string  `json:"id,omitempty"`
	Path           string  `json:"path,omitempty"`
	Version        string  `json:"version,omitempty"`
	Before         *string `json:"before,omitempty"`
	After          *string `json:"after,omitempty"`
	CurrentVersion string       `json:"current_version,omitempty"`
	Team           *team.Report `json:"team,omitempty"`
}

func (a workspaceArgs) validate() error {
	if a.useTeam && (a.action == "init" || a.action == "status") {
		return errors.New("-team-draft requires a review or apply operation")
	}
	if _, err := a.statePrefix(); err != nil {
		return err
	}
	if !filepath.IsAbs(a.dir) || !filepath.IsAbs(a.state) {
		return errors.New("workspace demo requires explicit absolute -workspace and -state directories")
	}
	switch a.action {
	case "init":
		if a.runID == "" && a.version == "" {
			return nil
		}
	case "preview", "status":
		if _, err := policy.FrameID(a.runID, fixtureFrame); err == nil && a.version == "" {
			return nil
		}
	case "approve", "reject", "apply":
		if _, err := policy.FrameID(a.runID, fixtureFrame); err == nil && len(a.version) == 64 && strings.ToLower(a.version) == a.version {
			if _, err := hex.DecodeString(a.version); err == nil {
				return nil
			}
		}
	}
	return errors.New("use init without an ID; preview/status with -run-id; approve/reject/apply also need -expect-version")
}

func workspaceDemo(ctx context.Context, args workspaceArgs, stdout, stderr io.Writer) int {
	if err := args.validate(); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if ctx.Err() != nil {
		return 130
	}
	// Open verifies canonical disjointness before creating any fixtures.
	w, err := workspace.Open(args.dir, args.state)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer w.Close()

	root, err := os.OpenRoot(args.dir)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer root.Close()
	stateRoot, err := os.OpenRoot(args.state)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer stateRoot.Close()

	prefix, _ := args.statePrefix()
	if args.action == "init" {
		if err := initializePair(root, stateRoot, prefix); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	identity, err := pairIdentity(root, stateRoot, prefix)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if args.backend == "sqlite" {
		w, err = workspace.OpenSQLite(args.dir, args.state, identity, args.action == "init")
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		defer w.Close()
	}
	if args.action == "init" {
		return writeWorkspaceReply(stdout, stderr, workspaceReply{State: "initialized"}, 0)
	}
	id, _ := policy.FrameID(args.runID, fixtureFrame)
	reply := workspaceReply{RunID: args.runID, Frame: fixtureFrame, ID: id, Path: fixturePath}
	if args.action != "status" {
		err = runWorkspaceAction(ctx, args, w, &reply)
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return 130
		}
	}
	recorded, statusErr := w.Status(args.runID, fixtureFrame)
	reply.State = string(recorded)
	if args.action == "status" {
		if current, readErr := w.Read(fixturePath); readErr == nil {
			reply.CurrentVersion = policy.Digest(current)
		}
	}
	code := 0
	switch {
	case statusErr != nil:
		fmt.Fprintln(stderr, statusErr)
		code = 1
	case errors.Is(err, errReviewVersion), errors.Is(err, workspace.ErrStale), errors.Is(err, journal.ErrConflict):
		fmt.Fprintln(stderr, err)
		code = workspaceRefuse
	case err != nil:
		fmt.Fprintln(stderr, err)
		code = 1
	}
	return writeWorkspaceReply(stdout, stderr, reply, code)
}

func writeWorkspaceReply(stdout, stderr io.Writer, reply workspaceReply, code int) int {
	if err := json.NewEncoder(stdout).Encode(reply); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return code
}

type capturedProposal struct {
	value run.Proposal
}

func (p *capturedProposal) Propose(ctx context.Context, v run.Proposal) (run.Decision, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if p.value.Frame != 0 || v.Frame != fixtureFrame || v.Path != fixturePath || v.Replacement != fixtureAfter {
		return "", errors.New("unexpected mock proposal")
	}
	p.value = v
	// The provider relinquishes control here; it never receives an approval
	// or handle. Only the explicitly selected host action can change state.
	return run.Suspend, nil
}

func runWorkspaceAction(ctx context.Context, args workspaceArgs, w *workspace.Workspace, reply *workspaceReply) error {
	replacement := fixtureAfter
	if args.useTeam {
		report, err := team.Run(ctx, team.ReviewPermit())
		if err != nil {
			return err
		}
		if report.Draft == nil || report.Draft.Path != fixturePath {
			return errors.New("no authorized aggregate draft")
		}
		replacement = report.Draft.Replacement
		if args.action == "preview" {
			reply.Team = &report
		}
	}
	script, err := streamDemo(0, &replacement)
	if err != nil {
		return err
	}
	capture := new(capturedProposal)
	result, err := run.ExecuteProvider(ctx, args.runID, script, capture, func(contract.Event) error { return nil })
	if err != nil {
		return err
	}
	if result.Phase != run.Suspended {
		return errors.New("mock provider did not produce a proposal")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	p := capture.value
	if args.action == "apply" {
		// Approval is recovered by exact binding; the expected digest is
		// not authorization. Apply re-checks live bytes and records stale.
		prepared, err := w.RestoreForApply(p.RunID, p.Frame, p.Path, p.Replacement, args.version)
		if err != nil {
			return err
		}
		reply.Version = prepared.Version()
		return w.Apply(prepared)
	}
	prepared, err := w.Prepare(p.RunID, p.Frame, p.Path, p.Replacement)
	if err != nil {
		return err
	}
	reply.Version = prepared.Version()
	if args.action == "preview" {
		before, after := prepared.Before(), prepared.After()
		reply.Before, reply.After = &before, &after
		return nil
	}
	if prepared.Version() != args.version {
		return errReviewVersion
	}
	return w.Decide(prepared, args.action == "approve")
}

func initializePair(root, state *os.Root, prefix string) error {
	for _, dir := range []*os.Root{root, state} {
		entries, err := fs.ReadDir(dir.FS(), ".")
		if err != nil {
			return err
		}
		if len(entries) != 0 {
			return errors.New("workspace demo initialization requires two empty directories")
		}
	}
	if err := createFixture(root, fixturePath, fixtureBefore); err != nil {
		return err
	}
	marker := prefix + rand.Text() + "\n"
	if err := createFixture(state, pairMarker, marker); err != nil {
		return err
	}
	return createFixture(root, pairMarker, marker)
}

func createFixture(root *os.Root, path, contents string) error {
	f, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := io.WriteString(f, contents)
	return errors.Join(writeErr, f.Sync(), f.Close())
}

func pairIdentity(root, state *os.Root, prefix string) (string, error) {
	read := func(dir *os.Root) (string, error) {
		fi, err := dir.Lstat(pairMarker)
		if err != nil {
			return "", err
		}
		if !fi.Mode().IsRegular() {
			return "", errors.New("marker is not a regular file")
		}
		f, err := dir.Open(pairMarker)
		if err != nil {
			return "", err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !os.SameFile(st, fi) {
			return "", errors.New("workspace demo marker changed")
		}
		data, err := io.ReadAll(io.LimitReader(f, 129))
		if err != nil {
			return "", err
		}
		if len(data) > 128 || !strings.HasPrefix(string(data), prefix) || !strings.HasSuffix(string(data), "\n") {
			return "", errors.New("invalid workspace demo marker")
		}
		return string(data), nil
	}
	workspaceMarker, wErr := read(root)
	stateMarker, sErr := read(state)
	if wErr != nil || sErr != nil || workspaceMarker != stateMarker {
		return "", errors.New("workspace and state are not the same initialized demo pair for this state backend")
	}
	return workspaceMarker, nil
}
