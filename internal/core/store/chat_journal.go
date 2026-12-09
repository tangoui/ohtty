package store

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/tangoui/ohtty/internal/core/agent"
)

const (
	maxChatRecord    = 128 << 10
	maxChatJournal   = 64 << 20
	maxChatPageBytes = 512 << 10
)

type ChatJournal struct {
	directory string
	mu        sync.Mutex
}

type ChatPage struct {
	Events []agent.ChatEvent
	Cursor uint64
	More   bool
}

func NewChatJournal(profile string) *ChatJournal {
	return &ChatJournal{directory: filepath.Join(profile, "chat-journal")}
}

var chatIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,96}$`)

func (j *ChatJournal) path(id string) (string, error) {
	if !chatIDPattern.MatchString(id) {
		return "", errors.New("invalid chat journal ID")
	}
	return filepath.Join(j.directory, id+".jsonl"), nil
}

func readChatJournal(file *os.File, consume func(agent.ChatEvent, int)) (int64, uint64, error) {
	if info, err := file.Stat(); err != nil {
		return 0, 0, err
	} else if info.Size() > maxChatJournal {
		return 0, 0, errors.New("chat journal exceeds its limit")
	}
	var offset int64
	var sequence uint64
	reader := bufio.NewReaderSize(file, maxChatRecord+1)
	for {
		line, err := reader.ReadSlice('\n')
		if errors.Is(err, io.EOF) {
			return offset, sequence, nil
		}
		if err != nil {
			return offset, sequence, err
		}
		var event agent.ChatEvent
		if err := json.Unmarshal(line, &event); err != nil || event.Seq != sequence+1 || event.ID == "" {
			return offset, sequence, fmt.Errorf("invalid chat journal at byte %d", offset)
		}
		offset += int64(len(line))
		sequence = event.Seq
		consume(event, len(line))
	}
}

func (j *ChatJournal) Append(id string, events []agent.ChatEvent) (uint64, error) {
	path, err := j.path(id)
	if err != nil {
		return 0, err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if err = os.MkdirAll(j.directory, 0700); err != nil {
		return 0, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	seen := make(map[string]bool)
	offset, cursor, err := readChatJournal(file, func(event agent.ChatEvent, _ int) { seen[event.ID] = true })
	if err != nil {
		return 0, err
	}
	var buffer bytes.Buffer
	sequence := cursor
	for _, event := range events {
		if event.ID == "" || len(event.ID) > 256 || event.Kind == "" {
			return cursor, errors.New("invalid chat event")
		}
		if seen[event.ID] {
			continue
		}
		seen[event.ID] = true
		sequence++
		event.Seq = sequence
		row, err := json.Marshal(event)
		if err != nil || len(row) >= maxChatRecord || offset+int64(buffer.Len()+len(row)+1) > maxChatJournal {
			return cursor, errors.New("chat journal write exceeds its limit")
		}
		buffer.Write(row)
		buffer.WriteByte('\n')
	}
	if err = file.Truncate(offset); err != nil {
		return cursor, err
	}
	if _, err = file.WriteAt(buffer.Bytes(), offset); err == nil {
		err = file.Sync()
	}
	if err != nil {
		return cursor, errors.Join(err, file.Truncate(offset), file.Sync())
	}
	return sequence, nil
}

func (j *ChatJournal) Read(id string, after uint64, limit int) (ChatPage, error) {
	path, err := j.path(id)
	if err != nil {
		return ChatPage{}, err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	page := ChatPage{Cursor: after}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return page, nil
	}
	if err != nil {
		return page, err
	}
	defer file.Close()
	if limit <= 0 {
		limit = 100
	}
	limit = min(limit, 256)
	size := 0
	_, _, err = readChatJournal(file, func(event agent.ChatEvent, bytes int) {
		if event.Seq <= after {
			return
		}
		if page.More || len(page.Events) >= limit || size+bytes > maxChatPageBytes {
			page.More = true
			return
		}
		page.Events = append(page.Events, event)
		page.Cursor = event.Seq
		size += bytes
	})
	return page, err
}
