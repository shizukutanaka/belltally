package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"belltally/internal/tally"
)

func testHandler(t *testing.T) http.Handler {
	t.Helper()
	return (&server{store: &tally.Store{Path: filepath.Join(t.TempDir(), "belltally.json")}}).routes()
}

func serveRequest(t *testing.T, h http.Handler, method, target, host, origin, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Host = host
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func requireStatus(t *testing.T, rr *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rr.Code != want {
		t.Fatalf("status = %d, want %d; body: %s", rr.Code, want, rr.Body.String())
	}
}

func TestStateIncludesCompanyMasterVersion(t *testing.T) {
	if tally.CompanyMasterVersion == "" {
		t.Fatal("company master version definition is empty")
	}
	rr := serveRequest(t, testHandler(t), http.MethodGet, "/api/state", "127.0.0.1:8781", "", "")
	requireStatus(t, rr, http.StatusOK)
	var v map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	got, ok := v["company_master_version"].(string)
	if !ok {
		t.Fatalf("state company_master_version = %#v, want a string", v["company_master_version"])
	}
	if got != tally.CompanyMasterVersion {
		t.Errorf("state company master version = %q, want master definition %q", got, tally.CompanyMasterVersion)
	}
}

func TestIndexDisplaysCompanyMasterVersionFromState(t *testing.T) {
	html := string(indexHTML)
	wantLine := `<p class="kbd-hint">企業番号名簿: <span id="company-master-version"></span>（最新の参加状況は財団の公式情報で確認してください）</p>`
	if !strings.Contains(html, wantLine) {
		t.Error("index.html does not have an API-filled company master version display near the tally table")
	}
	want := `$("company-master-version").textContent = state.company_master_version || "不明";`
	if !strings.Contains(html, want) {
		t.Error("index.html does not fill the displayed company master version from API state")
	}
}

func TestREADMEStatesCurrentCompanyMasterVersion(t *testing.T) {
	raw, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "企業番号名簿の版は **"+tally.CompanyMasterVersion+"**") {
		t.Error("README.md does not state the current company master version")
	}
}

func TestGuardAllowsLocalhostGET(t *testing.T) {
	rr := serveRequest(t, testHandler(t), http.MethodGet, "/api/state", "127.0.0.1:8781", "", "")
	requireStatus(t, rr, http.StatusOK)
}

func TestGuardRejectsForeignHost(t *testing.T) {
	rr := serveRequest(t, testHandler(t), http.MethodGet, "/api/state", "evil.example.com", "", "")
	requireStatus(t, rr, http.StatusForbidden)
}

func TestGuardRejectsForeignOrigin(t *testing.T) {
	body := `{"company":7,"points":1,"delta":1}`
	rr := serveRequest(t, testHandler(t), http.MethodPost, "/api/count", "127.0.0.1:8781", "http://evil.example.com", body)
	requireStatus(t, rr, http.StatusForbidden)
}

func TestGuardRejectsMalformedOrigin(t *testing.T) {
	body := `{"company":7,"points":1,"delta":1}`
	rr := serveRequest(t, testHandler(t), http.MethodPost, "/api/count", "127.0.0.1:8781", "http://[::1", body)
	requireStatus(t, rr, http.StatusForbidden)
}

func TestGuardAllowsMatchingOrigin(t *testing.T) {
	body := `{"company":7,"points":1,"delta":1}`
	rr := serveRequest(t, testHandler(t), http.MethodPost, "/api/count", "127.0.0.1:8781", "http://127.0.0.1:8781", body)
	requireStatus(t, rr, http.StatusOK)
}

func TestGuardAllowsMissingOrigin(t *testing.T) {
	body := `{"company":7,"points":1,"delta":1}`
	rr := serveRequest(t, testHandler(t), http.MethodPost, "/api/count", "127.0.0.1:8781", "", body)
	requireStatus(t, rr, http.StatusOK)
}

