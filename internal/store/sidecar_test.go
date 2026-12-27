package store

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestSidecarPutLoadAndPrune(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "meta.json")
	s := NewSidecar(p)
	got, err := s.Load()
	if err != nil || len(got) != 0 {
		t.Fatalf("missing file: %v %v", got, err)
	}
	if err := s.Put("a", map[string]string{"k": "1"}, nil, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("b", []string{"x"}, nil, time.Time{}); err != nil {
		t.Fatal(err)
	}
	// "a" is no longer in the history and is older than the oldest run: dropped.
	keep := func(id string) bool { return id == "b" }
	if err := s.Put("c", 3, keep, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, err = s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["a"]; ok {
		t.Errorf("a was not pruned: %v", got)
	}
	var v []string
	if err := json.Unmarshal(got["b"].Value, &v); err != nil || v[0] != "x" {
		t.Errorf("b = %s, %v", got["b"].Value, err)
	}
	if string(got["c"].Value) != "3" {
		t.Errorf("c = %s", got["c"].Value)
	}
	// An entry newer than the oldest run survives a keep that rejects it:
	// another process may be saving that run right now.
	if err := s.Put("d", 4, func(string) bool { return false }, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Load()
	if len(got) != 3 {
		t.Errorf("want b, c and d kept, got %d entries", len(got))
	}
}

// Writers that do not share memory (separate Sidecar values, like two
// brench processes) keep every entry.
func TestSidecarConcurrentWritersKeepEveryEntry(t *testing.T) {
	p := filepath.Join(t.TempDir(), "meta.json")
	var wg sync.WaitGroup
	const writers, each = 2, 10
	for w := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := NewSidecar(p)
			for i := range each {
				if err := s.Put(fmt.Sprintf("w%d-%d", w, i), i, nil, time.Time{}); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	got, err := NewSidecar(p).Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != writers*each {
		t.Fatalf("got %d entries, want %d", len(got), writers*each)
	}
}
