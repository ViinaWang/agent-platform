// Package policy binds a host decision to one immutable README replacement.
package policy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

const MaxBytes = 256 << 10

var ErrScope = errors.New("workspace action outside scope")

func Text(s string) bool {
	return len(s) <= MaxBytes && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

func Digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// FrameID is stable across restarts, independent of the proposed text. Reuse
// of a frame with different content cannot turn an earlier approval into one
// for a different edit.
func FrameID(run string, frame uint64) (string, error) {
	if run == "" || len(run) > 256 || !Text(run) || frame == 0 {
		return "", ErrScope
	}
	b, err := json.Marshal([]any{run, frame})
	if err != nil {
		return "", err
	}
	return Digest(string(b)), nil
}

func Binding(workspace, id, path, before, after string) string {
	b, _ := json.Marshal([]string{"replace-existing-readme:v1", workspace, id, path, before, after})
	return Digest(string(b))
}