// TestBuildStateTotalsMatchSummarize pins the web UI state as a surface
// of Summarize: the header grand total, the per-company summary rows
// and the company buttons' counted piles must all agree with the
// summary of the same book. A merged number's button (20, 46) shows
// the surviving number's pile, because that is where its marks tally.
//
// The book goes through Store.Load first, as it does in every handler:
// buildState matches entries against each button's canonical number
// without folding the entry side, so it relies on Load's normalization
// to have canonicalised the entries (Summarize, by contrast, folds
// defensively). A hand-edited file naming the retired numbers 20 and
// 46 is exactly the input that must still render consistently.
func TestBuildStateTotalsMatchSummarize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "belltally.json")
	raw := `{"version":1,"book":{"entries":[
		{"company":20,"points_half":2,"count":3},
		{"company":21,"points_half":2,"count":4},
		{"company":21,"points_half":1,"count":5},
		{"company":46,"points_half":4,"count":2},
		{"company":4,"points_half":4,"count":1},
		{"company":2,"points_half":3,"count":7},
		{"company":7,"points_half":2,"count":0}
	]}}`
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := (&tally.Store{Path: path}).Load()
	if err != nil {
		t.Fatal(err)
	}
	s := b.Summarize()
	v := buildState(b)

	if v.Summary.TotalCount != s.TotalCount || v.Summary.TotalPoints != tally.FormatPoints(s.TotalPoints) {
		t.Errorf("state grand total = %d枚 %s点, want %d枚 %s点", v.Summary.TotalCount, v.Summary.TotalPoints, s.TotalCount, tally.FormatPoints(s.TotalPoints))
	}
	if len(v.Summary.Companies) != len(s.Companies) {
		t.Fatalf("state has %d summary companies, want %d", len(v.Summary.Companies), len(s.Companies))
	}
	for i, d := range s.Companies {
		sc := v.Summary.Companies[i]
		if sc.Company != d.Company || sc.TotalCount != d.TotalCount || sc.TotalPoints != tally.FormatPoints(d.TotalPoints) {
			t.Errorf("state summary company = %+v, want company %d count %d points %s", sc, d.Company, d.TotalCount, tally.FormatPoints(d.TotalPoints))
		}
		if len(sc.Rows) != len(d.Rows) {
			t.Fatalf("state summary company %d has %d rows, want %d", d.Company, len(sc.Rows), len(d.Rows))
		}
		for j, row := range d.Rows {
			sr := sc.Rows[j]
			if sr.Points != tally.FormatPoints(row.PointsHalf) || sr.Count != row.Count || sr.Subtotal != tally.FormatPoints(row.PointsHalf*row.Count) {
				t.Errorf("state summary row = %+v, want points %s count %d subtotal %s", sr, tally.FormatPoints(row.PointsHalf), row.Count, tally.FormatPoints(row.PointsHalf*row.Count))
			}
		}
	}

	viewCount := map[int]int{}
	for _, cv := range v.Companies {
		n := 0
		for _, p := range cv.Points {
			n += p.Count
		}
		viewCount[cv.Number] = n
	}
	byCompany := map[int]tally.Detail{}
	for _, d := range s.Companies {
		byCompany[d.Company] = d
	}
	for number, want := range map[int]int{21: byCompany[21].TotalCount, 20: byCompany[21].TotalCount, 4: byCompany[4].TotalCount, 46: byCompany[4].TotalCount} {
		if viewCount[number] != want {
			t.Errorf("company button %d shows %d枚, want %d枚", number, viewCount[number], want)
		}
	}
}

// TestStateSurfacesCorruptedDataFile pins the server side of the
// corrupted-file story: /api/state fails with 500 and the Load
// reason as the body, so the UI has something to show.
func TestStateSurfacesCorruptedDataFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "belltally.json")
	raw := `{"version":1,"book":{"entries":[{"company":999,"points_half":2,"count":3}]}}`
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	h := (&server{store: &tally.Store{Path: path}}).routes()
	rr := serveRequest(t, h, http.MethodGet, "/api/state", "127.0.0.1:8781", "", "")
	requireStatus(t, rr, http.StatusInternalServerError)
	body := rr.Body.String()
	if !strings.Contains(body, "data file is corrupted") || !strings.Contains(body, "entries[0] has company 999") {
		t.Errorf("/api/state body = %q, want the Load corruption reason", body)
	}
}

