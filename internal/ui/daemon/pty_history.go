package daemon

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui/terminal/vt"
)

const historyLines = 20000
const compressedHistoryLimit = 16 << 20

type historyPolicy struct {
	Disabled bool
	Epoch    uint64
}

type historyFrame struct {
	Version int
	Grid    ipc.Grid
	Epoch   uint64
	Time    time.Time
	Data    []byte
}

func writeHostFile(path string, contents []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".pty-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(contents)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func writeHostJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return writeHostFile(path, data)
}

func readHostJSON(path string, dst any) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return json.NewDecoder(io.LimitReader(file, 64<<10)).Decode(dst)
}

func historyDir(profile ipc.Profile) string {
	return filepath.Join(profile.Root, "terminal-history")
}

func hostStatusPath(profile ipc.Profile, pane string) string {
	return filepath.Join(profile.Root, ipc.HostProfile(profile, pane).Socket+".state")
}

func historyFile(profile ipc.Profile, pane string) string {
	return filepath.Join(historyDir(profile), ipc.HostProfile(profile, pane).Socket+".gz")
}

func (h *ptyHost) persistStatus() {
	h.mu.Lock()
	defer h.mu.Unlock()
	_ = writeHostJSON(hostStatusPath(h.profile, h.pane), h.state)
}

func loadPolicy(profile ipc.Profile) (historyPolicy, error) {
	var policy historyPolicy
	err := readHostJSON(filepath.Join(profile.Root, "history-policy.json"), &policy)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return policy, err
}

func savePolicy(profile ipc.Profile, settings model.Settings, purge bool) error {
	unlock, err := lockHostFile(filepath.Join(profile.Root, "history.lock"), true)
	if err != nil {
		return err
	}
	defer unlock()
	if err := writeHostJSON(filepath.Join(profile.Root, "history-policy.json"), historyPolicy{settings.DisableHistory, settings.HistoryEpoch}); err != nil {
		return err
	}
	if !purge {
		return nil
	}
	items, err := os.ReadDir(historyDir(profile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var removeErr error
	for _, entry := range items {
		if !entry.IsDir() && (strings.HasSuffix(entry.Name(), ".gz") || strings.HasPrefix(entry.Name(), ".pty-")) {
			removeErr = errors.Join(removeErr, os.Remove(filepath.Join(historyDir(profile), entry.Name())))
		}
	}
	return removeErr
}

func loadHistory(profile ipc.Profile, pane string, policy historyPolicy) (historyFrame, error) {
	var frame historyFrame
	if policy.Disabled {
		return frame, os.ErrNotExist
	}
	file, err := os.Open(historyFile(profile, pane))
	if err != nil {
		return frame, err
	}
	defer file.Close()
	zip, err := gzip.NewReader(io.LimitReader(file, compressedHistoryLimit))
	if err != nil {
		return frame, err
	}
	defer zip.Close()
	data, err := io.ReadAll(io.LimitReader(zip, (64<<20)+1))
	if err != nil || len(data) > 64<<20 || json.Unmarshal(data, &frame) != nil || frame.Version != 1 ||
		frame.Epoch != policy.Epoch || !frame.Grid.Valid() || len(frame.Data) > ipc.MaxReplay {
		return historyFrame{}, errors.New("invalid terminal history")
	}
	return frame, nil
}

func writeHistory(profile ipc.Profile, pane string, frame historyFrame) error {
	dir := historyDir(profile)
	if err := ipc.Prepare(ipc.Profile{Root: dir}); err != nil {
		return errors.New("terminal history directory is not private")
	}
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	err := json.NewEncoder(writer).Encode(frame)
	if err = errors.Join(err, writer.Close()); err != nil {
		return err
	}
	if compressed.Len() > compressedHistoryLimit {
		return errors.New("terminal history exceeds its size limit")
	}
	return writeHostFile(historyFile(profile, pane), compressed.Bytes())
}

func restoreVT(frame historyFrame, options vt.Options) *vt.Terminal {
	options.Cols, options.Rows = frame.Grid.Cols, frame.Grid.Rows
	loaded := false
	emulator := vt.NewReplayTarget(options, func(err error) { loaded = err == nil })
	if err := emulator.WriteReplay(frame.Data); err != nil || !loaded {
		return nil
	}
	normalizeRecoveryRows(emulator.Screen())
	return emulator
}

func (h *ptyHost) restore() {
	policy, _ := loadPolicy(h.profile)
	h.historyEpoch = policy.Epoch
	h.historyDisabled = policy.Disabled
	if h.config.RestoreHistory {
		if frame, err := loadHistory(h.profile, h.pane, policy); err == nil {
			if emulator := restoreVT(frame, h.term.vtOptions()); emulator != nil {
				h.term.emulator, h.term.grid = emulator, frame.Grid
				_ = h.term.process.Resize(frame.Grid.Cols, frame.Grid.Rows, frame.Grid.Width, frame.Grid.Height)
			}
		}
		appendRecoverySeparator(h.term.emulator, time.Now())
	}
	h.term.recordOutput = func(b []byte) {
		if h.historyShadow != nil {
			h.historyShadow.Resize(h.term.grid.Cols, h.term.grid.Rows)
			h.historyShadow.Write(b)
		}
	}
}

func recoverySeparator(cols int, at time.Time) string {
	for _, label := range []string{
		"─── ↺ 已恢复 " + at.Format("01/02 15:04") + " ───",
		"↺ 已恢复 " + at.Format("15:04"),
		"↺ 已恢复",
		"↺",
	} {
		width := 0
		for _, r := range label {
			width += vt.Width(r)
		}
		if width <= cols {
			return "\r\n\x1b[2m" + label + "\x1b[22m\r\n"
		}
	}
	return ""
}

// recoveryKittyReset empties the kitty keyboard stack of the current screen.
const recoveryKittyReset = "\x1b[<99u"

// recoveryModeReset turns off the input and display modes a program can
// leave on: synchronized output, cursor and keypad application modes,
// reverse video, auto-repeat, cursor visibility, backarrow, focus
// reporting, alternate scroll, bracketed paste, every mouse tracking mode
// and format, modifyOtherKeys and newline mode.
const recoveryModeReset = "\x1b[?2026l\x1b[?1l\x1b>\x1b[?5l\x1b[?8h\x1b[?25h\x1b[?67l" +
	"\x1b[?1004l\x1b[?1007l\x1b[?2004l" +
	"\x1b[?9l\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1005l\x1b[?1006l\x1b[?1015l\x1b[?1016l" +
	"\x1b[>4;0m\x1b[20l"

func appendRecoverySeparator(term *vt.Terminal, at time.Time) {
	// The restored pane runs a new process, but the replay keeps the modes
	// the old program set. Left on, mouse motion and keys would reach the
	// new shell as escape sequences ("35;11;1M…"). The alternate screen
	// keeps its own kitty stack, so visit it too.
	if !term.Modes().AlternateScreen {
		term.Write([]byte("\x1b[?1049h"))
	}
	term.Write([]byte(recoveryKittyReset))
	// The old program may have left the cursor above existing text or in
	// an alternate screen. Append after the last primary row in use.
	term.Write([]byte("\x1b[?1049l"))
	normalizeRecoveryRows(term.Screen())
	term.Write([]byte(recoveryKittyReset + recoveryModeReset))
	_, cursorRow, _ := term.Cursor()
	term.Write([]byte("\x1b[?6;69l\x1b[r\x1b[0m"))
	screen := term.Screen()
	cols, rows := screen.Size()
	last := cursorRow
findLastRow:
	for row := rows - 1; row > cursorRow; row-- {
		line := screen.Line(row)
		if line.Size != vt.RowSingle {
			last = row
			break
		}
		for _, cell := range line.Cells {
			if cell.Rune != 0 || cell.Style != 0 {
				last = row
				break findLastRow
			}
		}
	}
	term.Write(fmt.Appendf(nil, "\x1b[%d;1H", last+1))
	term.Write([]byte(recoverySeparator(cols, at)))
}

func normalizeRecoveryRows(screen *vt.Screen) {
	// Apply this to decoded replays so a live host started by an older
	// version can keep serving the same process and history.
	_, rows := screen.Size()
	for i := range screen.ScrollbackLen() + rows {
		line := screen.BufferLine(i)
		if line.Size == vt.RowSingle {
			continue
		}
		var text strings.Builder
		for _, cell := range line.Cells {
			if cell.Rune != 0 {
				text.WriteRune(cell.Rune)
			}
		}
		if isLegacyRecoveryLabel(text.String()) {
			line.Size = vt.RowSingle
		}
	}
}

func isLegacyRecoveryLabel(label string) bool {
	if label == "↺" || label == "↺ 已恢复" {
		return true
	}
	if timestamp, ok := strings.CutPrefix(label, "─── ↺ 已恢复 "); ok {
		timestamp, ok = strings.CutSuffix(timestamp, " ───")
		_, err := time.Parse("01/02 15:04", timestamp)
		return ok && err == nil
	}
	if timestamp, ok := strings.CutPrefix(label, "↺ 已恢复 "); ok {
		_, err := time.Parse("15:04", timestamp)
		return err == nil
	}
	return false
}

func (h *ptyHost) historyLoop(done <-chan struct{}) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			h.saveHistory(false)
		}
	}
}

