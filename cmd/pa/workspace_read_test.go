package main

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestWorkspaceCommandValidatesExplicitScopeAndKeepsDiagnosticsPrivate(t *testing.T) {
	const private = "private-argument-value"
	tests := []struct {
		args []string
		code int
	}{
		{[]string{"workspace", "search", "-path=.", "-query=" + private}, 2},
		{[]string{"workspace", "search", "-root=.", "-path=.", "-query=" + private}, 3},
		{[]string{"workspace", "search", "-root=.", "-path=.", "-max-bytes=" + private}, 2},
		{[]string{"workspace", "list", "-query=" + private}, 2},
	}
	for _, tt := range tests {
		var stdout, stderr bytes.Buffer
		if got := command(context.Background(), tt.args, &stdout, &stderr); got != tt.code ||
			stdout.Len() != 0 || stderr.Len() == 0 || bytes.Contains(stderr.Bytes(), []byte(private)) {
			t.Fatalf("return %d want %d, stdout=%q stderr=%q", got, tt.code, stdout.String(), stderr.String())
		}
	}
}

func TestWorkspaceCommandRedactsCanceledAndUnknownErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code int
	}{
		{context.DeadlineExceeded, 130},
		{errors.New("private-error-details"), 1},
	} {
		var stderr bytes.Buffer
		if got := workspaceCommandError(context.Background(), tc.err, &stderr); got != tc.code ||
			stderr.Len() == 0 || bytes.Contains(stderr.Bytes(), []byte(tc.err.Error())) {
			t.Fatalf("return %d want %d, stderr=%q", got, tc.code, stderr.String())
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var stdout, stderr bytes.Buffer
	if got := command(ctx, []string{"workspace", "list", "-root=/unused", "-path=."}, &stdout, &stderr); got != 130 || stdout.Len() != 0 {
		t.Fatalf("canceled return %d, stdout=%q stderr=%q", got, stdout.String(), stderr.String())
	}
}