// TestIndexFetchHandlersSurfaceErrors pins the display side: every
// fetch handler in the page must surface both a network-level refusal
// and the server's reason text via showMsg instead of failing silently.
func TestIndexFetchHandlersSurfaceErrors(t *testing.T) {
	html := string(indexHTML)
	// Each fetch handler must surface a non-OK response as the
	// reason text, not swallow it.
	want := "if (!r.ok) { showMsg(await r.text()); return; }"
	if got := strings.Count(html, want); got != 3 {
		t.Errorf("index.html has %d occurrences of %q, want 3 (load, count, clear)", got, want)
	}

	handlerBodies := map[string]string{}
	for name, startMarker := range map[string]string{
		"load":  "async function load()",
		"count": "async function count(delta)",
		"clear": "$(\"clear\").addEventListener",
	} {
		start := strings.Index(html, startMarker)
		if start < 0 {
			t.Fatalf("index.html does not contain the %s fetch handler", name)
		}
		endMarker := "\n}\n"
		if name == "clear" {
			endMarker = "\n});"
		}
		end := strings.Index(html[start:], endMarker)
		if end < 0 {
			t.Fatalf("index.html does not terminate the %s fetch handler", name)
		}
		handlerBodies[name] = html[start : start+end]
	}

	for name, networkMessage := range map[string]string{
		"load":  "状態を読み込めませんでした（サーバに接続できません）",
		"count": "枚数を記録できませんでした（サーバに接続できません）",
		"clear": "消去できませんでした（サーバに接続できません）",
	} {
		body := handlerBodies[name]
		if !strings.Contains(body, want) {
			t.Errorf("%s handler does not check r.ok and show the reason text", name)
		}
		if !strings.Contains(body, "try {") || !strings.Contains(body, "} catch (e) {") {
			t.Errorf("%s handler does not catch a network-level fetch failure", name)
		}
		if !strings.Contains(body, "showMsg(\""+networkMessage+"\")") {
			t.Errorf("%s handler does not show its network failure reason %q", name, networkMessage)
		}
		catchAt := strings.Index(body, "} catch (e) {")
		okAt := strings.Index(body, want)
		if catchAt < 0 || okAt < 0 || catchAt > okAt {
			t.Errorf("%s handler does not catch fetch failures before checking r.ok", name)
		}
	}

	loadBody := handlerBodies["load"]
	if strings.Index(loadBody, "render()") < strings.Index(loadBody, want) {
		t.Error("load() calls render() before checking r.ok")
	}
}

