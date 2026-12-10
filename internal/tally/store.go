package tally

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
)

// Store is the on-disk tally: a single JSON file in the user's own
// data folder. Nothing ever leaves the machine.
type Store struct {
	Path string // full path of the JSON data file
}

const currentFileVersion = 1

type fileFormat struct {
	Version int   `json:"version"`
	Book    *Book `json:"book"`
}

// DataDir returns BellTally's data directory, honouring
// BELLTALLY_DATA_DIR, then the platform convention via
// os.UserConfigDir (%APPDATA%\BellTally on Windows,
// ~/Library/Application Support/BellTally on macOS,
// $XDG_CONFIG_HOME/BellTally or ~/.config/BellTally elsewhere).
func DataDir() (string, error) {
	if d := os.Getenv("BELLTALLY_DATA_DIR"); d != "" {
		return d, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "BellTally"), nil
}

// OpenStore resolves the store location and ensures it exists.
func OpenStore() (*Store, error) {
	dir, err := DataDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Store{Path: filepath.Join(dir, "belltally.json")}, nil
}

// Load reads the book. A missing file is an empty book, not an error.
func (s *Store) Load() (*Book, error) {
	info, err := os.Stat(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return &Book{}, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Size() > maxFileSizeBytes {
		return nil, fmt.Errorf("data file is corrupted: file size %d exceeds limit %d", info.Size(), maxFileSizeBytes)
	}
	raw, err := os.ReadFile(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return &Book{}, nil
	}
	if err != nil {
		return nil, err
	}
	// A data file hand-edited in a Windows text editor may carry a
	// UTF-8 BOM. The BOM holds no information, and rejecting the file
	// over it would brick the whole tally behind a confusing error
	// ("invalid character 'ï'"), so it is stripped before parsing —
	// the same tolerance Load already extends to hand-edited files
	// by re-canonicalising their entries. The content after the BOM
	// is parsed and validated exactly as before.
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	if len(raw) == 0 {
		return &Book{}, nil
	}
	var f fileFormat
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("data file is corrupted: %w", err)
	}
	if f.Version != currentFileVersion {
		return nil, fmt.Errorf("unsupported data file version %d: this version of BellTally supports version %d", f.Version, currentFileVersion)
	}
	if f.Book == nil {
		return &Book{}, nil
	}
	if len(f.Book.Entries) > maxEntries {
		return nil, fmt.Errorf("data file is corrupted: entry count %d exceeds limit %d", len(f.Book.Entries), maxEntries)
	}
	for i, e := range f.Book.Entries {
		if err := validateEntry(i, e); err != nil {
			return nil, err
		}
	}
	entries, err := normalizeEntries(f.Book.Entries)
	if err != nil {
		return nil, err
	}
	if err := validateAggregateLimits(entries); err != nil {
		return nil, err
	}
	f.Book.Entries = entries
	return f.Book, nil
}

// normalizeEntries folds every entry through the consolidation rules
// and merges duplicate piles, so a hand-edited or otherwise drifting
// data file is read back as the same keyed set Add would have built.
// Company numbers are canonicalised (20 -> 21, 46 -> 4); entries that
// then share the same (company, point value) key are summed into one,
// keeping the position of the key's first occurrence. A merge whose
// summed count would overflow is rejected as corrupted instead of
// wrapping to a negative count: the wrapped value would tally as a
// negative total and, once saved back, fail validation on the next
// Load and make the whole file unreadable. A merge that stays within
// int64 but pushes the pile above maxCount is rejected for the same
// reason: validateEntry applies the per-entry cap to the raw entries,
// so without this check Load would return a pile Save can never write
// back and Add cannot even count down, trapping the tally.
func normalizeEntries(entries []Entry) ([]Entry, error) {
	var out []Entry
	seen := make(map[[2]int]int, len(entries))
	for _, e := range entries {
		e.Company = Canonical(e.Company)
		key := [2]int{e.Company, e.PointsHalf}
		if i, ok := seen[key]; ok {
			if out[i].Count > math.MaxInt-e.Count {
				return nil, fmt.Errorf("data file is corrupted: merged count for company %d at %s points overflows", e.Company, FormatPoints(e.PointsHalf))
			}
			out[i].Count += e.Count
			if out[i].Count > maxCount {
				return nil, fmt.Errorf("data file is corrupted: merged count for company %d at %s points is %d, want at most %d", e.Company, FormatPoints(e.PointsHalf), out[i].Count, maxCount)
			}
			continue
		}
		seen[key] = len(out)
		out = append(out, e)
	}
	return out, nil
}

