package daemon

import (
	"bufio"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Qwen Code opens the event file ohtty created with truncation and writes
// events over time; each line reaches the reader, and the reader ends once
// the pane stops.
func TestGrowingFileReadsQwenEventsAsWritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stream")
	file, err := os.OpenFile(path, os.O_RDONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	stop := make(chan struct{})
	lines := make(chan []string, 1)
	go func() {
		var got []string
		scanner := bufio.NewScanner(&growingFile{file: file, stop: stop})
		for scanner.Scan() {
			got = append(got, scanner.Text())
		}
		lines <- got
	}()
	writer, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{`{"type":"system","subtype":"init"}`, `{"type":"result","result":"done"}`, `{"type":"result","result":"again"}`}
	for _, line := range want {
		time.Sleep(300 * time.Millisecond)
		if _, err := writer.WriteString(line + "\n"); err != nil {
			t.Fatal(err)
		}
	}
	writer.Close()
	time.Sleep(500 * time.Millisecond)
	close(stop)
	select {
	case got := <-lines:
		if !slices.Equal(got, want) {
			t.Fatalf("lines = %q, want %q", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reader did not stop")
	}
}
