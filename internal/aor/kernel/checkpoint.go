package kernel

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const checkpointVersion = 1

// maxCheckpointOperations is conservative: per record, at most one submit,
// two successful dispatches, one wake and one effective cancellation. Bulk
// cancellation and individual cancellation each consume the same allowance.
const maxCheckpointOperations = 5 * MaxTasks
const maxCheckpointBytes = 8 << 20

var (
	ErrCheckpointVersion = errors.New("unsupported AOR checkpoint version")
	ErrCheckpointCorrupt = errors.New("invalid or corrupt AOR checkpoint")
)

type operationKind string

const (
	opSubmit    operationKind = "submit"
	opStep      operationKind = "step"
	opWake      operationKind = "wake"
	opCancel    operationKind = "cancel"
	opCancelAll operationKind = "cancel-all"
)

type operation struct {
	Kind    operationKind `json:"kind"`
	ID      int           `json:"id,omitempty"`
	Program *Program      `json:"program,omitempty"`
}

type checkpointState struct {
	Capacity int         `json:"capacity"`
	Ops      []operation `json:"operations"`
}

type checkpointEnvelope struct {
	Version int             `json:"version"`
	Payload json.RawMessage `json:"payload"`
	SHA256  string          `json:"sha256"`
}

// Checkpoint serializes only successful, externally driven transitions in a
// bounded versioned journal. Call it at a step boundary from the kernel's
// owner. The checksum is an integrity check, not authentication.
func (k *Kernel) Checkpoint() ([]byte, error) {
	return encodeCheckpoint(checkpointState{Capacity: k.capacity, Ops: k.journal})
}

func encodeCheckpoint(s checkpointState) ([]byte, error) {
	payload, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return json.Marshal(checkpointEnvelope{
		Version: checkpointVersion,
		Payload: payload,
		SHA256:  payloadDigest(payload),
	})
}

func payloadDigest(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func decodeExact(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	var trailing json.RawMessage
	if err := d.Decode(&trailing); err != io.EOF {
		return ErrCheckpointCorrupt
	}
	return nil
}

// Restore rebuilds the ready queue, virtual timers, task hierarchy, and event
// sequence by replaying pure in-memory bookkeeping. It does not dispatch an
// external model or tool. A returned kernel has exactly the original next
// transition, not merely the same final task count.
func Restore(r io.Reader) (*Kernel, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxCheckpointBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read checkpoint: %w", err)
	}
	if len(data) > maxCheckpointBytes {
		return nil, fmt.Errorf("%w: size limit exceeded", ErrCheckpointCorrupt)
	}
	var header struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(data, &header); err != nil || header.Version == 0 {
		return nil, fmt.Errorf("%w: envelope requires a version", ErrCheckpointCorrupt)
	}
	if header.Version != checkpointVersion {
		return nil, fmt.Errorf("%w: %d", ErrCheckpointVersion, header.Version)
	}
	var env checkpointEnvelope
	if err := decodeExact(data, &env); err != nil {
		return nil, fmt.Errorf("%w: envelope: %v", ErrCheckpointCorrupt, err)
	}
	encodedEnvelope, err := json.Marshal(env)
	if err != nil || !bytes.Equal(encodedEnvelope, bytes.TrimSpace(data)) {
		return nil, fmt.Errorf("%w: noncanonical envelope", ErrCheckpointCorrupt)
	}
	if payloadDigest(env.Payload) != env.SHA256 {
		return nil, fmt.Errorf("%w: checksum mismatch", ErrCheckpointCorrupt)
	}
	var snapshot checkpointState
	if err := decodeExact(env.Payload, &snapshot); err != nil {
		return nil, fmt.Errorf("%w: payload: %v", ErrCheckpointCorrupt, err)
	}
	canonical, err := json.Marshal(snapshot)
	if err != nil || !bytes.Equal(canonical, env.Payload) || len(snapshot.Ops) > maxCheckpointOperations {
		return nil, fmt.Errorf("%w: noncanonical or oversized payload", ErrCheckpointCorrupt)
	}
	k, err := New(snapshot.Capacity)
	if err != nil {
		return nil, fmt.Errorf("%w: capacity", ErrCheckpointCorrupt)
	}
	for i, op := range snapshot.Ops {
		if !replay(k, op) {
			return nil, fmt.Errorf("%w: impossible operation %d", ErrCheckpointCorrupt, i+1)
		}
	}
	return k, nil
}

func replay(k *Kernel, op operation) bool {
	if (op.Kind == opSubmit) != (op.Program != nil) || (op.Kind == opCancel) != (op.ID != 0) {
		return false
	}
	switch op.Kind {
	case opSubmit:
		_, err := k.Submit(*op.Program)
		return err == nil
	case opStep:
		return k.Step()
	case opWake:
		return k.WakeNext()
	case opCancel:
		return k.Cancel(op.ID)
	case opCancelAll:
		if k.Active() == 0 {
			return false
		}
		k.CancelAll()
		return true
	default:
		return false
	}
}
