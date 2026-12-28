package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/store"
)

func call(t *testing.T, s *Server, method, path, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	var m map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	return w.Code, m
}

func storedRun(id, name string) models.FinalResult {
	return models.FinalResult{
		Test:       models.Test{ID: id, Status: "completed", CreatedAt: time.Now(), Config: models.TestConfig{Name: name, URL: "https://example.com/"}},
		Throughput: 42,
	}
}

// A deleted run is gone from the history at once, can be restored within the
// undo window (the same run, numbers and all), is listed by GET /api/trash
// (a reload still offers it) and cannot be restored twice.
func TestDeleteRunUndo(t *testing.T) {
	s := newTestServer()
	if err := s.store.Save(storedRun("r1", "checkout")); err != nil {
		t.Fatal(err)
	}
	code, m := call(t, s, http.MethodDelete, "/api/tests/r1", "")
	if code != http.StatusOK || m["undoSeconds"] != float64(60) {
		t.Fatalf("delete: %d %v", code, m)
	}
	if _, ok := s.store.Get("r1"); ok {
		t.Fatal("the run is still in the history after DELETE")
	}
	code, m = call(t, s, http.MethodGet, "/api/trash", "")
	items, _ := m["items"].([]any)
	if code != http.StatusOK || len(items) != 1 {
		t.Fatalf("trash: %d %v", code, m)
	}
	if it := items[0].(map[string]any); it["kind"] != "run" || it["id"] != "r1" || it["name"] != "checkout" {
		t.Errorf("trash item: %v", it)
	}
	code, m = call(t, s, http.MethodPost, "/api/trash/restore", `{"kind":"run","id":"r1"}`)
	if code != http.StatusOK || m["status"] != "restored" {
		t.Fatalf("restore: %d %v", code, m)
	}
	got, ok := s.store.Get("r1")
	if !ok || got.Throughput != 42 || got.Test.Config.Name != "checkout" {
		t.Fatalf("restored run: %v %+v", ok, got.Throughput)
	}
	if code, _ = call(t, s, http.MethodPost, "/api/trash/restore", `{"kind":"run","id":"r1"}`); code != http.StatusGone {
		t.Errorf("second restore: %d, want 410", code)
	}
	if code, _ = call(t, s, http.MethodPost, "/api/trash/restore", `{"kind":"nope","id":"r1"}`); code != http.StatusBadRequest {
		t.Errorf("bad kind: %d, want 400", code)
	}
}

// After the window the item is gone for good: 410 with a plain reason.
func TestDeleteUndoWindowExpires(t *testing.T) {
	s := newTestServer()
	now := time.Now()
	s.trash.now = func() time.Time { return now }
	_ = s.store.Save(storedRun("r2", ""))
	if code, _ := call(t, s, http.MethodDelete, "/api/tests/r2", ""); code != http.StatusOK {
		t.Fatal(code)
	}
	now = now.Add(undoWindow + time.Second)
	code, m := call(t, s, http.MethodPost, "/api/trash/restore", `{"kind":"run","id":"r2"}`)
	if code != http.StatusGone || m["error"] == nil {
		t.Fatalf("expired restore: %d %v", code, m)
	}
	if _, m = call(t, s, http.MethodGet, "/api/trash", ""); len(m["items"].([]any)) != 0 {
		t.Errorf("expired item still listed: %v", m)
	}
}

// A run deleted and restored is written back to the history file, so another
// reader of the file (brench history, a restarted serve) sees it again.
func TestDeleteRunUndoPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runs.json")
	fs, err := store.NewFileStore(path, 100)
	if err != nil {
		t.Fatal(err)
	}
	s := newTestServer()
	s.store = fs
	_ = fs.Save(storedRun("r3", "kept"))
	call(t, s, http.MethodDelete, "/api/tests/r3", "")
	if other, _ := store.NewFileStore(path, 100); other.Count() != 0 {
		t.Fatal("the delete did not reach the file")
	}
	if code, m := call(t, s, http.MethodPost, "/api/trash/restore", `{"kind":"run","id":"r3"}`); code != http.StatusOK {
		t.Fatalf("restore: %d %v", code, m)
	}
	other, _ := store.NewFileStore(path, 100)
	if _, ok := other.Get("r3"); !ok {
		t.Fatal("the restored run is not in the file")
	}
}

