package tally

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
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

type loadFileFormat struct {
	Version int       `json:"version"`
	Book    *loadBook `json:"book"`
}

type loadBook struct {
	Entries json.RawMessage `json:"entries"`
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

const backupGenerations = 10

type backupFile struct {
	path   string
	number int
}

func (s *Store) backupDir() string {
	return filepath.Join(filepath.Dir(s.Path), "backups")
}

func backupNumber(name string) (int, bool) {
	if !strings.HasPrefix(name, "belltally-") || !strings.HasSuffix(name, ".json") {
		return 0, false
	}
	digits := strings.TrimSuffix(strings.TrimPrefix(name, "belltally-"), ".json")
	if len(digits) < 6 {
		return 0, false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(digits)
	if err != nil {
		return 0, false
	}
	return n, true
}

func (s *Store) backupFiles() ([]backupFile, error) {
	entries, err := os.ReadDir(s.backupDir())
	if err != nil {
		return nil, err
	}
	files := make([]backupFile, 0, len(entries))
	for _, entry := range entries {
		n, ok := backupNumber(entry.Name())
		if !ok {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, backupFile{path: filepath.Join(s.backupDir(), entry.Name()), number: n})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].number < files[j].number })
	return files, nil
}

func writeFileAtomically(path string, raw []byte, tmpSuffix string) error {
	tmp := path + tmpSuffix
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (s *Store) writeBackup(raw []byte) error {
	if err := os.MkdirAll(s.backupDir(), 0o755); err != nil {
		return err
	}
	files, err := s.backupFiles()
	if err != nil {
		return err
	}
	next := 1
	if len(files) != 0 {
		next = files[len(files)-1].number + 1
		if next < 0 {
			return errors.New("backup generation number overflowed")
		}
	}
	path := filepath.Join(s.backupDir(), fmt.Sprintf("belltally-%06d.json", next))
	if err := writeFileAtomically(path, raw, ".tmp"); err != nil {
		return err
	}
	files = append(files, backupFile{path: path, number: next})
	for len(files) > backupGenerations {
		oldest := files[0]
		if err := os.Remove(oldest.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("old backup %s could not be removed: %w", oldest.path, err)
		}
		files = files[1:]
	}
	return nil
}

type Recovery struct {
	BackupPath string
	Cause      string
}

// Load reads the book. A missing file is an empty book, not an error,
// unless a backup exists — a missing primary file with backups means
// the tally was probably deleted or lost, so it is restored instead.
func (s *Store) Load() (*Book, error) {
	b, _, err := s.LoadWithRecovery()
	return b, err
}

func (s *Store) LoadWithRecovery() (*Book, *Recovery, error) {
	b, raw, err := s.loadFile(s.Path)
	empty := false
	bomOnly := false
	if err == nil {
		if len(bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})) != 0 {
			return b, nil, nil
		}
		empty = true
		bomOnly = len(raw) != 0
		err = errors.New("data file is corrupted: file is empty")
	}
	primaryErr := err
	missing := errors.Is(primaryErr, fs.ErrNotExist)

	backups, backupErr := s.backupFiles()
	if backupErr != nil {
		if errors.Is(backupErr, fs.ErrNotExist) {
			if missing || (empty && bomOnly) {
				return &Book{}, nil, nil
			}
			return nil, nil, primaryErr
		}
		return nil, nil, fmt.Errorf("data file cannot be used and backups cannot be checked: %w", backupErr)
	}
	if len(backups) == 0 {
		if missing || (empty && bomOnly) {
			return &Book{}, nil, nil
		}
		return nil, nil, primaryErr
	}

	for i := len(backups) - 1; i >= 0; i-- {
		path := backups[i].path
		backup, raw, err := s.loadFile(path)
		if err != nil || len(bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})) == 0 {
			continue
		}
		if err := writeFileAtomically(s.Path, raw, ".restore.tmp"); err != nil {
			return nil, nil, fmt.Errorf("data file cannot be used and backup %s could not be restored: %w", path, err)
		}
		return backup, &Recovery{BackupPath: path, Cause: primaryErr.Error()}, nil
	}
	if missing {
		return nil, nil, errors.New("data file is missing and no usable backup remains")
	}
	if empty {
		return nil, nil, errors.New("data file is empty and no usable backup remains")
	}
	return nil, nil, fmt.Errorf("%w; no usable backup remains", primaryErr)
}

func (s *Store) loadFile(path string) (*Book, []byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if info.Size() > maxFileSizeBytes {
		return nil, nil, fmt.Errorf("data file is corrupted: file size %d exceeds limit %d", info.Size(), maxFileSizeBytes)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxFileSizeBytes+1))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, nil, err
	}
	if len(raw) > maxFileSizeBytes {
		return nil, nil, fmt.Errorf("data file is corrupted: file grew beyond size limit %d while reading", maxFileSizeBytes)
	}
	// A data file hand-edited in a Windows text editor may carry a
	// UTF-8 BOM. The BOM holds no information, and rejecting the file
	// over it would brick the whole tally behind a confusing error
	// ("invalid character 'ï'"), so it is stripped before parsing —
	// the same tolerance Load already extends to hand-edited files
	// by re-canonicalising their entries. The content after the BOM
	// is parsed and validated exactly as before.
	parseRaw := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	if len(parseRaw) == 0 {
		return &Book{}, raw, nil
	}
	var f loadFileFormat
	if err := json.Unmarshal(parseRaw, &f); err != nil {
		return nil, nil, fmt.Errorf("data file is corrupted: %w", err)
	}
	if f.Version != currentFileVersion {
		return nil, nil, fmt.Errorf("unsupported data file version %d: this version of BellTally supports version %d", f.Version, currentFileVersion)
	}
	if f.Book == nil {
		return nil, nil, errors.New("data file is corrupted: book is missing or null, want an object")
	}
	if len(f.Book.Entries) == 0 {
		return nil, nil, errors.New("data file is corrupted: book.entries is missing, want an array or null")
	}
	var book Book
	if err := json.Unmarshal(f.Book.Entries, &book.Entries); err != nil {
		return nil, nil, fmt.Errorf("data file is corrupted: %w", err)
	}
	if len(book.Entries) > maxEntries {
		return nil, nil, fmt.Errorf("data file is corrupted: entry count %d exceeds limit %d", len(book.Entries), maxEntries)
	}
	for i, e := range book.Entries {
		if err := validateEntry(i, e); err != nil {
			return nil, nil, err
		}
	}
	entries, err := normalizeEntries(book.Entries)
	if err != nil {
		return nil, nil, err
	}
	if err := validateAggregateLimits(entries); err != nil {
		return nil, nil, err
	}
	book.Entries = entries
	return &book, raw, nil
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
	if err := s.writeBackup(raw); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("automatic backup failed: %w", err)
	}
	return os.Rename(tmp, s.Path)
}