func countTotal(t *testing.T, h http.Handler) int {
	t.Helper()
	rr := serveRequest(t, h, http.MethodGet, "/api/state", "127.0.0.1:8781", "", "")
	requireStatus(t, rr, http.StatusOK)
	var v stateView
	if err := json.Unmarshal(rr.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v.Summary.TotalCount
}

func TestCountRejectsSecondJSONValue(t *testing.T) {
	h := testHandler(t)
	seed := `{"company":5,"points":1,"delta":2}`
	rr := serveRequest(t, h, http.MethodPost, "/api/count", "127.0.0.1:8781", "", seed)
	requireStatus(t, rr, http.StatusOK)
	if got := countTotal(t, h); got != 2 {
		t.Fatalf("seeded total count = %d, want 2", got)
	}

	body := `{"company":5,"points":1,"delta":3} {"company":5,"points":1,"delta":100}`
	rr = serveRequest(t, h, http.MethodPost, "/api/count", "127.0.0.1:8781", "", body)
	requireStatus(t, rr, http.StatusBadRequest)
	if !strings.Contains(rr.Body.String(), "exactly one JSON value") {
		t.Errorf("body = %q, want the single-JSON rejection reason", rr.Body.String())
	}
	if got := countTotal(t, h); got != 2 {
		t.Errorf("total count after rejected request = %d, want unchanged 2", got)
	}
}

func TestCountRejectsTrailingGarbage(t *testing.T) {
	h := testHandler(t)
	body := `{"company":5,"points":1,"delta":3} GARBAGE`
	rr := serveRequest(t, h, http.MethodPost, "/api/count", "127.0.0.1:8781", "", body)
	requireStatus(t, rr, http.StatusBadRequest)
	if !strings.Contains(rr.Body.String(), "exactly one JSON value") {
		t.Errorf("body = %q, want the single-JSON rejection reason", rr.Body.String())
	}
	if got := countTotal(t, h); got != 0 {
		t.Errorf("total count after rejected request = %d, want unchanged 0", got)
	}
}

func TestCountAllowsTrailingWhitespace(t *testing.T) {
	h := testHandler(t)
	body := `{"company":5,"points":1,"delta":3}` + " \n\t"
	rr := serveRequest(t, h, http.MethodPost, "/api/count", "127.0.0.1:8781", "", body)
	requireStatus(t, rr, http.StatusOK)
	if got := countTotal(t, h); got != 3 {
		t.Errorf("total count after whitespace-terminated request = %d, want 3", got)
	}
}

func TestCountRejectsOversizedBodyHidingSecondJSONValue(t *testing.T) {
	h := testHandler(t)
	seedCount(t, h, 2)
	body := `{"company":5,"points":1,"delta":3}` + strings.Repeat(" ", 1<<20) + `{"company":5,"points":1,"delta":100}`
	rr := serveRequest(t, h, http.MethodPost, "/api/count", "127.0.0.1:8781", "", body)
	requireStatus(t, rr, http.StatusBadRequest)
	if !strings.Contains(rr.Body.String(), "too large") {
		t.Errorf("oversized /api/count rejection body = %q, want the size reason", rr.Body.String())
	}
	if got := countTotal(t, h); got != 2 {
		t.Errorf("total count after oversized request with a second JSON value = %d, want unchanged 2", got)
	}
}

func TestCountRejectsOversizedBodyHidingTrailingGarbage(t *testing.T) {
	h := testHandler(t)
	seedCount(t, h, 2)
	body := `{"company":5,"points":1,"delta":3}` + strings.Repeat(" ", 1<<20) + "garbage"
	rr := serveRequest(t, h, http.MethodPost, "/api/count", "127.0.0.1:8781", "", body)
	requireStatus(t, rr, http.StatusBadRequest)
	if !strings.Contains(rr.Body.String(), "too large") {
		t.Errorf("oversized /api/count rejection body = %q, want the size reason", rr.Body.String())
	}
	if got := countTotal(t, h); got != 2 {
		t.Errorf("total count after oversized request with trailing garbage = %d, want unchanged 2", got)
	}
}

func TestCountRejectsOversizedWhitespaceOnlyTail(t *testing.T) {
	h := testHandler(t)
	seedCount(t, h, 2)
	body := `{"company":5,"points":1,"delta":3}` + strings.Repeat(" ", 1<<20)
	rr := serveRequest(t, h, http.MethodPost, "/api/count", "127.0.0.1:8781", "", body)
	requireStatus(t, rr, http.StatusBadRequest)
	if !strings.Contains(rr.Body.String(), "too large") {
		t.Errorf("oversized /api/count rejection body = %q, want the size reason", rr.Body.String())
	}
	if got := countTotal(t, h); got != 2 {
		t.Errorf("total count after oversized whitespace-terminated request = %d, want unchanged 2", got)
	}
}

func TestStateRestoresBackupAndReturnsNotice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "belltally.json")
	st := &tally.Store{Path: path}
	var b tally.Book
	if err := b.Add(7, 1, 2); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(&b); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := (&server{store: st}).routes()
	rr := serveRequest(t, h, http.MethodGet, "/api/state", "127.0.0.1:8781", "", "")
	requireStatus(t, rr, http.StatusOK)
	var v stateView
	if err := json.Unmarshal(rr.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if v.Summary.TotalCount != 2 {
		t.Errorf("total count after recovery = %d, want 2", v.Summary.TotalCount)
	}
	if !strings.Contains(v.Notice, "自動控え") || !strings.Contains(v.Notice, "復旧しました") {
		t.Errorf("notice = %q, want a user-visible automatic backup recovery notice", v.Notice)
	}
}

