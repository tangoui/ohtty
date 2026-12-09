package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

type aiAudit struct {
	mu      sync.Mutex
	day     string
	segment int
}

const aiAuditDate = "2006-01-02"

const aiAuditFileLimit = 4 << 20

func auditFileDay(name string) (string, int, bool) {
	base, ok := strings.CutSuffix(name, ".jsonl")
	if !ok {
		return "", 0, false
	}
	day, suffix, rotated := strings.Cut(base, ".")
	if _, err := time.Parse(aiAuditDate, day); err != nil {
		return "", 0, false
	}
	if !rotated {
		return day, 0, true
	}
	segment, err := strconv.Atoi(suffix)
	return day, segment, err == nil && segment > 0
}

func (a *aiAudit) clean(root string, now time.Time) {
	dir := filepath.Join(root, "ai-audit")
	oldest := now.UTC().AddDate(0, 0, -6).Format(aiAuditDate)
	a.day, a.segment = now.UTC().Format(aiAuditDate), 0
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("AI audit: list log files: %v", err)
	}
	for _, entry := range entries {
		day, segment, ok := auditFileDay(entry.Name())
		if !ok || entry.IsDir() {
			continue
		}
		if day < oldest {
			if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil {
				log.Printf("AI audit: remove expired log: %v", err)
			}
		}
		if day == a.day {
			a.segment = max(a.segment, segment)
		}
	}
}

func auditFilePath(dir, day string, segment int) string {
	if segment == 0 {
		return filepath.Join(dir, day+".jsonl")
	}
	return filepath.Join(dir, fmt.Sprintf("%s.%06d.jsonl", day, segment))
}

func (a *aiAudit) log(root string, entry ipc.AIAuditEntry) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.append(root, entry); err != nil {
		log.Printf("AI audit: append record: %v", err)
	}
}

func (a *aiAudit) append(root string, entry ipc.AIAuditEntry) error {
	day := entry.At.UTC().Format(aiAuditDate)
	if a.day != day {
		a.clean(root, entry.At)
	}
	dir := filepath.Join(root, "ai-audit")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	for {
		path := auditFilePath(dir, day, a.segment)
		info, err := os.Stat(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil && info.Size() != 0 && info.Size()+int64(len(line)) > aiAuditFileLimit {
			a.segment++
			continue
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			return err
		}
		_, err = file.Write(line)
		return errors.Join(err, file.Close())
	}
}

func (a *aiAudit) recent(root string, now time.Time) []ipc.AIAuditEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.clean(root, now)
	var result []ipc.AIAuditEntry
	dir := filepath.Join(root, "ai-audit")
	files, _ := os.ReadDir(dir)
	oldest := now.UTC().AddDate(0, 0, -6).Format(aiAuditDate)
	slices.SortFunc(files, func(lhs, rhs os.DirEntry) int {
		ld, ls, _ := auditFileDay(lhs.Name())
		rd, rs, _ := auditFileDay(rhs.Name())
		if ld != rd {
			return strings.Compare(rd, ld)
		}
		return rs - ls
	})
	for _, entry := range files {
		if len(result) >= 50 {
			break
		}
		day, _, ok := auditFileDay(entry.Name())
		if !ok || day < oldest || day > a.day {
			continue
		}
		file, err := os.Open(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		var entries []ipc.AIAuditEntry
		decoder := json.NewDecoder(file)
		for {
			var entry ipc.AIAuditEntry
			if decoder.Decode(&entry) != nil {
				break
			}
			entries = append(entries, entry)
		}
		file.Close()
		slices.Reverse(entries)
		result = append(result, entries[:min(len(entries), 50-len(result))]...)
	}
	return result
}