// validateAggregateLimits rejects books whose grand totals cannot be
// represented by the int arithmetic used in Summarize, ExportCSV and main.
// Normalized entries are non-negative, so each addition and multiplication
// can be checked against math.MaxInt before it is performed.
func validateAggregateLimits(entries []Entry) error {
	totalCount := 0
	totalPoints := 0
	for _, e := range entries {
		if totalCount > math.MaxInt-e.Count {
			return fmt.Errorf("data file is corrupted: total count overflows int64")
		}
		totalCount += e.Count
		if e.Count != 0 && e.PointsHalf > math.MaxInt/e.Count {
			return fmt.Errorf("data file is corrupted: points total overflows int64")
		}
		points := e.PointsHalf * e.Count
		if totalPoints > math.MaxInt-points {
			return fmt.Errorf("data file is corrupted: points total overflows int64")
		}
		totalPoints += points
	}
	return nil
}

// Upper bounds for a single entry. Real Bellmarks are worth at most a
// few tens of points and even a lifetime of collecting stays well
// below a million marks of one kind, so these caps never reject
// legitimate data. They keep each individual entry small, but they do
// not by themselves bound the grand totals: a file can contain many
// distinct (company, point value) keys, and duplicate keys merge into
// one pile, so a merge can also push a single pile above maxCount.
// Load therefore validates the normalized entries with overflow-safe
// arithmetic, rejects a merge that would push one pile above
// maxCount, and rejects any file where a PointsHalf*Count product or
// either grand total would overflow int64.
// The file and entry-count bounds are also far larger than real-world
// collecting can produce; they only bound the resources Load can consume.
// The same bounds are enforced on the way in: Add checks the entry
// count and the aggregate totals on every increase, and Save validates
// the whole book before writing, so a book the app builds can never
// become a file Load rejects.
// One consequence of these caps: the largest book they allow marshals
// to about 10MB (pinned by TestStoreSaveLargestBookStaysBelowFileSizeLimit),
// so maxFileSizeBytes can only ever trigger in Load, on files written
// by something else — padded or verbosely formatted ones. Save's check
// against it is a safety net, not a limit a valid book can reach.
const (
	maxPointsHalf    = 1_000_000 // 500,000 points; real marks are <= ~50
	maxCount         = 1_000_000_000
	maxEntries       = 100_000
	maxFileSizeBytes = 32 * 1024 * 1024
)

func validateEntry(i int, e Entry) error {
	if e.Company < 1 || e.Company > 99 {
		return fmt.Errorf("data file is corrupted: entries[%d] has company %d, want 1..99", i, e.Company)
	}
	if e.PointsHalf < 1 {
		return fmt.Errorf("data file is corrupted: entries[%d] has points_half %d, want at least 1", i, e.PointsHalf)
	}
	if e.PointsHalf > maxPointsHalf {
		return fmt.Errorf("data file is corrupted: entries[%d] has points_half %d, want at most %d", i, e.PointsHalf, maxPointsHalf)
	}
	if e.Count < 0 {
		return fmt.Errorf("data file is corrupted: entries[%d] has count %d, want non-negative", i, e.Count)
	}
	if e.Count > maxCount {
		return fmt.Errorf("data file is corrupted: entries[%d] has count %d, want at most %d", i, e.Count, maxCount)
	}
	return nil
}

// validateWritable checks a book against every limit Load enforces —
// entry count, per-entry bounds, merged-count overflow (via
// normalizeEntries) and the aggregate totals — so Save never writes a
// file Load would reject. The individual checks are shared with Load
// and keep its messages: they state why the data cannot become a valid
// data file.
func validateWritable(b *Book) error {
	if b == nil {
		return nil
	}
	if len(b.Entries) > maxEntries {
		return fmt.Errorf("entry count %d exceeds limit %d", len(b.Entries), maxEntries)
	}
	for i, e := range b.Entries {
		if err := validateEntry(i, e); err != nil {
			return err
		}
	}
	entries, err := normalizeEntries(b.Entries)
	if err != nil {
		return err
	}
	return validateAggregateLimits(entries)
}

// Save writes the book atomically (temp file + rename), so a crash or
// a power cut mid-write can never truncate the tally. The book is
// validated against Load's limits first and an over-limit book is
// rejected without touching the file, so a successful Save always
// produces a file Load accepts.
func (s *Store) Save(b *Book) error {
	if err := validateWritable(b); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(fileFormat{Version: currentFileVersion, Book: b}, "", "  ")
	if err != nil {
		return err
	}
	if len(raw) > maxFileSizeBytes {
		return fmt.Errorf("file size %d exceeds limit %d", len(raw), maxFileSizeBytes)
	}
	tmp := s.Path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.Path)
}