func (h *ptyHost) saveHistory(force bool) {
	h.saveMu.Lock()
	defer h.saveMu.Unlock()
	policy, err := loadPolicy(h.profile)
	if err != nil {
		return
	}
	h.term.mu.Lock()
	if policy.Epoch != h.historyEpoch || policy.Disabled != h.historyDisabled {
		h.historyEpoch, h.historyDisabled = policy.Epoch, policy.Disabled
		h.historySequence = h.term.sequence
		h.historyShadow = vt.New(vt.Options{Cols: h.term.grid.Cols, Rows: h.term.grid.Rows, Scrollback: historyLines})
		h.term.mu.Unlock()
		return
	}
	last := h.term.lastOutput
	if policy.Disabled || h.term.sequence == h.historySequence ||
		!force && (time.Since(last) < 2*time.Second && time.Since(h.lastHistory) < 15*time.Second) {
		h.term.mu.Unlock()
		return
	}
	source := h.term.emulator
	if h.historyShadow != nil {
		source = h.historyShadow
	}
	frame := historyFrame{Version: 1, Grid: h.term.grid, Epoch: policy.Epoch, Time: time.Now()}
	frame.Grid.Cols, frame.Grid.Rows = source.Screen().Size()
	frame.Data = boundedReplay(source)
	sequence := h.term.sequence
	h.term.mu.Unlock()
	if len(frame.Data) == 0 {
		return
	}
	unlock, err := lockHostFile(filepath.Join(h.profile.Root, "history.lock"), true)
	if err != nil {
		return
	}
	defer unlock()
	if current, err := loadPolicy(h.profile); err == nil && current == policy {
		if err := writeHistory(h.profile, h.pane, frame); err == nil {
			h.historySequence, h.lastHistory = sequence, frame.Time
		}
	}
}
