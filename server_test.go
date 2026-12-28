package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func newTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer(store, fstest.MapFS{"index.html": {Data: []byte("<!DOCTYPE html>")}})
	s.now = func() time.Time { return time.Date(2026, 12, 20, 9, 0, 0, 0, time.Local) }
	return s, path
}

func call(t *testing.T, s *Server, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func mustOK(t *testing.T, code int, out map[string]any) {
	t.Helper()
	if code != http.StatusOK {
		t.Fatalf("status %d: %v", code, out)
	}
}

var rulesBody = map[string]any{
	"effectiveFrom": "2026-01-01", "note": "test", "base": map[string]string{"T1": "12,000"},
	"rates":       []map[string]string{{"type": "Installation", "pay": "400"}, {"type": "Repair", "pay": "250"}},
	"slabs":       []map[string]string{{"upTo": "5", "pay": "0"}, {"upTo": "15", "pay": "60"}, {"upTo": "30", "pay": "150"}},
	"beyondPerKm": "8", "partsPct": "5", "amcPct": "10", "callbackPenalty": "200", "callbackWindowDays": "7", "noShowPenalty": "300",
}

// The whole main job over HTTP, then a restart from the file on disk.
func TestEndToEndAndRestart(t *testing.T) {
	s, path := newTestServer(t)
	ok(t, s, "POST", "/api/technician", map[string]string{"name": "Asha Rao"})
	ok(t, s, "POST", "/api/rules", rulesBody)
	ok(t, s, "POST", "/api/job", map[string]any{"id": "J-1", "tech": "T1", "type": "Installation", "closed": "2026-11-03", "km": "14.5", "parts": "1,250"})
	ok(t, s, "POST", "/api/job", map[string]any{"id": "J-2", "tech": "T1", "type": "Repair", "closed": "2026-11-10", "km": "32", "amc": "3000"})
	ok(t, s, "POST", "/api/job", map[string]any{"id": "J-3", "tech": "T1", "type": "Repair", "closed": "2026-11-11", "noShow": true})
	ok(t, s, "POST", "/api/callback", map[string]any{"jobId": "J-1", "date": "2026-11-08"})
	code, out := call(t, s, "GET", "/api/slip?tech=T1&month=2026-11", nil)
	mustOK(t, code, out)
	if net := out["slip"].(map[string]any)["net"].(float64); net != 1273850 {
		t.Fatalf("net %v", net)
	}
	ok(t, s, "POST", "/api/issue", map[string]any{"tech": "T1", "month": "2026-11"})

	// A late job reports the slip it has made out of date.
	code, out = call(t, s, "POST", "/api/job", map[string]any{"id": "J-4", "tech": "T1", "type": "Repair", "closed": "2026-11-20"})
	mustOK(t, code, out)
	if ch := out["changed"].([]any); len(ch) != 1 || !strings.Contains(ch[0].(string), "slip #1") {
		t.Fatalf("changed %v", out["changed"])
	}

	// Restart: everything is still there and the slip still compares.
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s2 := NewServer(store, fstest.MapFS{})
	code, out = call(t, s2, "GET", "/api/slip?tech=T1&month=2026-11", nil)
	mustOK(t, code, out)
	if out["issued"] == nil || out["changed"] != true {
		t.Fatalf("after restart: %v", out)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("data file mode %v", info.Mode().Perm())
	}
}

func TestRuleChangeNeedsConfirmOverHTTP(t *testing.T) {
	s, _ := newTestServer(t)
	ok(t, s, "POST", "/api/technician", map[string]string{"name": "Asha Rao"})
	ok(t, s, "POST", "/api/rules", rulesBody)
	ok(t, s, "POST", "/api/job", map[string]any{"id": "J-1", "tech": "T1", "type": "Repair", "closed": "2026-11-03"})
	ok(t, s, "POST", "/api/issue", map[string]any{"tech": "T1", "month": "2026-11"})
	change := map[string]any{}
	for k, v := range rulesBody {
		change[k] = v
	}
	change["effectiveFrom"] = "2026-11-01"
	change["rates"] = []map[string]string{{"type": "Repair", "pay": "275"}}
	code, out := call(t, s, "POST", "/api/rules", change)
	if code != http.StatusConflict || len(out["changed"].([]any)) != 1 {
		t.Fatalf("status %d %v", code, out)
	}
	change["confirm"] = true
	ok(t, s, "POST", "/api/rules", change)
}

func TestBadInputIsRefusedLoudly(t *testing.T) {
	s, path := newTestServer(t)
	ok(t, s, "POST", "/api/technician", map[string]string{"name": "Asha Rao"})
	ok(t, s, "POST", "/api/rules", rulesBody)
	code, out := call(t, s, "POST", "/api/job", map[string]any{"id": "J-1", "tech": "T1", "type": "Repair", "closed": "2026-11-03", "parts": "1,5"})
	if code != http.StatusBadRequest || !strings.Contains(out["error"].(string), `"1,5"`) {
		t.Fatalf("status %d %v", code, out)
	}
	if code, _ := call(t, s, "POST", "/api/job", map[string]any{"id": "J-1", "tech": "T1", "type": "Repair", "closed": "2026-12-21"}); code != http.StatusBadRequest {
		t.Fatal("a job closed tomorrow was accepted")
	}
	if code, _ := call(t, s, "POST", "/api/job", map[string]any{"id": "J-1", "tech": "", "type": "Repair", "closed": "2026-11-03"}); code != http.StatusBadRequest {
		t.Fatal("a job with no technician (an empty select) was accepted")
	}
	if code, _ := call(t, s, "GET", "/api/slip?tech=T1&month=2026-13", nil); code != http.StatusBadRequest {
		t.Fatal("month 13 accepted")
	}
	before, _ := os.ReadFile(path)
	if code, _ := call(t, s, "POST", "/api/job", map[string]any{"id": "J-1", "tech": "T1", "type": "Repair", "closed": "2026-11-03", "km": "abc"}); code != http.StatusBadRequest {
		t.Fatal("km abc accepted")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("a refused write changed the file")
	}
}

func TestCrossSiteWritesRefused(t *testing.T) {
	s, _ := newTestServer(t)
	req := httptest.NewRequest("POST", "/api/technician", strings.NewReader(`{"name":"X"}`))
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("a text/plain write got %d", rec.Code)
	}
	req = httptest.NewRequest("POST", "/api/technician", strings.NewReader(`{"name":"X"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("a cross-site write got %d", rec.Code)
	}
}

// Trap 23: an empty or cut-off data file is refused, never opened as empty.
func TestDamagedFileRefused(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{"empty.json": "", "cut.json": `{"settings":{"firm":"x"},"entries":[{"seq":1,`,
		"null.json": "null", "bare.json": "{}", "other-tool.json": `{"jobs":[{"id":"J1"}]}`} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenStore(p); err == nil {
			t.Errorf("%s opened", name)
		}
		if got, _ := os.ReadFile(p); string(got) != content {
			t.Errorf("%s was changed", name)
		}
	}
}

func ok(t *testing.T, s *Server, method, path string, body any) map[string]any {
	t.Helper()
	code, out := call(t, s, method, path, body)
	mustOK(t, code, out)
	return out
}
