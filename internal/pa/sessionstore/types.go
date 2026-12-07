// Package sessionstore preserves explicitly committed local conversation turns.
// It does not start model work, replay tools, import history or manage secrets.
package sessionstore

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	MaxTextBytes = 32 << 10
	MaxTurns     = 4096
	MaxPage      = 32
)

var (
	ErrInvalid       = errors.New("invalid session operation")
	ErrNotFound      = errors.New("session or turn not found")
	ErrConflict      = errors.New("session revision or turn identity conflict")
	ErrLimit         = errors.New("session turn limit reached")
	ErrCorrupt       = errors.New("invalid conversation database; inspect offline")
	ErrUnavailable   = errors.New("private conversation store unavailable")
	ErrCommitUnknown = errors.New("commit not confirmed; inspect saved conversation before trying again")
)

type SessionID string
type Revision uint64
type OperationID string

type Session struct {
	ID       SessionID `json:"id"`
	Revision Revision  `json:"revision"`
}

type TurnInput struct {
	OperationID      OperationID `json:"operation_id"`
	UserText         string      `json:"user"`
	AssistantText    string      `json:"assistant"`
	ReviewReceiptRef string      `json:"review_receipt_ref,omitempty"`
}

type Turn struct {
	SessionID        SessionID   `json:"session_id"`
	Revision         Revision    `json:"revision"`
	OperationID      OperationID `json:"operation_id"`
	UserText         string      `json:"user"`
	AssistantText    string      `json:"assistant"`
	ReviewReceiptRef string      `json:"review_receipt_ref,omitempty"`
}

func (t Turn) input() TurnInput {
	return TurnInput{OperationID: t.OperationID, UserText: t.UserText, AssistantText: t.AssistantText, ReviewReceiptRef: t.ReviewReceiptRef}
}

type SessionPage struct {
	Sessions []Session `json:"sessions"`
	Next     SessionID `json:"next_cursor"`
	More     bool      `json:"more"`
}

type TurnPage struct {
	Session Session  `json:"session"`
	Turns   []Turn   `json:"turns"`
	Next    Revision `json:"next_cursor"`
	More    bool     `json:"more"`
}

// NewOperationID generates a non-secret host identity independent of input.
func NewOperationID() OperationID {
	var b [16]byte
	rand.Read(b[:])
	return OperationID(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b[:]))
}

func sessionID(n int64) SessionID { return SessionID(fmt.Sprintf("s%016x", n)) }

func parseID(id SessionID) (int64, bool) {
	if len(id) != 17 || id[0] != 's' {
		return 0, false
	}
	n, err := strconv.ParseUint(string(id[1:]), 16, 64)
	return int64(n), err == nil && n > 0 && n <= math.MaxInt64 && sessionID(int64(n)) == id
}

func validOperation(id OperationID) bool {
	return len(id) == 26 && !strings.ContainsFunc(string(id), func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= '2' && r <= '7')
	})
}

func validText(s string) bool {
	return len(s) <= MaxTextBytes && utf8.ValidString(s) &&
		!strings.ContainsRune(s, 0) && strings.TrimSpace(s) != ""
}

func validInput(in TurnInput) bool {
	if !validOperation(in.OperationID) || !validText(in.UserText) || !validText(in.AssistantText) {
		return false
	}
	if in.ReviewReceiptRef == "" {
		return true
	}
	ref := in.ReviewReceiptRef
	_, err := hex.DecodeString(ref)
	return err == nil && len(ref) == 64 && strings.ToLower(ref) == ref
}
