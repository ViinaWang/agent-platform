// Package workspacedemo exposes the trusted host lifecycle for a paired demo
// workspace. It never accepts a tool path, model endpoint or arbitrary draft.
package workspacedemo

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	fixturePath = "README.md"
	fixtureBefore = "# Demo README\n\nOriginal mock documentation.\n"
	fixtureAfter = team.Text
	fixtureFrame = uint64(2)
	pairMarker = ".pa-review-demo"
)

type Action string

const (
	Init Action = "init"
	Preview Action = "preview"
	Status Action = "status"
	Approve Action = "approve"
	Reject Action = "reject"
	Apply Action = "apply"
)

var ErrReviewVersion = errors.New("README version does not match the review")
var ErrRequest = errors.New("invalid workspace demo request")

type Location struct {
	Dir, StateDir, Backend string
}

// Selection is bound to the markers and canonical paths of an existing pair.
// Its fields are deliberately private so a view cannot swap paths on Apply.
type Selection struct {
	location Location
	identity string
}

func (s Selection) Location() Location { return s.location }

func Select(ctx context.Context, loc Location) (Selection, error) {
	if !localAbsolute(loc.Dir) || !localAbsolute(loc.StateDir) {
		return Selection{}, errors.New("select two absolute local folders")
	}
	var err error
	if loc.Dir, err = filepath.EvalSymlinks(filepath.Clean(loc.Dir)); err != nil {
		return Selection{}, err
	}
	if loc.StateDir, err = filepath.EvalSymlinks(filepath.Clean(loc.StateDir)); err != nil {
		return Selection{}, err
	}
	if !localAbsolute(loc.Dir) || !localAbsolute(loc.StateDir) {
		return Selection{}, errors.New("canonical folders must be absolute local paths")
	}
	if loc.Backend == "" {
		loc.Backend = "files"
	}
	// Open only validates the pair; it never initializes or applies.
	_, identity, err := execute(ctx, loc, "", Request{Action: Status, RunID: "desktop-selection"}, true)
	if err != nil {
		return Selection{}, err
	}
	return Selection{location: loc, identity: identity}, nil
}

func localAbsolute(path string) bool {
	return filepath.IsAbs(path) && !strings.HasPrefix(filepath.ToSlash(path), "//")
}

func (s Selection) Execute(ctx context.Context, req Request) (Reply, error) {
	if s.identity == "" || req.Action == Init {
		return Reply{}, ErrRequest
	}
	for _, path := range []string{s.location.Dir, s.location.StateDir} {
		if real, err := filepath.EvalSymlinks(path); err != nil || real != path {
			return Reply{}, errors.New("selected folder no longer resolves to its original location")
		}
	}
	reply, _, err := execute(ctx, s.location, s.identity, req, false)
	return reply, err
}

type Request struct {
	Action Action
	RunID, Version string
	UseTeam bool
}

type Reply struct {
	State string `json:"state"`
	RunID string `json:"run_id,omitempty"`
	Frame uint64 `json:"frame,omitempty"`
	ID string `json:"id,omitempty"`
	Path string `json:"path,omitempty"`
	Version string `json:"version,omitempty"`
	Before *string `json:"before,omitempty"`
	After *string `json:"after,omitempty"`
	CurrentVersion string `json:"current_version,omitempty"`
	Team *team.Report `json:"team,omitempty"`
}

func (r Request) validate(loc Location) error {
	if r.UseTeam && (r.Action == Init || r.Action == Status) {
		return errors.Join(ErrRequest, errors.New("-team-draft requires a review or apply operation"))
	}
	if _, err := prefix(loc.Backend); err != nil {
		return errors.Join(ErrRequest, err)
	}
	if !filepath.IsAbs(loc.Dir) || !filepath.IsAbs(loc.StateDir) {
		return errors.Join(ErrRequest, errors.New("workspace demo requires explicit absolute -workspace and -state directories"))
	}
	switch r.Action {
	case Init:
		if r.RunID == "" && r.Version == "" {
			return nil
		}
	case Preview, Status:
		if _, err := policy.FrameID(r.RunID, fixtureFrame); err == nil && r.Version == "" {
			return nil
		}
	case Approve, Reject, Apply:
		if _, err := policy.FrameID(r.RunID, fixtureFrame); err == nil && len(r.Version) == 64 && strings.ToLower(r.Version) == r.Version {
			if _, err := hex.DecodeString(r.Version); err == nil {
				return nil
			}
		}
	}
	return errors.Join(ErrRequest, errors.New("use init without an ID; preview/status with -run-id; approve/reject/apply also need -expect-version"))
}

func prefix(backend string) (string, error) {
	switch backend {
	case "", "files":
		return "pa-demo-v1:", nil
	case "sqlite":
		return "pa-sqlite-demo-v1:", nil
	default:
		return "", errors.New("invalid state backend; use files or sqlite")
	}
}

// Execute is the headless action boundary. Select is stricter and should be
// used by interactive callers that bind a pair across several actions.
func Execute(ctx context.Context, loc Location, req Request) (Reply, error) {
	reply, _, err := execute(ctx, loc, "", req, false)
	return reply, err
}

