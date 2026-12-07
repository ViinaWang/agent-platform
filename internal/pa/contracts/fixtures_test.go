package contracts

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

func TestFixtureProjectsTypedResults(t *testing.T) {
	b, err := os.ReadFile("testdata/local.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Sessions SessionPage  `json:"sessions"`
		Turns    TurnPage     `json:"turns"`
		Search   SearchResult `json:"search"`
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Sessions.Sessions) != 1 || len(fixture.Turns.Turns) != 1 || len(fixture.Search.Hits) != 1 {
		t.Fatal("missing fixture projections")
	}
	s, tr, hit := fixture.Sessions.Sessions[0], fixture.Turns.Turns[0], fixture.Search.Hits[0]
	if s != fixture.Turns.Session || s.ID != tr.SessionID || s.Revision != tr.Revision || tr.OperationID == "" || hit.Line.Text != "Fixture note: 仓颉\r\n" {
		t.Fatal("fixture changed the committed turn or exact line")
	}
}
