package contract

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"
)

func event(seq uint64, kind Kind) Event {
	e := Event{Version: Version, RunID: "test", Seq: seq, Kind: kind}
	if kind == Delta || kind == Failed {
		e.Text = "example"
	}
	return e
}

func TestFixture(t *testing.T) {
	f, err := os.Open("testdata/completed.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var s Stream
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		var e Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		if err := s.Accept(e); err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(e)
		if err != nil || string(encoded) != line {
			t.Fatalf("encoding changed: %s (%v)", encoded, err)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if !s.Complete() {
		t.Fatal("fixture has no terminal event")
	}
}

func TestStreamRejectedEventsDoNotAdvance(t *testing.T) {
	testCases := map[string]Event{
		"gap":           event(3, Delta),
		"duplicate":     event(1, Delta),
		"restart":       event(2, Started),
		"unknown kind":  event(2, "unexpected"),
		"missing delta": {Version: Version, RunID: "test", Seq: 2, Kind: Delta},
		"unknown ver":   {Version: 2, RunID: "test", Seq: 2, Kind: Completed},
		"other run":     {Version: Version, RunID: "other", Seq: 2, Kind: Completed},
	}
	for name, bad := range testCases {
		t.Run(name, func(t *testing.T) {
			var s Stream
			if err := s.Accept(event(1, Delta)); err == nil {
				t.Fatal("delta before start was accepted")
			}
			if err := s.Accept(event(1, Started)); err != nil {
				t.Fatal(err)
			}
			if err := s.Accept(bad); err == nil {
				t.Fatal("invalid event was accepted")
			}
			if err := s.Accept(event(2, Completed)); err != nil || !s.Complete() {
				t.Fatalf("terminal after rejected event: %v", err)
			}
			if err := s.Accept(event(3, Delta)); err == nil {
				t.Fatal("post-terminal delta was accepted")
			}
		})
	}
}

func FuzzEventEnvelope(f *testing.F) {
	f.Add(`{"version":1,"run_id":"fuzz","seq":1,"kind":"run.started"}`)
	f.Add(`{"version":1,"run_id":"fuzz","seq":2,"kind":"run.delta","text":"x"}`)
	f.Add(`{"version":0}`)
	f.Fuzz(func(t *testing.T, input string) {
		var e Event
		if json.Unmarshal([]byte(input), &e) != nil || e.Validate() != nil {
			return
		}
		if e.Version != Version || e.RunID == "" || e.Seq == 0 {
			t.Fatalf("invalid envelope accepted: %+v", e)
		}
		var s Stream
		if err := s.Accept(e); err == nil && (e.Kind != Started || e.Seq != 1) {
			t.Fatalf("non-start accepted first: %+v", e)
		}
	})
}
