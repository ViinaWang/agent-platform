// Package contracts contains the small transport-neutral PA shapes shared by
// local consumers. Existing run event and approval protocols stay unchanged.
package contracts

import "context"

type SessionID string
type Revision uint64
type OperationID string

type Session struct {
	ID       SessionID `json:"id"`
	Revision Revision  `json:"revision"`
}

type TurnInput struct {
	OperationID      OperationID `json:"operation_id"`
	UserText         string      `json:"user_text"`
	AssistantText    string      `json:"assistant_text"`
	ReviewReceiptRef string      `json:"review_receipt_ref,omitempty"`
}

type Turn struct {
	SessionID        SessionID   `json:"session_id"`
	Revision         Revision    `json:"revision"`
	OperationID      OperationID `json:"operation_id"`
	UserText         string      `json:"user_text"`
	AssistantText    string      `json:"assistant_text"`
	ReviewReceiptRef string      `json:"review_receipt_ref,omitempty"`
}

type SessionPage struct {
	Sessions []Session `json:"sessions"`
	Next     SessionID `json:"next,omitempty"`
	More     bool      `json:"more"`
}

type TurnPage struct {
	Session Session `json:"session"`
	Turns []Turn   `json:"turns"`
	Next  Revision `json:"next,omitempty"`
	More  bool     `json:"more"`
}

// SessionSource projects committed local turns only. It confers no ability to
// run a provider or tool, and no approval authority.
type SessionSource interface {
	List(context.Context, SessionID, int) (SessionPage, error)
	Read(context.Context, SessionID, Revision, int) (TurnPage, error)
}

type ReadRequest struct {
	Path      string `json:"path"`
	StartLine int    `json:"start_line,omitempty"`
	MaxLines  int    `json:"max_lines,omitempty"`
	MaxBytes  int    `json:"max_bytes,omitempty"`
}

type Line struct {
	Number int    `json:"number"`
	Text   string `json:"text"` // Includes the original line ending, if any.
}

type ReadResult struct {
	Path      string `json:"path"`
	Digest    string `json:"digest"` // SHA-256 of the whole validated file.
	Lines     []Line `json:"lines"`
	NextLine  int    `json:"next_line,omitempty"`
	Truncated bool   `json:"truncated"`
}

type ListRequest struct {
	Path       string `json:"path"` // "." explicitly selects the opened root.
	MaxEntries int    `json:"max_entries,omitempty"`
}

type Entry struct {
	Path string `json:"path"`
	Kind string `json:"kind"` // "file" describes a candidate, not verified text.
}

type ListResult struct {
	Entries   []Entry `json:"entries"`
	Truncated bool    `json:"truncated"`
}

type SearchRequest struct {
	Path     string `json:"path"`
	Query    string `json:"query"` // Case-sensitive literal on one line.
	MaxHits  int    `json:"max_hits,omitempty"`
	MaxBytes int    `json:"max_bytes,omitempty"`
}

type Match struct {
	Path string `json:"path"`
	Line Line   `json:"line"`
}

type SearchResult struct {
	Hits      []Match `json:"hits"`
	Truncated bool    `json:"truncated"`
}

// WorkspaceReader has no write operation. The host must open the scope
// explicitly; a request cannot replace the workspace root.
type WorkspaceReader interface {
	Read(context.Context, ReadRequest) (ReadResult, error)
	List(context.Context, ListRequest) (ListResult, error)
	Search(context.Context, SearchRequest) (SearchResult, error)
}