// Saved setups: delete, undo; a setup saved again under the same name in the
// meantime is not overwritten (409, and the trash keeps the old one).
func TestDeleteSetupUndo(t *testing.T) {
	s := newTestServer()
	save := `{"name":"smoke","config":{"url":"https://example.com/","method":"GET"}}`
	if code, m := call(t, s, http.MethodPost, "/api/profiles", save); code != http.StatusCreated {
		t.Fatalf("save: %d %v", code, m)
	}
	code, m := call(t, s, http.MethodDelete, "/api/profiles/smoke", "")
	if code != http.StatusOK || m["undoSeconds"] != float64(60) {
		t.Fatalf("delete: %d %v", code, m)
	}
	if code, _ = call(t, s, http.MethodGet, "/api/profiles/smoke", ""); code != http.StatusNotFound {
		t.Fatalf("setup still there: %d", code)
	}
	if code, m = call(t, s, http.MethodPost, "/api/trash/restore", `{"kind":"setup","id":"smoke"}`); code != http.StatusOK {
		t.Fatalf("restore: %d %v", code, m)
	}
	if code, m = call(t, s, http.MethodGet, "/api/profiles/smoke", ""); code != http.StatusOK || m["config"].(map[string]any)["url"] != "https://example.com/" {
		t.Fatalf("restored setup: %d %v", code, m)
	}

	call(t, s, http.MethodDelete, "/api/profiles/smoke", "")
	call(t, s, http.MethodPost, "/api/profiles", `{"name":"smoke","config":{"url":"https://example.org/","method":"GET"}}`)
	if code, m = call(t, s, http.MethodPost, "/api/trash/restore", `{"kind":"setup","id":"smoke"}`); code != http.StatusConflict {
		t.Fatalf("restore over a new setup: %d %v", code, m)
	}
	if _, m = call(t, s, http.MethodGet, "/api/profiles/smoke", ""); m["config"].(map[string]any)["url"] != "https://example.org/" {
		t.Errorf("the new setup was overwritten: %v", m)
	}
	if _, m = call(t, s, http.MethodGet, "/api/trash", ""); len(m["items"].([]any)) != 1 {
		t.Errorf("a refused restore must keep the item: %v", m)
	}
}

// The trash is bounded: the oldest items go first.
func TestTrashBounded(t *testing.T) {
	tr := newTrash()
	for i := range maxTrash + 5 {
		tr.put(trashItem{kind: trashSetup, id: string(rune('a'+i%26)) + string(rune('A'+i/26))})
	}
	if n := len(tr.list()); n != maxTrash {
		t.Fatalf("%d items, want %d", n, maxTrash)
	}
	if _, ok := tr.take(trashSetup, "aA"); ok {
		t.Error("the oldest item survived the bound")
	}
}

// A run in the history from an older brench (or another tool) may hold a URL
// with credentials: GET /api/trash names it as GET /api/tests lists it,
// redacted. A restore from another site's page is refused like every POST.
func TestTrashRedactsAndRefusesCrossOrigin(t *testing.T) {
	s := newTestServer()
	run := storedRun("r9", "")
	run.Test.Config.URL = "https://alice:pw-secret@api.example.com/x?token=t-secret&page=2"
	if err := s.store.Save(run); err != nil {
		t.Fatal(err)
	}
	if code, m := call(t, s, http.MethodDelete, "/api/tests/r9", ""); code != http.StatusOK {
		t.Fatalf("delete: %d %v", code, m)
	}
	_, m := call(t, s, http.MethodGet, "/api/trash", "")
	b, _ := json.Marshal(m)
	for _, secret := range []string{"pw-secret", "t-secret", "alice"} {
		if bytes.Contains(b, []byte(secret)) {
			t.Errorf("GET /api/trash shows %q: %s", secret, b)
		}
	}
	if !bytes.Contains(b, []byte("page=2")) {
		t.Errorf("trash name lost the URL: %s", b)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/trash/restore", bytes.NewBufferString(`{"kind":"run","id":"r9"}`))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Origin", "https://evil.example")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Errorf("cross-origin restore: %d, want 403", w.Code)
	}
	if _, ok := s.store.Get("r9"); ok {
		t.Error("cross-origin restore brought the run back")
	}
}
