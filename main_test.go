package main

import (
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
