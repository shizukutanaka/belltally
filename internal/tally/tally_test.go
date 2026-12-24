package tally

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCanonicalMerges(t *testing.T) {
	cases := map[int]int{
		20: 21, // スリーエム ジャパン: 2019年から21番に統合
		46: 4,  // ニッスイ: 2018年から4番に統合
		21: 21,
		4:  4,
		7:  7,
		99: 99, // unknown numbers pass through untouched
	}
	for in, want := range cases {
		if got := Canonical(in); got != want {
			t.Errorf("Canonical(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestMasterHasMergedRows(t *testing.T) {
	c, ok := Lookup(20)
	if !ok || c.MergedInto != 21 {
		t.Errorf("Lookup(20) = %+v, %v; want MergedInto 21", c, ok)
	}
	c, ok = Lookup(46)
	if !ok || c.MergedInto != 4 {
		t.Errorf("Lookup(46) = %+v, %v; want MergedInto 4", c, ok)
	}
	if Name(4) != "ニッスイ" || Name(21) != "スリーエム ジャパン" {
		t.Errorf("unexpected names: 4=%q 21=%q", Name(4), Name(21))
	}
}

func TestAddFoldsMergedNumbers(t *testing.T) {
	var b Book
	if err := b.Add(20, 1, 3); err != nil {
		t.Fatal(err)
	}
	if err := b.Add(21, 1, 2); err != nil {
		t.Fatal(err)
	}
	if err := b.Add(46, 2, 1); err != nil {
		t.Fatal(err)
	}
	if got := b.CountOf(21, 1); got != 5 {
		t.Errorf("CountOf(21, 1) = %d, want 5 (20 folded into 21)", got)
	}
	if got := b.CountOf(20, 1); got != 5 {
		t.Errorf("CountOf(20, 1) = %d, want 5 (lookup also folds)", got)
	}
	if got := b.CountOf(4, 2); got != 1 {
		t.Errorf("CountOf(4, 2) = %d, want 1 (46 folded into 4)", got)
	}
	s := b.Summarize()
	if len(s.Companies) != 2 {
		t.Fatalf("Summarize companies = %d, want 2 (no separate 20/46 rows)", len(s.Companies))
	}
}

func TestHalfPointSumsAreExact(t *testing.T) {
	var b Book
	// 0.5-point marks are where float arithmetic would drift; the
	// tally must stay exact.
	for i := 0; i < 7; i++ {
		if err := b.Add(7, 0.5, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.Add(7, 1.5, 3); err != nil {
		t.Fatal(err)
	}
	if err := b.Add(7, 2.5, 2); err != nil {
		t.Fatal(err)
	}
	s := b.Summarize()
	// 7*0.5 + 3*1.5 + 2*2.5 = 3.5 + 4.5 + 5 = 13 points = 26 half.
	if s.TotalPoints != 26 {
		t.Errorf("TotalPoints = %d half, want 26", s.TotalPoints)
	}
	if got := FormatPoints(s.TotalPoints); got != "13" {
		t.Errorf("FormatPoints(total) = %q, want %q", got, "13")
	}
	if s.TotalCount != 12 {
		t.Errorf("TotalCount = %d, want 12", s.TotalCount)
	}
}

func TestFormatPoints(t *testing.T) {
	cases := map[int]string{0: "0", 1: "0.5", 2: "1", 3: "1.5", 10: "5", 25: "12.5", 100: "50"}
	for half, want := range cases {
		if got := FormatPoints(half); got != want {
			t.Errorf("FormatPoints(%d) = %q, want %q", half, got, want)
		}
	}
}

func TestParsePointsRejectsNonHalfSteps(t *testing.T) {
	for _, bad := range []float64{0, -1, 0.3, 1.25} {
		if _, err := ParsePoints(bad); err == nil {
			t.Errorf("ParsePoints(%v) succeeded, want error", bad)
		}
	}
	for _, good := range []float64{0.5, 1, 2.5, 50} {
		if _, err := ParsePoints(good); err != nil {
			t.Errorf("ParsePoints(%v) error: %v", good, err)
		}
	}
}

func TestCountNeverGoesNegative(t *testing.T) {
	var b Book
	if err := b.Add(9, 1, -1); err == nil {
		t.Error("Add(-1) on empty pile succeeded, want error")
	}
	if err := b.Add(9, 1, 2); err != nil {
		t.Fatal(err)
	}
	if err := b.Add(9, 1, -3); err == nil {
		t.Error("Add(-3) below zero succeeded, want error")
	}
	if err := b.Add(9, 1, -2); err != nil {
		t.Fatal(err)
	}
	if got := b.CountOf(9, 1); got != 0 {
		t.Errorf("CountOf after draining = %d, want 0", got)
	}
	if s := b.Summarize(); s.TotalCount != 0 || len(s.Companies) != 0 {
		t.Errorf("drained book summarized to %+v, want empty", s)
	}
}

func TestAddRejectsPointsOverCap(t *testing.T) {
	var b Book
	if err := b.Add(7, 1, 2); err != nil {
		t.Fatal(err)
	}
	before := append([]Entry(nil), b.Entries...)
	err := b.Add(7, 500000.5, 1)
	if err == nil {
		t.Fatal("Add with points over cap succeeded, want error")
	}
	if !strings.Contains(err.Error(), "500,000点") {
		t.Errorf("Add error = %q, want point cap in message", err)
	}
	if !reflect.DeepEqual(b.Entries, before) {
		t.Errorf("entries changed to %+v, want unchanged %+v", b.Entries, before)
	}
}

func TestAddAcceptsPointCapBoundary(t *testing.T) {
	var b Book
	if err := b.Add(7, 500000, 1); err != nil {
		t.Fatal(err)
	}
	if got := b.CountOf(7, 500000); got != 1 {
		t.Errorf("CountOf(7, 500000) = %d, want 1", got)
	}
	if len(b.Entries) != 1 || b.Entries[0].PointsHalf != maxPointsHalf {
		t.Errorf("entries = %+v, want one pile at points_half %d", b.Entries, maxPointsHalf)
	}
}

func TestStoreRoundTripAtPointCap(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	var b Book
	if err := b.Add(7, 500000, 3); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(&b); err != nil {
		t.Fatal(err)
	}
	back, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := back.CountOf(7, 500000); got != 3 {
		t.Errorf("after round trip CountOf(7, 500000) = %d, want 3", got)
	}
}

func TestAddRejectsCountOverCap(t *testing.T) {
	t.Run("new pile", func(t *testing.T) {
		var b Book
		err := b.Add(7, 1, maxCount+1)
		if err == nil {
			t.Fatal("Add with count over cap succeeded, want error")
		}
		if !strings.Contains(err.Error(), "1,000,000,000枚") {
			t.Errorf("Add error = %q, want count cap in message", err)
		}
		if len(b.Entries) != 0 {
			t.Errorf("entries = %+v, want unchanged empty book", b.Entries)
		}
	})
	t.Run("existing pile", func(t *testing.T) {
		b := Book{Entries: []Entry{{Company: 7, PointsHalf: 2, Count: maxCount}}}
		before := append([]Entry(nil), b.Entries...)
		err := b.Add(7, 1, 1)
		if err == nil {
			t.Fatal("Add over count cap on existing pile succeeded, want error")
		}
		if !strings.Contains(err.Error(), "1,000,000,000枚") {
			t.Errorf("Add error = %q, want count cap in message", err)
		}
		if !reflect.DeepEqual(b.Entries, before) {
			t.Errorf("entries changed to %+v, want unchanged %+v", b.Entries, before)
		}
	})
}

func TestSummarizeSortsAndTotals(t *testing.T) {
	var b Book
	_ = b.Add(35, 5, 2)
	_ = b.Add(7, 1, 10)
	_ = b.Add(35, 1, 1)
	_ = b.Add(35, 5, 1)
	s := b.Summarize()
	if len(s.Companies) != 2 || s.Companies[0].Company != 7 || s.Companies[1].Company != 35 {
		t.Fatalf("companies not sorted by number: %+v", s.Companies)
	}
	d := s.Companies[1]
	if len(d.Rows) != 2 || d.Rows[0].PointsHalf != 2 || d.Rows[1].PointsHalf != 10 {
		t.Errorf("rows not sorted by points: %+v", d.Rows)
	}
	if d.TotalCount != 4 || d.TotalPoints != 2*1+10*3 {
		t.Errorf("company totals = %d枚 %d half, want 4枚 %d half", d.TotalCount, d.TotalPoints, 2+30)
	}
	if s.TotalCount != 14 {
		t.Errorf("grand TotalCount = %d, want 14", s.TotalCount)
	}
}

func TestExportCSVFormat(t *testing.T) {
	var b Book
	_ = b.Add(20, 1, 2) // folds to 21
	_ = b.Add(4, 0.5, 4)
	_ = b.Add(4, 1, 1)
	out := string(ExportCSV(&b))
	if !strings.HasPrefix(out, "\ufeff") {
		t.Error("CSV lacks UTF-8 BOM")
	}
	lines := strings.Split(strings.TrimRight(strings.TrimPrefix(out, "\ufeff"), "\r\n"), "\n")
	trim := func(s string) string { return strings.TrimRight(s, "\r") }
	if got := trim(lines[0]); got != "企業番号,会社名,点数,枚数,点数小計" {
		t.Errorf("header = %q", got)
	}
	joined := strings.Join(lines, "\n")
	for _, want := range []string{
		"4,ニッスイ,0.5,4,2",      // detail: 4 x 0.5 = 2
		"4,ニッスイ,1,1,1",        // detail
		"21,スリーエム ジャパン,1,2,2", // 20 folded into 21 in the detail too
		"会社別合計",
		"4,ニッスイ,5,3",        // company total: 5枚, 3点
		"21,スリーエム ジャパン,2,2", // company total
		",総合計,7,5",          // grand total: 7枚, 5点
	} {
		found := false
		for _, ln := range lines {
			if trim(ln) == want {
				found = true
			}
		}
		if !found {
			t.Errorf("CSV missing line %q\n---\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "46,") || strings.Contains(joined, "\n20,") {
		t.Errorf("CSV contains unmerged 20/46 rows:\n%s", joined)
	}
}

func TestStoreRoundTrip(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	b, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Add(46, 3, 5); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(b); err != nil {
		t.Fatal(err)
	}
	back, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := back.CountOf(4, 3); got != 5 {
		t.Errorf("after round trip CountOf(4, 3) = %d, want 5", got)
	}
}

func TestStoreLoadRejectsTooManyEntries(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	entries := make([]Entry, 100001)
	for i := range entries {
		entries[i] = Entry{Company: 7, PointsHalf: 2}
	}
	writeStoreEntries(t, st.Path, entries)

	_, err := st.Load()
	if err == nil {
		t.Fatal("Load accepted 100,001 entries, want corrupted data error")
	}
	if !strings.Contains(err.Error(), "data file is corrupted") || !strings.Contains(err.Error(), "entry count 100001 exceeds limit 100000") {
		t.Errorf("Load error = %q, want corruption reason for entry count limit", err)
	}
}

func writePaddedEmptyBookFile(t *testing.T, path string, size int) {
	t.Helper()
	prefix := `{"version":1,"book":{"entries":[]}}`
	if size < len(prefix) {
		t.Fatalf("padded file size %d is smaller than the JSON prefix %d", size, len(prefix))
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(prefix); err != nil {
		t.Fatal(err)
	}
	padding := strings.Repeat(" ", 64*1024)
	for remaining := size - len(prefix); remaining > 0; {
		n := len(padding)
		if remaining < n {
			n = remaining
		}
		if _, err := f.WriteString(padding[:n]); err != nil {
			t.Fatal(err)
		}
		remaining -= n
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func whileFileGrows(t *testing.T, path string, growth int, run func()) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	padding := strings.Repeat(" ", growth)
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		time.Sleep(100 * time.Microsecond)
		if _, err := f.WriteString(padding); err != nil {
			done <- err
			return
		}
		done <- f.Close()
	}()
	<-started
	run()
	if err := <-done; err != nil {
		t.Fatalf("growth writer failed: %v", err)
	}
}

func TestStoreLoadRejectsFileThatGrowsPastSizeLimit(t *testing.T) {
	// The append and the read are deliberately concurrent, so a single
	// attempt can either win the race (the stat already sees the grown
	// file) or miss it (the read finishes before the writer runs). Retry
	// until the read-side check is the one that rejects the file; accepting
	// a statically oversized answer here would not pin the post-stat path.
	for attempt := 0; attempt < 5; attempt++ {
		st := &Store{Path: filepath.Join(t.TempDir(), "belltally.json")}
		initial := maxFileSizeBytes - 256*1024
		growth := 1024 * 1024
		writePaddedEmptyBookFile(t, st.Path, initial)

		var loadErr error
		whileFileGrows(t, st.Path, growth, func() {
			_, loadErr = st.Load()
		})
		if loadErr != nil && strings.Contains(loadErr.Error(), "file grew beyond size limit") && strings.Contains(loadErr.Error(), "while reading") {
			if !strings.Contains(loadErr.Error(), "data file is corrupted") {
				t.Fatalf("growth rejection = %q, want data file corruption reason", loadErr)
			}
			return
		}
		if loadErr != nil && !strings.Contains(loadErr.Error(), "exceeds limit") {
			t.Fatalf("Load failed for a reason other than the file size limit: %v", loadErr)
		}
	}
	t.Fatal("could not exercise a file growing past 32MiB after the initial size check")
}

func TestStoreRecoverySkipsBackupThatGrowsPastSizeLimit(t *testing.T) {
	// As above, the writer can occasionally miss the read entirely. The
	// externally visible symmetry being pinned is that the oversized newest
	// backup is not restored; the older valid backup is used instead.
	for attempt := 0; attempt < 5; attempt++ {
		dir := t.TempDir()
		st := &Store{Path: filepath.Join(dir, "belltally.json")}
		if err := os.WriteFile(st.Path, []byte("not json"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(st.backupDir(), 0o755); err != nil {
			t.Fatal(err)
		}
		olderPath := filepath.Join(st.backupDir(), "belltally-000001.json")
		older := `{"version":1,"book":{"entries":[{"company":7,"points_half":2,"count":1}]}}`
		if err := os.WriteFile(olderPath, []byte(older), 0o644); err != nil {
			t.Fatal(err)
		}
		newerPath := filepath.Join(st.backupDir(), "belltally-000002.json")
		initial := maxFileSizeBytes - 256*1024
		growth := 1024 * 1024
		writePaddedEmptyBookFile(t, newerPath, initial)

		var back *Book
		var rec *Recovery
		var loadErr error
		whileFileGrows(t, newerPath, growth, func() {
			back, rec, loadErr = st.LoadWithRecovery()
		})
		if loadErr != nil {
			t.Fatalf("LoadWithRecovery with a valid older backup: %v", loadErr)
		}
		if rec != nil && rec.BackupPath == olderPath && back.CountOf(7, 1) == 1 {
			return
		}
	}
	t.Fatal("oversized newer backup was restored, or the growth writer missed every read")
}

func TestStoreLoadRejectsOversizedFile(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	prefix := `{"version":1,"book":{"entries":[]}}`
	size := 32*1024*1024 + 1
	f, err := os.Create(st.Path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(prefix); err != nil {
		t.Fatal(err)
	}
	padding := strings.Repeat(" ", 1024*1024)
	remaining := size - len(prefix)
	for remaining > 0 {
		n := len(padding)
		if remaining < n {
			n = remaining
		}
		if _, err := f.WriteString(padding[:n]); err != nil {
			t.Fatal(err)
		}
		remaining -= n
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	_, err = st.Load()
	if err == nil {
		t.Fatal("Load accepted a file over 32MiB, want corrupted data error")
	}
	want := fmt.Sprintf("file size %d exceeds limit %d", size, 32*1024*1024)
	if !strings.Contains(err.Error(), "data file is corrupted") || !strings.Contains(err.Error(), want) {
		t.Errorf("Load error = %q, want corruption reason containing %q", err, want)
	}
}

func TestStoreLoadRejectsInvalidEntries(t *testing.T) {
	cases := []struct {
		name string
		json string
	}{
		{"negative count", `{"version":1,"book":{"entries":[{"company":7,"points_half":2,"count":-5}]}}`},
		{"zero points half", `{"version":1,"book":{"entries":[{"company":7,"points_half":0,"count":1}]}}`},
		{"negative points half", `{"version":1,"book":{"entries":[{"company":7,"points_half":-2,"count":1}]}}`},
		{"company too small", `{"version":1,"book":{"entries":[{"company":0,"points_half":2,"count":1}]}}`},
		{"company too large", `{"version":1,"book":{"entries":[{"company":250,"points_half":2,"count":1}]}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &Store{Path: t.TempDir() + "/belltally.json"}
			if err := os.WriteFile(st.Path, []byte(tc.json), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := st.Load()
			if err == nil {
				t.Fatal("Load succeeded, want corrupted data error")
			}
			if !strings.Contains(err.Error(), "data file is corrupted") {
				t.Errorf("Load error = %q, want data file corruption error", err)
			}
		})
	}
}

func TestStoreLoadAcceptsValidEntries(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	raw := `{"version":1,"book":{"entries":[{"company":7,"points_half":1,"count":2},{"company":99,"points_half":198,"count":1}]}}`
	if err := os.WriteFile(st.Path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := b.CountOf(7, 0.5); got != 2 {
		t.Errorf("CountOf(7, 0.5) = %d, want 2", got)
	}
	if got := b.CountOf(99, 99); got != 1 {
		t.Errorf("CountOf(99, 99) = %d, want 1", got)
	}
}

func TestStoreLoadAcceptsBOMPrefixedFile(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	raw := "\ufeff{\"version\":1,\"book\":{\"entries\":[{\"company\":7,\"points_half\":1,\"count\":2}]}}"
	if err := os.WriteFile(st.Path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := b.CountOf(7, 0.5); got != 2 {
		t.Errorf("CountOf(7, 0.5) = %d, want 2", got)
	}
}

func TestStoreLoadTreatsBOMOnlyFileAsEmpty(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	if err := os.WriteFile(st.Path, []byte("\ufeff"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Entries) != 0 {
		t.Errorf("BOM-only file loaded %d entries, want 0 (same as an empty file)", len(b.Entries))
	}
}

func TestStoreLoadRejectsBOMPrefixedCorruptFile(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	raw := "\ufeff{\"version\":1,\"book\":{\"entries\":[{\"company\":7,\"points_half\":2,\"count\":-5}]}}"
	if err := os.WriteFile(st.Path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := st.Load()
	if err == nil {
		t.Fatal("Load accepted a BOM-prefixed file with a negative count, want corrupted data error")
	}
	if !strings.Contains(err.Error(), "data file is corrupted") {
		t.Errorf("Load error = %q, want data file corruption error", err)
	}
}

func TestStoreLoadMergesDuplicateEntries(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	raw := `{"version":1,"book":{"entries":[
		{"company":7,"points_half":2,"count":3},
		{"company":9,"points_half":1,"count":1},
		{"company":7,"points_half":2,"count":4}
	]}}`
	if err := os.WriteFile(st.Path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := b.CountOf(7, 1); got != 7 {
		t.Errorf("CountOf(7, 1) = %d, want 7 (3+4 merged)", got)
	}
	if len(b.Entries) != 2 {
		t.Errorf("entries = %+v, want 2 entries after merge", b.Entries)
	}
	if s := b.Summarize(); s.TotalCount != 8 {
		t.Errorf("TotalCount = %d, want 8 (7+1)", s.TotalCount)
	}
	// Order: key's first occurrence is preserved.
	if b.Entries[0].Company != 7 || b.Entries[1].Company != 9 {
		t.Errorf("first-occurrence order not preserved: %+v", b.Entries)
	}
}

func TestStoreLoadRejectsMergingOverflow(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	raw := `{"version":1,"book":{"entries":[
		{"company":7,"points_half":2,"count":9223372036854775807},
		{"company":7,"points_half":2,"count":9223372036854775807}
	]}}`
	if err := os.WriteFile(st.Path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	// Each count alone passes validation, but the merged sum would
	// wrap to a negative count. Load must reject the file up front
	// instead of tallying a negative total and persisting a wrapped
	// value that the next Load would refuse as corrupted.
	if _, err := st.Load(); err == nil {
		t.Fatal("Load accepted entries whose merged count overflows")
	}
}

func TestStoreLoadCanonicalizesMergedCompanies(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	raw := `{"version":1,"book":{"entries":[{"company":20,"points_half":2,"count":7}]}}`
	if err := os.WriteFile(st.Path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := b.CountOf(21, 1); got != 7 {
		t.Errorf("CountOf(21, 1) = %d, want 7 (20 canonicalised to 21)", got)
	}
	if got := b.CountOf(20, 1); got != 7 {
		t.Errorf("CountOf(20, 1) = %d, want 7", got)
	}
	if len(b.Entries) != 1 || b.Entries[0].Company != 21 {
		t.Errorf("entries = %+v, want single entry under company 21", b.Entries)
	}
}

func TestStoreLoadMergesAcrossCanonicalisation(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	raw := `{"version":1,"book":{"entries":[
		{"company":20,"points_half":2,"count":2},
		{"company":21,"points_half":2,"count":3},
		{"company":46,"points_half":1,"count":1},
		{"company":4,"points_half":1,"count":5}
	]}}`
	if err := os.WriteFile(st.Path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := b.CountOf(21, 1); got != 5 {
		t.Errorf("CountOf(21, 1) = %d, want 5 (20+21 same key)", got)
	}
	if got := b.CountOf(4, 0.5); got != 6 {
		t.Errorf("CountOf(4, 0.5) = %d, want 6 (46+4 same key)", got)
	}
	if len(b.Entries) != 2 {
		t.Errorf("entries = %+v, want 2 entries after merging", b.Entries)
	}
	for _, e := range b.Entries {
		if e.Company != Canonical(e.Company) {
			t.Errorf("entry %+v not stored canonical", e)
		}
	}
}

func TestStoreLoadNegativeDeltaUsesMergedTotal(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	raw := `{"version":1,"book":{"entries":[
		{"company":7,"points_half":2,"count":3},
		{"company":7,"points_half":2,"count":4}
	]}}`
	if err := os.WriteFile(st.Path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	// 7 marks in total across the merged pile, so removing 5 must succeed.
	if err := b.Add(7, 1, -5); err != nil {
		t.Errorf("Add(-5) on merged 3+4 pile failed: %v", err)
	}
	if got := b.CountOf(7, 1); got != 2 {
		t.Errorf("CountOf(7, 1) after -5 = %d, want 2", got)
	}
}

func TestStoreLoadSingleEntryUnchanged(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	raw := `{"version":1,"book":{"entries":[{"company":7,"points_half":2,"count":5}]}}`
	if err := os.WriteFile(st.Path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Entries) != 1 {
		t.Fatalf("entries = %+v, want 1 entry", b.Entries)
	}
	e := b.Entries[0]
	if e.Company != 7 || e.PointsHalf != 2 || e.Count != 5 {
		t.Errorf("entry = %+v, want company 7, points_half 2, count 5 unchanged", e)
	}
}

func TestStoreLoadRejectsOverflowingValues(t *testing.T) {
	cases := []struct {
		name string
		json string
	}{
		{"max int points_half", `{"version":1,"book":{"entries":[{"company":7,"points_half":9223372036854775807,"count":1}]}}`},
		{"max int count", `{"version":1,"book":{"entries":[{"company":7,"points_half":2,"count":9223372036854775807}]}}`},
		{"both max int", `{"version":1,"book":{"entries":[{"company":7,"points_half":9223372036854775807,"count":9223372036854775807}]}}`},
		{"points_half just over cap", `{"version":1,"book":{"entries":[{"company":7,"points_half":1000001,"count":1}]}}`},
		{"count just over cap", `{"version":1,"book":{"entries":[{"company":7,"points_half":2,"count":1000000001}]}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &Store{Path: t.TempDir() + "/belltally.json"}
			if err := os.WriteFile(st.Path, []byte(tc.json), 0o644); err != nil {
				t.Fatal(err)
			}
			// PointsHalf*Count this large would overflow int64 in
			// Summarize/ExportCSV/main, so Load must refuse the file.
			_, err := st.Load()
			if err == nil {
				t.Fatal("Load succeeded, want corrupted data error")
			}
			if !strings.Contains(err.Error(), "data file is corrupted") {
				t.Errorf("Load error = %q, want data file corruption error", err)
			}
		})
	}
}

func TestStoreLoadAcceptsLargeValidEntries(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	// At the caps: 1,000,000 half-points x 1,000,000,000 marks is far
	// beyond any real collection but must still load and tally exactly:
	// the product 1e15 fits comfortably in int64.
	raw := `{"version":1,"book":{"entries":[{"company":7,"points_half":1000000,"count":1000000000},{"company":9,"points_half":2,"count":5}]}}`
	if err := os.WriteFile(st.Path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	s := b.Summarize()
	want := 1000000*1000000000 + 2*5
	if s.TotalPoints != want {
		t.Errorf("TotalPoints = %d, want %d", s.TotalPoints, want)
	}
	if s.TotalCount != 1000000005 {
		t.Errorf("TotalCount = %d, want 1000000005", s.TotalCount)
	}
}

func writeStoreEntries(t *testing.T, path string, entries []Entry) {
	t.Helper()
	raw, err := json.Marshal(fileFormat{Version: currentFileVersion, Book: &Book{Entries: entries}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

// maxedLoadEntries returns n entries with distinct canonical
// (company, point value) keys, each at the per-entry caps. Companies
// 20 and 46 are skipped because they canonicalise to 21 and 4.
func maxedLoadEntries(n int) []Entry {
	entries := make([]Entry, n)
	for i := range entries {
		company := i%97 + 1
		if company >= 20 {
			company++
		}
		if company >= 46 {
			company++
		}
		entries[i] = Entry{
			Company:    company,
			PointsHalf: maxPointsHalf - i/97,
			Count:      maxCount,
		}
	}
	return entries
}

func TestStoreLoadRejectsOverflowingPointsTotal(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	writeStoreEntries(t, st.Path, maxedLoadEntries(9224))

	_, err := st.Load()
	if err == nil {
		t.Fatal("Load accepted a file whose points total overflows int64")
	}
	if !strings.Contains(err.Error(), "data file is corrupted") || !strings.Contains(err.Error(), "points total overflows") {
		t.Errorf("Load error = %q, want corruption reason for overflowing points total", err)
	}
}

func TestStoreLoadRejectsOverflowingMergedProduct(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	entries := make([]Entry, 9224)
	for i := range entries {
		entries[i] = Entry{Company: 7, PointsHalf: maxPointsHalf, Count: maxCount}
	}
	writeStoreEntries(t, st.Path, entries)

	// All entries share one key, so the merge itself pushes the pile
	// above the per-entry count cap and Load rejects it there, before
	// the aggregate points-total check this scenario originally
	// exercised (that check is still pinned with distinct keys by
	// TestStoreLoadRejectsOverflowingPointsTotal).
	_, err := st.Load()
	if err == nil {
		t.Fatal("Load accepted a merged pile above the per-entry count cap")
	}
	if !strings.Contains(err.Error(), "data file is corrupted") || !strings.Contains(err.Error(), "merged count") {
		t.Errorf("Load error = %q, want corruption reason for an over-cap merged count", err)
	}
}

func TestStoreLoadRejectsMergedCountOverCap(t *testing.T) {
	cases := []struct {
		name    string
		entries []Entry
	}{
		{"duplicate key", []Entry{
			{Company: 7, PointsHalf: 10, Count: maxCount},
			{Company: 7, PointsHalf: 10, Count: 1},
		}},
		{"canonicalised companies merge", []Entry{
			{Company: 20, PointsHalf: 10, Count: maxCount},
			{Company: 21, PointsHalf: 10, Count: maxCount},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &Store{Path: t.TempDir() + "/belltally.json"}
			writeStoreEntries(t, st.Path, tc.entries)

			_, err := st.Load()
			if err == nil {
				t.Fatal("Load accepted a merge that pushes one pile above the per-entry count cap")
			}
			if !strings.Contains(err.Error(), "data file is corrupted") || !strings.Contains(err.Error(), "merged count") {
				t.Errorf("Load error = %q, want corruption reason for an over-cap merged count", err)
			}
		})
	}
}

func TestStoreLoadAcceptsMergedCountAtCap(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	writeStoreEntries(t, st.Path, []Entry{
		{Company: 7, PointsHalf: 10, Count: maxCount / 2},
		{Company: 7, PointsHalf: 10, Count: maxCount / 2},
	})

	b, err := st.Load()
	if err != nil {
		t.Fatalf("Load of a merge landing exactly on the count cap: %v", err)
	}
	if len(b.Entries) != 1 || b.Entries[0].Count != maxCount {
		t.Fatalf("merged pile = %v, want one pile at the count cap", b.Entries)
	}
	// A book Load returns must stay writable: it round-trips through
	// Save and Load, and the at-cap pile can still be counted down.
	if err := st.Save(b); err != nil {
		t.Fatalf("Save of a Load-produced book at the count cap: %v", err)
	}
	if err := b.Add(7, 5, -1); err != nil {
		t.Fatalf("Add(-1) on an at-cap merged pile: %v", err)
	}
	if err := st.Save(b); err != nil {
		t.Fatalf("Save after counting the merged pile down: %v", err)
	}
	back, err := st.Load()
	if err != nil {
		t.Fatalf("Load after counting the merged pile down: %v", err)
	}
	if got := back.CountOf(7, 5); got != maxCount-1 {
		t.Errorf("count after round trip = %d, want %d", got, maxCount-1)
	}
}

func TestStoreLoadAcceptsLargePointsTotalWithinLimit(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	entries := maxedLoadEntries(9223)
	writeStoreEntries(t, st.Path, entries)

	b, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	wantCount := 0
	wantPoints := 0
	for _, e := range entries {
		wantCount += e.Count
		wantPoints += e.PointsHalf * e.Count
	}
	s := b.Summarize()
	if s.TotalCount != wantCount {
		t.Errorf("TotalCount = %d, want %d", s.TotalCount, wantCount)
	}
	if s.TotalPoints != wantPoints {
		t.Errorf("TotalPoints = %d, want %d", s.TotalPoints, wantPoints)
	}
}

func TestExportCSVNeutralizesFormulaLikeCompanyNames(t *testing.T) {
	original := byNumber[7]
	defer func() { byNumber[7] = original }()

	var b Book
	if err := b.Add(7, 1, 1); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"=1+1", "+1+1", "-1+1", "@1+1", "  =1+1"} {
		byNumber[7] = Company{Number: 7, Name: name}
		out := string(ExportCSV(&b))
		lines := strings.Split(out, "\n")
		hasLine := func(want string) bool {
			for _, line := range lines {
				if strings.TrimRight(line, "\r") == want {
					return true
				}
			}
			return false
		}
		for _, want := range []string{
			"7,'" + name + ",1,1,1",
			"7,'" + name + ",1,1",
		} {
			if !hasLine(want) {
				t.Errorf("CSV for company name %q lacks neutralized line %q\n---\n%s", name, want, out)
			}
		}
	}
}
func TestStoreLoadRejectsUnsupportedOrMissingVersion(t *testing.T) {
	cases := []struct {
		name string
		json string
	}{
		{"missing version", `{"book":{"entries":[]}}`},
		{"explicit zero version", `{"version":0,"book":{"entries":[]}}`},
		{"newer version", `{"version":2,"book":{"entries":[]}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &Store{Path: t.TempDir() + "/belltally.json"}
			if err := os.WriteFile(st.Path, []byte(tc.json), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := st.Load()
			if err == nil {
				t.Fatal("Load succeeded, want unsupported data file version error")
			}
			if !strings.Contains(err.Error(), "unsupported data file version") {
				t.Errorf("Load error = %q, want unsupported data file version error", err)
			}
			if !strings.Contains(err.Error(), "version 1") {
				t.Errorf("Load error = %q, want supported version in message", err)
			}
		})
	}
}

func TestStoreLoadRejectsMissingOrNullBook(t *testing.T) {
	cases := []struct {
		name string
		json string
	}{
		{"missing book", `{"version":1}`},
		{"explicit null book", `{"version":1,"book":null}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &Store{Path: t.TempDir() + "/belltally.json"}
			if err := os.WriteFile(st.Path, []byte(tc.json), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := st.Load()
			if err == nil {
				t.Fatal("Load succeeded, want missing-book corruption error")
			}
			if !strings.Contains(err.Error(), "data file is corrupted") {
				t.Errorf("Load error = %q, want corruption error", err)
			}
			if !strings.Contains(err.Error(), "book") {
				t.Errorf("Load error = %q, want missing book named as the reason", err)
			}
		})
	}
}

func TestStoreLoadRejectsMissingEntriesKey(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	if err := os.WriteFile(st.Path, []byte(`{"version":1,"book":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := st.Load()
	if err == nil {
		t.Fatal("Load accepted a book without an entries key, want corrupted data error")
	}
	if !strings.Contains(err.Error(), "data file is corrupted") {
		t.Errorf("Load error = %q, want corruption error", err)
	}
	if !strings.Contains(err.Error(), "book.entries is missing") || !strings.Contains(err.Error(), "array or null") {
		t.Errorf("Load error = %q, want missing entries named as the reason with the accepted shapes", err)
	}
}

func TestStoreRestoresMissingEntriesPrimaryFromBackup(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	var b Book
	if err := b.Add(7, 1, 5); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(&b); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.Path, []byte(`{"version":1,"book":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	back, rec, err := st.LoadWithRecovery()
	if err != nil {
		t.Fatal(err)
	}
	if rec == nil {
		t.Fatal("missing-entries primary was not restored from backup")
	}
	if got := back.CountOf(7, 1); got != 5 {
		t.Errorf("recovered CountOf(7, 1) = %d, want 5", got)
	}
	if !strings.Contains(rec.Cause, "book.entries is missing") {
		t.Errorf("recovery cause = %q, want the missing entries key named as the reason", rec.Cause)
	}
}

func TestStoreRestoresMissingBookPrimaryFromBackup(t *testing.T) {
	cases := []struct {
		name string
		json string
	}{
		{"missing book", `{"version":1}`},
		{"explicit null book", `{"version":1,"book":null}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &Store{Path: t.TempDir() + "/belltally.json"}
			var b Book
			if err := b.Add(7, 1, 5); err != nil {
				t.Fatal(err)
			}
			if err := st.Save(&b); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(st.Path, []byte(tc.json), 0o644); err != nil {
				t.Fatal(err)
			}

			back, rec, err := st.LoadWithRecovery()
			if err != nil {
				t.Fatal(err)
			}
			if rec == nil {
				t.Fatal("missing-book primary was not restored from backup")
			}
			if got := back.CountOf(7, 1); got != 5 {
				t.Errorf("recovered CountOf(7, 1) = %d, want 5", got)
			}
			if !strings.Contains(rec.Cause, "book") {
				t.Errorf("recovery cause = %q, want the missing book named as the reason", rec.Cause)
			}
		})
	}
}

func TestStoreRecoverySkipsMissingBookBackups(t *testing.T) {
	cases := []struct {
		name string
		json string
	}{
		{"missing book", `{"version":1}`},
		{"explicit null book", `{"version":1,"book":null}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &Store{Path: t.TempDir() + "/belltally.json"}
			var b Book
			if err := b.Add(7, 1, 1); err != nil {
				t.Fatal(err)
			}
			if err := st.Save(&b); err != nil {
				t.Fatal(err)
			}
			if err := b.Add(7, 1, 1); err != nil {
				t.Fatal(err)
			}
			if err := st.Save(&b); err != nil {
				t.Fatal(err)
			}
			files, err := st.backupFiles()
			if err != nil {
				t.Fatal(err)
			}
			if len(files) != 2 {
				t.Fatalf("backup generations = %d, want 2", len(files))
			}
			if err := os.WriteFile(files[1].path, []byte(tc.json), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(st.Path, []byte(tc.json), 0o644); err != nil {
				t.Fatal(err)
			}

			back, rec, err := st.LoadWithRecovery()
			if err != nil {
				t.Fatal(err)
			}
			if rec == nil || rec.BackupPath != files[0].path {
				t.Fatalf("recovery = %+v, want older valid backup %s", rec, files[0].path)
			}
			if got := back.CountOf(7, 1); got != 1 {
				t.Errorf("recovered CountOf(7, 1) = %d, want 1 from the older valid backup", got)
			}
		})
	}
}

func TestStoreLoadAcceptsNullEntriesAndNormalBook(t *testing.T) {
	cases := []struct {
		name      string
		json      string
		wantCount int
	}{
		{"null entries", `{"version":1,"book":{"entries":null}}`, 0},
		{"empty entries", `{"version":1,"book":{"entries":[]}}`, 0},
		{"normal entries", `{"version":1,"book":{"entries":[{"company":7,"points_half":2,"count":3}]}}`, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &Store{Path: t.TempDir() + "/belltally.json"}
			if err := os.WriteFile(st.Path, []byte(tc.json), 0o644); err != nil {
				t.Fatal(err)
			}
			b, err := st.Load()
			if err != nil {
				t.Fatal(err)
			}
			if got := b.CountOf(7, 1); got != tc.wantCount {
				t.Errorf("CountOf(7, 1) = %d, want %d", got, tc.wantCount)
			}
		})
	}
}

func TestAddRejectsNewPileOverEntryLimit(t *testing.T) {
	fill := func(n int) Book {
		var b Book
		for i := 0; i < n; i++ {
			b.Entries = append(b.Entries, Entry{Company: 7, PointsHalf: i + 1, Count: 1})
		}
		return b
	}

	// At exactly the limit a new pile is rejected and the book is unchanged.
	b := fill(maxEntries)
	err := b.Add(7, float64(maxEntries+1)/2, 1)
	if err == nil {
		t.Fatal("Add of a new pile over the entry limit succeeded, want error")
	}
	if !strings.Contains(err.Error(), "100,000種類") {
		t.Errorf("Add error = %q, want entry limit in message", err)
	}
	if len(b.Entries) != maxEntries {
		t.Errorf("entries = %d, want unchanged %d", len(b.Entries), maxEntries)
	}
	// Adding to an existing pile at the limit still works: no new entry.
	if err := b.Add(7, 0.5, 5); err != nil {
		t.Fatalf("Add to existing pile at the entry limit: %v", err)
	}
	if got := b.CountOf(7, 0.5); got != 6 {
		t.Errorf("CountOf(7, 0.5) = %d, want 6", got)
	}

	// One below the limit the boundary pile itself is accepted.
	b = fill(maxEntries - 1)
	if err := b.Add(7, float64(maxEntries)/2, 1); err != nil {
		t.Fatalf("Add of the %dth pile: %v", maxEntries, err)
	}
	if len(b.Entries) != maxEntries {
		t.Errorf("entries = %d, want %d", len(b.Entries), maxEntries)
	}
}

func TestAddRejectsAggregateOverflow(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	var b Book
	// Near-cap piles (pointsHalf just under the cap, count at the cap)
	// each contribute ~1e15 to the points total, so the total crosses
	// math.MaxInt after roughly 9,224 piles even though every single
	// pile is within its own caps.
	var addErr error
	added := 0
loop:
	for company := 1; company <= 99; company++ {
		for ph := maxPointsHalf; ph > maxPointsHalf-1000; ph-- {
			if err := b.Add(company, float64(ph)/2, maxCount); err != nil {
				addErr = err
				break loop
			}
			added++
		}
	}
	if addErr == nil {
		t.Fatalf("Add never rejected the overflowing total after %d piles", added)
	}
	if !strings.Contains(addErr.Error(), "合計点数が上限を超えます") {
		t.Errorf("Add error = %q, want aggregate limit message", addErr)
	}
	if added < 9000 || added > 10000 {
		t.Errorf("piles accepted before rejection = %d, want roughly 9,224", added)
	}
	// The rejected Add rolled back: the book is still within every
	// limit Load enforces, and it round-trips through Save and Load.
	if err := validateAggregateLimits(b.Entries); err != nil {
		t.Errorf("book after rejected Add fails aggregate validation: %v", err)
	}
	if err := st.Save(&b); err != nil {
		t.Fatalf("Save after rejected Add: %v", err)
	}
	back, err := st.Load()
	if err != nil {
		t.Fatalf("Load after rejected Add: %v", err)
	}
	if len(back.Entries) != len(b.Entries) {
		t.Errorf("round trip entries = %d, want %d", len(back.Entries), len(b.Entries))
	}
}

func TestStoreSaveRejectsOverLimitBooks(t *testing.T) {
	cases := []struct {
		name string
		book *Book
		want string
	}{
		{"too many entries", func() *Book {
			b := &Book{}
			for i := 0; i < maxEntries+1; i++ {
				b.Entries = append(b.Entries, Entry{Company: 7, PointsHalf: i + 1, Count: 1})
			}
			return b
		}(), "entry count 100001 exceeds limit 100000"},
		{"count over per-entry cap", &Book{Entries: []Entry{{Company: 7, PointsHalf: 2, Count: maxCount + 1}}},
			"data file is corrupted"},
		{"aggregate points overflow", func() *Book {
			b := &Book{}
			for company := 1; company <= 99 && len(b.Entries) < 9300; company++ {
				for ph := maxPointsHalf; ph > maxPointsHalf-1000 && len(b.Entries) < 9300; ph-- {
					b.Entries = append(b.Entries, Entry{Company: Canonical(company), PointsHalf: ph, Count: maxCount})
				}
			}
			return b
		}(), "points total overflows"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &Store{Path: t.TempDir() + "/belltally.json"}
			err := st.Save(tc.book)
			if err == nil {
				t.Fatal("Save accepted an over-limit book, want error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Save error = %q, want it to contain %q", err, tc.want)
			}
			if _, statErr := os.Stat(st.Path); !os.IsNotExist(statErr) {
				t.Errorf("Save wrote a file for an over-limit book (stat err = %v)", statErr)
			}
		})
	}
}

func TestStoreSaveAcceptsBookAtEntryLimit(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	b := &Book{}
	for i := 0; i < maxEntries; i++ {
		b.Entries = append(b.Entries, Entry{Company: 7, PointsHalf: i + 1, Count: 1})
	}
	if err := st.Save(b); err != nil {
		t.Fatalf("Save at exactly the entry limit: %v", err)
	}
	back, err := st.Load()
	if err != nil {
		t.Fatalf("Load of a book saved at the entry limit: %v", err)
	}
	if len(back.Entries) != maxEntries {
		t.Errorf("round trip entries = %d, want %d", len(back.Entries), maxEntries)
	}
}

// TestStoreSaveLargestBookStaysBelowFileSizeLimit pins the reachability
// of maxFileSizeBytes: the largest book the other caps allow — the full
// 100,000 entries, each with near-maximum digit widths under the
// aggregate limits — marshals to roughly a third of the size limit.
// Save's size check is therefore a safety net no valid book can reach,
// and Load's check can only fire on files written by something else
// (padded or verbosely formatted; see TestStoreLoadRejectsOversizedFile).
// The lower bound keeps the pin honest: if the caps ever grow enough
// for the size limit to become reachable, this test fails and the
// analysis has to be redone.
func TestStoreSaveLargestBookStaysBelowFileSizeLimit(t *testing.T) {
	b := &Book{}
	for i := 0; i < maxEntries; i++ {
		b.Entries = append(b.Entries, Entry{
			Company:    99,
			PointsHalf: 900001 + i, // 100,000 distinct values, all 7 digits
			Count:      92233720,   // 8 digits; keeps the points total within int64
		})
	}
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	if err := st.Save(b); err != nil {
		t.Fatalf("Save of the largest allowed book: %v", err)
	}
	info, err := os.Stat(st.Path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() >= maxFileSizeBytes {
		t.Errorf("largest savable file = %d bytes, want below the %d-byte limit", info.Size(), maxFileSizeBytes)
	}
	if info.Size() < maxFileSizeBytes/4 {
		t.Errorf("largest savable file = %d bytes, want at least a quarter of the %d-byte limit (the probe book is no longer near the achievable maximum)", info.Size(), maxFileSizeBytes)
	}
	back, err := st.Load()
	if err != nil {
		t.Fatalf("Load of the largest saved book: %v", err)
	}
	if len(back.Entries) != maxEntries {
		t.Errorf("round trip entries = %d, want %d", len(back.Entries), maxEntries)
	}
}

// parseFormattedPoints converts a FormatPoints rendering back to
// half-points so CSV cells can be checked against Summarize.
func parseFormattedPoints(t *testing.T, s string) int {
	t.Helper()
	if whole, frac, ok := strings.Cut(s, "."); ok {
		if frac != "5" {
			t.Fatalf("formatted points %q has fraction %q, want 5", s, frac)
		}
		w, err := strconv.Atoi(whole)
		if err != nil {
			t.Fatalf("formatted points %q: %v", s, err)
		}
		return w*2 + 1
	}
	w, err := strconv.Atoi(s)
	if err != nil {
		t.Fatalf("formatted points %q: %v", s, err)
	}
	return w * 2
}

// TestExportCSVTotalsMatchSummarize pins the CSV as a surface of
// Summarize: every total the CSV prints — per-row subtotals, company
// totals and the grand total — must equal the summary of the same
// book, including for merged numbers (20 -> 21, 46 -> 4), a company
// missing from the master, and a zero-count pile (dropped everywhere).
func TestExportCSVTotalsMatchSummarize(t *testing.T) {
	b := &Book{Entries: []Entry{
		{Company: 20, PointsHalf: 2, Count: 3}, // folds into 21
		{Company: 21, PointsHalf: 2, Count: 4},
		{Company: 21, PointsHalf: 1, Count: 5},
		{Company: 46, PointsHalf: 4, Count: 2}, // folds into 4
		{Company: 4, PointsHalf: 4, Count: 1},
		{Company: 2, PointsHalf: 3, Count: 7}, // not in the master
		{Company: 7, PointsHalf: 2, Count: 0}, // zero pile: tallies nowhere
	}}
	s := b.Summarize()
	if s.TotalCount != 22 || s.TotalPoints != 52 {
		t.Fatalf("Summarize totals = %d枚 %d half, want 22枚 52 half", s.TotalCount, s.TotalPoints)
	}

	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(ExportCSV(b), []byte("\ufeff"))))
	r.FieldsPerRecord = -1 // the detail and totals sections have different widths
	records, err := r.ReadAll()
	if err != nil {
		t.Fatalf("ExportCSV output does not parse as CSV: %v", err)
	}
	detailCount := map[int]int{}
	detailPoints := map[int]int{}
	var totalRows [][]string
	inTotals := false
	for _, rec := range records {
		if len(rec) == 1 && rec[0] == "会社別合計" {
			inTotals = true
			continue
		}
		if !inTotals {
			if len(rec) != 5 || rec[0] == "企業番号" {
				continue // header
			}
			company, err := strconv.Atoi(rec[0])
			if err != nil {
				t.Fatalf("detail row company %q: %v", rec[0], err)
			}
			count, err := strconv.Atoi(rec[3])
			if err != nil {
				t.Fatalf("detail row count %q: %v", rec[3], err)
			}
			detailCount[company] += count
			detailPoints[company] += parseFormattedPoints(t, rec[4])
			continue
		}
		if len(rec) == 4 && rec[0] != "企業番号" {
			totalRows = append(totalRows, rec)
		}
	}
	if len(totalRows) != len(s.Companies)+1 {
		t.Fatalf("CSV has %d total rows, want %d company rows + grand total", len(totalRows), len(s.Companies))
	}
	for i, d := range s.Companies {
		rec := totalRows[i]
		if rec[0] != strconv.Itoa(d.Company) || rec[2] != strconv.Itoa(d.TotalCount) || rec[3] != FormatPoints(d.TotalPoints) {
			t.Errorf("CSV total row %v, want company %d count %d points %s", rec, d.Company, d.TotalCount, FormatPoints(d.TotalPoints))
		}
		if detailCount[d.Company] != d.TotalCount || detailPoints[d.Company] != d.TotalPoints {
			t.Errorf("CSV detail sums for company %d = %d枚 %d half, want %d枚 %d half", d.Company, detailCount[d.Company], detailPoints[d.Company], d.TotalCount, d.TotalPoints)
		}
	}
	grand := totalRows[len(totalRows)-1]
	if grand[1] != "総合計" || grand[2] != strconv.Itoa(s.TotalCount) || grand[3] != FormatPoints(s.TotalPoints) {
		t.Errorf("CSV grand total row = %v, want 総合計 %d %s", grand, s.TotalCount, FormatPoints(s.TotalPoints))
	}
}

func TestStoreRestoresCorruptedPrimaryFromBackup(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	var b Book
	if err := b.Add(7, 1, 5); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(&b); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.Path, []byte(`{"version":1,"book":{"entries":[{"company":999,"points_half":2,"count":3}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	back, rec, err := st.LoadWithRecovery()
	if err != nil {
		t.Fatal(err)
	}
	if rec == nil {
		t.Fatal("LoadWithRecovery did not report a recovery")
	}
	if got := back.CountOf(7, 1); got != 5 {
		t.Errorf("recovered CountOf(7, 1) = %d, want 5", got)
	}
	if rec.Cause == "" || !strings.Contains(rec.Cause, "company 999") {
		t.Errorf("recovery cause = %q, want the primary file corruption reason", rec.Cause)
	}
	again, againRec, err := st.LoadWithRecovery()
	if err != nil {
		t.Fatal(err)
	}
	if againRec != nil {
		t.Errorf("second load reported another recovery: %+v", againRec)
	}
	if got := again.CountOf(7, 1); got != 5 {
		t.Errorf("restored primary CountOf(7, 1) = %d, want 5", got)
	}
}

func TestStoreRestoresEmptyPrimaryFromBackup(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	var b Book
	if err := b.Add(21, 2, 3); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(&b); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.Path, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	back, rec, err := st.LoadWithRecovery()
	if err != nil {
		t.Fatal(err)
	}
	if rec == nil {
		t.Fatal("empty primary was not restored from backup")
	}
	if got := back.CountOf(21, 2); got != 3 {
		t.Errorf("recovered CountOf(21, 2) = %d, want 3", got)
	}
}

func TestStoreEmptyPrimaryWithoutBackupDoesNotStartEmpty(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	if err := os.WriteFile(st.Path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, rec, err := st.LoadWithRecovery()
	if err == nil {
		t.Fatal("empty primary without backups loaded successfully, want corruption error")
	}
	if rec != nil {
		t.Fatalf("recovery without a backup = %+v, want nil", rec)
	}
	if !strings.Contains(err.Error(), "file is empty") {
		t.Errorf("LoadWithRecovery error = %q, want empty-file corruption reason", err)
	}
}

func TestStoreRestoresDeletedPrimaryFromBackup(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	var b Book
	if err := b.Add(4, 0.5, 8); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(&b); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(st.Path); err != nil {
		t.Fatal(err)
	}

	back, rec, err := st.LoadWithRecovery()
	if err != nil {
		t.Fatal(err)
	}
	if rec == nil {
		t.Fatal("deleted primary was not restored from backup")
	}
	if got := back.CountOf(4, 0.5); got != 8 {
		t.Errorf("recovered CountOf(4, 0.5) = %d, want 8", got)
	}
	if _, err := os.Stat(st.Path); err != nil {
		t.Errorf("restored primary does not exist: %v", err)
	}
}

func TestStoreBackupsArePrunedToGenerationLimit(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	var b Book
	if err := b.Add(7, 1, 1); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < backupGenerations+3; i++ {
		if err := st.Save(&b); err != nil {
			t.Fatal(err)
		}
	}
	files, err := st.backupFiles()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != backupGenerations {
		t.Fatalf("backup generations = %d, want %d", len(files), backupGenerations)
	}
	if files[0].number != 4 || files[len(files)-1].number != backupGenerations+3 {
		t.Errorf("remaining backup range = %d..%d, want 4..%d", files[0].number, files[len(files)-1].number, backupGenerations+3)
	}
	for i := 1; i < len(files); i++ {
		if files[i].number <= files[i-1].number {
			t.Errorf("backup numbers not strictly increasing: %+v", files)
			break
		}
	}
}

func TestStoreRecoveryFallsBackToOlderValidBackup(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	var b Book
	if err := b.Add(7, 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(&b); err != nil {
		t.Fatal(err)
	}
	if err := b.Add(7, 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(&b); err != nil {
		t.Fatal(err)
	}
	files, err := st.backupFiles()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("backup generations = %d, want 2", len(files))
	}
	if err := os.WriteFile(files[1].path, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.Path, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}

	back, rec, err := st.LoadWithRecovery()
	if err != nil {
		t.Fatal(err)
	}
	if rec == nil || rec.BackupPath != files[0].path {
		t.Fatalf("recovery = %+v, want older backup %s", rec, files[0].path)
	}
	if got := back.CountOf(7, 1); got != 1 {
		t.Errorf("recovered CountOf(7, 1) = %d, want 1 from the older valid backup", got)
	}
}

func TestStoreBackupFailureDoesNotReplacePrimary(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	var b Book
	if err := b.Add(7, 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(&b); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(st.backupDir()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.backupDir(), []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := b.Add(7, 1, 1); err != nil {
		t.Fatal(err)
	}
	err := st.Save(&b)
	if err == nil {
		t.Fatal("Save succeeded when the backup directory was unusable")
	}
	if !strings.Contains(err.Error(), "automatic backup failed") {
		t.Errorf("Save error = %q, want automatic backup failure", err)
	}
	back, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := back.CountOf(7, 1); got != 1 {
		t.Errorf("primary CountOf(7, 1) after failed Save = %d, want unchanged 1", got)
	}
}

func TestStoreRecoverySkipsEmptyBackupGenerations(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	var b Book
	if err := b.Add(7, 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(&b); err != nil {
		t.Fatal(err)
	}
	if err := b.Add(7, 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(&b); err != nil {
		t.Fatal(err)
	}
	files, err := st.backupFiles()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("backup generations = %d, want 2", len(files))
	}
	if err := os.WriteFile(files[1].path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.Path, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}

	back, rec, err := st.LoadWithRecovery()
	if err != nil {
		t.Fatal(err)
	}
	if rec == nil || rec.BackupPath != files[0].path {
		t.Fatalf("recovery = %+v, want older non-empty backup %s", rec, files[0].path)
	}
	if got := back.CountOf(7, 1); got != 1 {
		t.Errorf("recovered CountOf(7, 1) = %d, want 1 from the older valid backup", got)
	}
}

func TestStoreBOMOnlyPrimaryWithBackupRestores(t *testing.T) {
	st := &Store{Path: t.TempDir() + "/belltally.json"}
	var b Book
	if err := b.Add(7, 1, 4); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(&b); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.Path, []byte("\ufeff"), 0o644); err != nil {
		t.Fatal(err)
	}

	back, rec, err := st.LoadWithRecovery()
	if err != nil {
		t.Fatal(err)
	}
	if rec == nil {
		t.Fatal("BOM-only primary with backups was treated as an empty tally instead of recovered")
	}
	if got := back.CountOf(7, 1); got != 4 {
		t.Errorf("recovered CountOf(7, 1) = %d, want 4", got)
	}
}