func execute(ctx context.Context, loc Location, expectPair string, req Request, verifyOnly bool) (Reply, string, error) {
	if err := req.validate(loc); err != nil {
		return Reply{}, "", err
	}
	if err := ctx.Err(); err != nil {
		return Reply{}, "", err
	}
	// The workspace layer verifies disjointness before opening state.
	w, err := workspace.Open(loc.Dir, loc.StateDir)
	if err != nil {
		return Reply{}, "", err
	}
	defer w.Close()

	root, err := os.OpenRoot(loc.Dir)
	if err != nil {
		return Reply{}, "", err
	}
	defer root.Close()
	stateRoot, err := os.OpenRoot(loc.StateDir)
	if err != nil {
		return Reply{}, "", err
	}
	defer stateRoot.Close()

	markerPrefix, _ := prefix(loc.Backend)
	if req.Action == Init {
		if err := initializePair(root, stateRoot, markerPrefix); err != nil {
			return Reply{}, "", err
		}
	}
	identity, err := pairIdentity(root, stateRoot, markerPrefix)
	if err != nil {
		return Reply{}, "", err
	}
	if expectPair != "" && identity != expectPair {
		return Reply{}, "", errors.New("workspace pair changed since selection")
	}
	if loc.Backend == "sqlite" {
		w, err = workspace.OpenSQLite(loc.Dir, loc.StateDir, identity, req.Action == Init)
		if err != nil {
			return Reply{}, "", err
		}
		defer w.Close()
	}
	if verifyOnly {
		return Reply{}, identity, nil
	}
	if req.Action == Init {
		return Reply{State: "initialized"}, identity, nil
	}

	id, _ := policy.FrameID(req.RunID, fixtureFrame)
	reply := Reply{RunID: req.RunID, Frame: fixtureFrame, ID: id, Path: fixturePath}
	if req.Action != Status {
		err = runWorkspaceAction(ctx, req, w, &reply)
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return Reply{}, "", err
		}
	}
	recorded, statusErr := w.Status(req.RunID, fixtureFrame)
	reply.State = string(recorded)
	if req.Action == Status {
		if current, readErr := w.Read(fixturePath); readErr == nil {
			reply.CurrentVersion = policy.Digest(current)
		}
	}
	return reply, identity, errors.Join(err, statusErr)
}

// IsRefusal is used by the existing CLI's exit-status policy.
func IsRefusal(err error) bool {
	return errors.Is(err, ErrReviewVersion) || errors.Is(err, workspace.ErrStale) || errors.Is(err, journal.ErrConflict)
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

func runWorkspaceAction(ctx context.Context, args Request, w *workspace.Workspace, reply *Reply) error {
	replacement := fixtureAfter
	if args.UseTeam {
		report, err := team.Run(ctx, team.ReviewPermit())
		if err != nil {
			return err
		}
		if report.Draft == nil || report.Draft.Path != fixturePath {
			return errors.New("no authorized aggregate draft")
		}
		replacement = report.Draft.Replacement
		if args.Action == Preview {
			reply.Team = &report
		}
	}
	script, err := ScriptDemo(0, &replacement)
	if err != nil {
		return err
	}
	capture := new(capturedProposal)
	result, err := run.ExecuteProvider(ctx, args.RunID, script, capture, func(contract.Event) error { return nil })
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
	if args.Action == Apply {
		// Approval is recovered by exact binding; the expected digest is
		// not authorization. Apply re-checks live bytes and records stale.
		prepared, err := w.RestoreForApply(p.RunID, p.Frame, p.Path, p.Replacement, args.Version)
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
	if args.Action == "preview" {
		before, after := prepared.Before(), prepared.After()
		reply.Before, reply.After = &before, &after
		return nil
	}
	if prepared.Version() != args.Version {
		return ErrReviewVersion
	}
	return w.Decide(prepared, args.Action == Approve)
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

// ScriptDemo is the fixed provider shared by the CLI fixtures.
func ScriptDemo(seed uint64, replacement *string) (run.ScriptedProvider, error) {
	chunks := run.Demo(seed).Chunks
	var script run.ScriptedProvider
	rows := []map[string]any{{"type": "delta", "text": chunks[0]}}
	if replacement != nil {
		rows = append(rows, map[string]any{"type": "proposal", "path": "README.md", "replacement": *replacement})
	}
	for _, chunk := range chunks[1:] {
		rows = append(rows, map[string]any{"type": "delta", "text": chunk})
	}
	rows = append(rows, map[string]any{"type": "stop"})
	for i, row := range rows {
		row["seq"] = i + 1
		line, err := json.Marshal(row)
		if err != nil {
			return run.ScriptedProvider{}, err
		}
		// Split the first token and the terminating newline from the frame
		// body to exercise incremental input on the executable path.
		script.Fragments = append(script.Fragments, string(line[:1]), string(line[1:]), "\n")
	}
	return script, nil
}