func TestIndexDisplaysRecoveryNotice(t *testing.T) {
	html := string(indexHTML)
	if !strings.Contains(html, "if (state.notice)") || !strings.Contains(html, "showMsg(state.notice)") {
		t.Error("index.html does not display a recovery notice returned in state")
	}
}

func seedCount(t *testing.T, h http.Handler, delta int) {
	t.Helper()
	body := fmt.Sprintf(`{"company":5,"points":1,"delta":%d}`, delta)
	rr := serveRequest(t, h, http.MethodPost, "/api/count", "127.0.0.1:8781", "", body)
	requireStatus(t, rr, http.StatusOK)
}

func TestClearRejectsNonWhitespaceBody(t *testing.T) {
	for _, body := range []string{"garbage", `{"confirm":false}`} {
		t.Run(body, func(t *testing.T) {
			h := testHandler(t)
			seedCount(t, h, 2)
			if got := countTotal(t, h); got != 2 {
				t.Fatalf("seeded total count = %d, want 2", got)
			}

			rr := serveRequest(t, h, http.MethodPost, "/api/clear", "127.0.0.1:8781", "", body)
			requireStatus(t, rr, http.StatusBadRequest)
			if !strings.Contains(rr.Body.String(), "empty or whitespace only") {
				t.Errorf("/api/clear rejection body = %q, want the whitespace-only contract reason", rr.Body.String())
			}
			if got := countTotal(t, h); got != 2 {
				t.Errorf("total count after rejected clear = %d, want unchanged 2", got)
			}
		})
	}
}

func TestClearAllowsEmptyOrWhitespaceBody(t *testing.T) {
	for name, body := range map[string]string{
		"empty":      "",
		"whitespace": " \r\n\t",
	} {
		t.Run(name, func(t *testing.T) {
			h := testHandler(t)
			seedCount(t, h, 2)
			if got := countTotal(t, h); got != 2 {
				t.Fatalf("seeded total count = %d, want 2", got)
			}

			rr := serveRequest(t, h, http.MethodPost, "/api/clear", "127.0.0.1:8781", "", body)
			requireStatus(t, rr, http.StatusOK)
			if got := countTotal(t, h); got != 0 {
				t.Errorf("total count after clear = %d, want 0", got)
			}
		})
	}
}

var errTestBodyRead = errors.New("test body read error")

type errReadCloser struct{}

func (errReadCloser) Read([]byte) (int, error) {
	return 0, errTestBodyRead
}

func (errReadCloser) Close() error {
	return nil
}

func TestClearReadErrorDoesNotErase(t *testing.T) {
	h := testHandler(t)
	seedCount(t, h, 2)
	if got := countTotal(t, h); got != 2 {
		t.Fatalf("seeded total count = %d, want 2", got)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/clear", nil)
	req.Host = "127.0.0.1:8781"
	req.Body = errReadCloser{}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	requireStatus(t, rr, http.StatusBadRequest)
	if !strings.Contains(rr.Body.String(), "could not read request body") {
		t.Errorf("/api/clear read-error body = %q, want the read failure reason", rr.Body.String())
	}
	if got := countTotal(t, h); got != 2 {
		t.Errorf("total count after unreadable clear body = %d, want unchanged 2", got)
	}
}

func TestClearRejectsOversizedBody(t *testing.T) {
	h := testHandler(t)
	seedCount(t, h, 2)
	if got := countTotal(t, h); got != 2 {
		t.Fatalf("seeded total count = %d, want 2", got)
	}

	rr := serveRequest(t, h, http.MethodPost, "/api/clear", "127.0.0.1:8781", "", strings.Repeat(" ", (1<<20)+1))
	requireStatus(t, rr, http.StatusBadRequest)
	if !strings.Contains(rr.Body.String(), "too large") {
		t.Errorf("/api/clear oversized-body rejection = %q, want the size reason", rr.Body.String())
	}
	if got := countTotal(t, h); got != 2 {
		t.Errorf("total count after oversized clear body = %d, want unchanged 2", got)
	}
}
