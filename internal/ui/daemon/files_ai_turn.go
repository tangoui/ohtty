package daemon

import (
	"bytes"
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
)

type filesAIRound struct {
	PaneID, Instance, SessionID, TurnID string
	Agent                               model.CommandKind
	Key                                 model.ConversationKey
	Start, End                          time.Time
	CWD                                 string
	Sequence                            uint64
	Exact                               []string
	attribution                         filesAIAttribution
	Others                              []filesAIInterval
}

type filesAIInterval struct {
	SessionID   string
	Start, End  time.Time
	Directories []string
}

type filesAIJob struct {
	round filesAIRound
	pane  model.Pane
}

type filesAITurnState struct {
	state      store.FilesAIState
	saves      map[string]map[string]time.Time
	ctx        context.Context
	cancel     context.CancelFunc
	queue      []filesAIJob
	work       sync.WaitGroup
	readMu     sync.Mutex
	running    bool
	completed  []filesAIInterval
	beforeRead func(context.Context)
	onRound    func(filesAIRound)
}

func (d *Daemon) initFilesAI() {
	if d.state.Settings.FileAIMarksEnabled() {
		d.filesAI.state, _ = d.store.LoadFilesAI()
	}
	d.resetFilesAIContext()
}

func (d *Daemon) resetFilesAIContext() {
	d.filesAI.ctx, d.filesAI.cancel = context.WithCancel(context.Background())
	state := &d.filesAI.state
	d.filesAI.saves = make(map[string]map[string]time.Time)
	if state.Panes == nil {
		state.Panes = make(map[string]store.FilesAIPane)
	}
	if state.Cursors == nil {
		state.Cursors = make(map[model.ConversationKey]store.FilesAICursor)
	}
	if state.Repositories == nil {
		state.Repositories = make(map[string][]store.FileAIMark)
	}
}

func (d *Daemon) filesAISettingsChangedLocked() {
	if d.filesAI.cancel == nil {
		return
	}
	d.filesAI.cancel()
	d.filesAI.readMu.Lock()
	d.filesAI.readMu.Unlock()
	d.filesAI.queue, d.filesAI.completed = nil, nil
	d.filesAI.state = store.FilesAIState{}
	d.resetFilesAIContext()
	_ = d.store.SaveFilesAI(d.filesAI.state)
}

func (d *Daemon) filesAIPaneLocked(t *terminal) (*model.Session, *model.Pane, string) {
	if d.filesAI.ctx == nil || !d.state.Settings.FileAIMarksEnabled() ||
		t.ssh || d.terminals[t.paneID] != t {
		return nil, nil, ""
	}
	select {
	case <-d.stopping:
		return nil, nil, ""
	default:
	}
	session := sessionOwningPane(&d.state, t.sessionID, t.paneID)
	pane := session.Pane(t.paneID)
	if pane == nil || pane.CurrentDirRemote || pane.Status != model.Running ||
		session.HostID != "" && session.HostID != "local" {
		return nil, nil, ""
	}
	cwd := pane.CurrentDir
	if !filepath.IsAbs(cwd) {
		cwd = t.cwd
	}
	if !filepath.IsAbs(cwd) {
		cwd = session.Dir
	}
	return session, pane, cwd
}

func (d *Daemon) startFilesAIRoundLocked(t *terminal, provider model.CommandKind, turnID string, at time.Time, hook bool) {
	session, pane, cwd := d.filesAIPaneLocked(t)
	if pane == nil {
		return
	}
	state := &d.filesAI.state
	previous := state.Panes[t.paneID]
	if previous.Instance != t.instance || previous.Agent != provider {
		previous = store.FilesAIPane{Instance: t.instance, Agent: provider}
	}
	if turnID != "" && (turnID == previous.LastTurnID || slices.Contains(previous.RecentTurns, turnID)) {
		return
	}
	first := previous.StartedAt.IsZero()
	if first || hook && !previous.HookStart {
		previous.StartedAt, previous.HookStart = at, hook
	}
	if previous.TurnID == "" {
		previous.TurnID = turnID
	}
	previous.SessionID = session.ID
	if cwd != "" && !slices.Contains(previous.Directories, cwd) {
		previous.Directories = append(previous.Directories, cwd)
	}
	state.Panes[t.paneID] = previous
	if first {
		snapshot := *pane
		snapshot.Agent = provider
		d.queueFilesAIJobLocked(filesAIJob{pane: snapshot, round: filesAIRound{
			PaneID: t.paneID, Instance: t.instance, Agent: provider, Start: at, CWD: cwd,
		}})
	}
	_ = d.store.SaveFilesAI(*state)
}

func (d *Daemon) finishFilesAIRoundLocked(t *terminal, provider model.CommandKind, turnID string, at time.Time) {
	session, pane, cwd := d.filesAIPaneLocked(t)
	if pane == nil {
		return
	}
	state := &d.filesAI.state
	previous := state.Panes[t.paneID]
	if previous.Instance != t.instance || previous.Agent != provider {
		previous = store.FilesAIPane{Instance: t.instance, Agent: provider}
	}
	if turnID != "" && (turnID == previous.LastTurnID || slices.Contains(previous.RecentTurns, turnID) ||
		previous.TurnID != "" && turnID != previous.TurnID) {
		return
	}
	if turnID == "" {
		turnID = previous.TurnID
		if previous.StartedAt.IsZero() && !previous.LastEndedAt.IsZero() && at.Sub(previous.LastEndedAt) < 3*time.Second {
			return
		}
	}
	start := previous.StartedAt
	if start.IsZero() {
		start = previous.LastEndedAt
	}
	state.Sequence++
	round := filesAIRound{
		PaneID: t.paneID, Instance: t.instance, SessionID: session.ID, TurnID: turnID,
		Agent: provider, Start: start, End: at, CWD: cwd, Sequence: state.Sequence,
	}
	round.Others = d.filesAIIntervalsLocked(round)
	previous.LastStartedAt, previous.LastDirectories = start, slices.Clone(previous.Directories)
	if cwd != "" && !slices.Contains(previous.LastDirectories, cwd) {
		previous.LastDirectories = append(previous.LastDirectories, cwd)
	}
	d.filesAI.completed = append(d.filesAI.completed, filesAIInterval{
		SessionID: session.ID, Start: start, End: at, Directories: previous.LastDirectories,
	})
	previous.SessionID, previous.LastEndedAt, previous.LastTurnID, previous.LastSequence = session.ID, at, turnID, round.Sequence
	if turnID != "" {
		previous.RecentTurns = append(previous.RecentTurns, turnID)
		if len(previous.RecentTurns) > 12 {
			previous.RecentTurns = slices.Clone(previous.RecentTurns[len(previous.RecentTurns)-12:])
		}
	}
	previous.StartedAt, previous.TurnID, previous.HookStart, previous.Directories = time.Time{}, "", false, nil
	state.Panes[t.paneID] = previous
	snapshot := *pane
	snapshot.Agent = provider
	if !d.queueFilesAIJobLocked(filesAIJob{round: round, pane: snapshot}) {
		delete(state.Cursors, previous.Key)
		_ = d.store.SaveFilesAI(*state)
	}
}

func (d *Daemon) filesAIIntervalsLocked(round filesAIRound) []filesAIInterval {
	others := make([]filesAIInterval, 0)
	for id, pane := range d.filesAI.state.Panes {
		if id == round.PaneID || pane.SessionID == round.SessionID {
			continue
		}
		if pane.LastEndedAt.After(round.Start) {
			others = append(others, filesAIInterval{pane.SessionID, pane.LastStartedAt, pane.LastEndedAt, slices.Clone(pane.LastDirectories)})
		}
		if !pane.StartedAt.IsZero() {
			others = append(others, filesAIInterval{pane.SessionID, pane.StartedAt, round.End, slices.Clone(pane.Directories)})
		}
	}
	for _, interval := range d.filesAI.completed {
		if interval.SessionID != round.SessionID && interval.End.After(round.Start) {
			others = append(others, interval)
		}
	}
	earliest := round.End
	for _, pane := range d.filesAI.state.Panes {
		if !pane.StartedAt.IsZero() && pane.StartedAt.Before(earliest) {
			earliest = pane.StartedAt
		}
	}
	d.filesAI.completed = slices.DeleteFunc(d.filesAI.completed, func(interval filesAIInterval) bool {
		return interval.End.Before(earliest)
	})
	return others
}

func (d *Daemon) queueFilesAIJobLocked(job filesAIJob) bool {
	if len(d.filesAI.queue) >= 64 {
		return false
	}
	d.filesAI.queue = append(d.filesAI.queue, job)
	if !d.filesAI.running {
		d.filesAI.running = true
		d.filesAI.work.Add(1)
		go d.runFilesAIJobs()
	}
	return true
}

func (d *Daemon) runFilesAIJobs() {
	defer d.filesAI.work.Done()
	for {
		d.mu.Lock()
		if len(d.filesAI.queue) == 0 {
			d.filesAI.running = false
			d.mu.Unlock()
			return
		}
		job := d.filesAI.queue[0]
		d.filesAI.queue[0] = filesAIJob{}
		d.filesAI.queue = d.filesAI.queue[1:]
		ctx := d.filesAI.ctx
		cursors := maps.Clone(d.filesAI.state.Cursors)
		// The privacy barrier waits only for provider I/O, with no daemon lock
		// required on the read side to stop or close the transcript.
		d.filesAI.readMu.Lock()
		d.mu.Unlock()
		round, cursor := d.readFilesAIJob(ctx, job, cursors)
		d.filesAI.readMu.Unlock()
		if ctx.Err() == nil && !round.End.IsZero() {
			sampleCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			round.attribution = sampleFilesAIAttribution(sampleCtx, round)
			cancel()
		}
		d.mu.Lock()
		if ctx.Err() == nil {
			d.commitFilesAIRound(round, cursor)
		}
		d.mu.Unlock()
	}
}

func (d *Daemon) readFilesAIJob(parent context.Context, job filesAIJob, cursors map[model.ConversationKey]store.FilesAICursor) (filesAIRound, *store.FilesAICursor) {
	round := job.round
	if round.Agent != model.Claude && round.Agent != model.Codex {
		return round, nil
	}
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	if d.filesAI.beforeRead != nil {
		d.filesAI.beforeRead(ctx)
	}
	if ctx.Err() != nil {
		return round, nil
	}
	key, err := terminalConversationIdentity(job.pane)
	if err != nil {
		return round, nil
	}
	launch := job.pane.AgentDirectory
	if !filepath.IsAbs(launch) {
		launch = round.CWD
	}
	if key.AgentID == "codex" && key.NativeID == "" {
		key.NativeID = filesAICodexIdentity(ctx, job.pane, launch)
	}
	round.Key = key
	cursor := cursors[key]
	if round.End.IsZero() && cursor.FileID != "" {
		return round, nil
	}
	file, next, err := openFilesAITranscript(ctx, key, launch, cursor)
	if err != nil && cursor.FileID != "" && ctx.Err() == nil {
		// A replaced file can establish a baseline for later turns only.
		file, next, err = openFilesAITranscript(ctx, key, launch, store.FilesAICursor{})
	}
	if err != nil {
		if cursor.FileID != "" {
			return round, &store.FilesAICursor{}
		}
		return round, nil
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return round, nil
	}
	size := info.Size()
	if cursor.FileID == "" || cursor.FileID != next.FileID || size < cursor.Offset {
		next.Offset = filesAIBaselineOffset(file, size)
		if round.End.IsZero() || round.Start.IsZero() || size > 32<<20 || cursor.FileID != "" {
			return round, &next
		}
		// A newly located record has no checkpoint. Its timestamps must
		// prove that a write belongs to this round before it can be used.
		cursor.Offset = 0
	}
	if round.End.IsZero() {
		return round, &next
	}
	paths, offset, usable, err := readFilesAIPaths(ctx, file, filesAITranscriptSpan{
		Key: key, From: cursor.Offset, Through: size, Start: round.Start, End: round.End,
		TurnID: round.TurnID, CWD: round.CWD, RequireTimestamp: cursor.FileID == "",
	})
	if err != nil {
		return round, &store.FilesAICursor{}
	}
	next.Offset = offset
	if usable {
		round.Exact = paths
	}
	return round, &next
}

func filesAIBaselineOffset(file *os.File, size int64) int64 {
	const window = 64 << 10
	offset := max(0, size-window)
	tail := make([]byte, size-offset)
	if _, err := file.ReadAt(tail, offset); err != nil && len(tail) != 0 {
		return size
	}
	if i := bytes.LastIndexByte(tail, '\n'); i >= 0 {
		return offset + int64(i) + 1
	}
	if offset == 0 {
		return 0
	}
	return size
}

func (d *Daemon) commitFilesAIRound(round filesAIRound, cursor *store.FilesAICursor) {
	state := &d.filesAI.state
	pane := state.Panes[round.PaneID]
	if pane.Instance != round.Instance {
		return
	}
	if cursor != nil {
		if cursor.FileID == "" {
			delete(state.Cursors, round.Key)
		} else {
			pane.Key = round.Key
			state.Cursors[round.Key] = *cursor
		}
		state.Panes[round.PaneID] = pane
	}
	changed := !round.End.IsZero() && d.applyFilesAIAttributionLocked(round)
	_ = d.store.SaveFilesAI(*state)
	if changed {
		d.refreshFilesAIRepoLocked(round.attribution.root, round.SessionID)
	}
	if !round.End.IsZero() && d.filesAI.onRound != nil {
		d.filesAI.onRound(round)
	}
}

func (d *Daemon) discardFilesAIPaneLocked(paneID string) {
	state := &d.filesAI.state
	pane, ok := state.Panes[paneID]
	if !ok {
		return
	}
	delete(state.Panes, paneID)
	for _, other := range state.Panes {
		if other.Key == pane.Key {
			return
		}
	}
	delete(state.Cursors, pane.Key)
	_ = d.store.SaveFilesAI(*state)
}

func (d *Daemon) updateFilesAIDirectoryLocked(t *terminal, cwd string) {
	state := &d.filesAI.state
	pane := state.Panes[t.paneID]
	if !pane.StartedAt.IsZero() && !slices.Contains(pane.Directories, cwd) {
		pane.Directories = append(pane.Directories, cwd)
		state.Panes[t.paneID] = pane
		_ = d.store.SaveFilesAI(*state)
	}
}

type filesAIPaste struct {
	active bool
	tail   []byte
}

func filesAITerminalSubmission(paste *filesAIPaste, input []byte) bool {
	start, end := []byte("\x1b[200~"), []byte("\x1b[201~")
	data := append(paste.tail, input...)
	paste.tail = nil
	submitted := false
	for i, b := range data {
		if b == '\x1b' && len(data)-i < len(start) &&
			(bytes.HasPrefix(start, data[i:]) || bytes.HasPrefix(end, data[i:])) {
			paste.tail = slices.Clone(data[i:])
			break
		}
		if bytes.HasPrefix(data[i:], start) {
			paste.active = true
		} else if bytes.HasPrefix(data[i:], end) {
			paste.active = false
		} else if !paste.active && (b == '\r' || b == '\n') {
			submitted = true
		}
	}
	return submitted
}

func (d *Daemon) filesAITerminalInput(t *terminal, peer streamKey, input []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	at := time.Now()
	submitted, err := t.inputSubmission(peer.peer, peer.id, input)
	if err != nil || !submitted || automaticFocusInput(input) {
		return err
	}
	_, pane, _ := d.filesAIPaneLocked(t)
	if pane == nil {
		return nil
	}
	current := d.state.Attention.Latest[t.paneID]
	if current.Reason == model.Approval || current.Reason == model.Answer || current.Reason == model.Inferred {
		return nil
	}
	provider := pane.Agent
	if provider == "" {
		provider = pane.Command.AgentKind()
	}
	if _, ok := agent.Lookup(agent.ID(provider)); ok {
		d.startFilesAIRoundLocked(t, provider, "", at, false)
	}
	return nil
}

func filesAICodexIdentity(ctx context.Context, pane model.Pane, cwd string) string {
	root, err := chatProviderRoot("codex")
	if err != nil || pane.AgentStartedAt.IsZero() {
		return ""
	}
	var candidates []terminalChatCandidate
	_ = walkFilesAICodexMeta(ctx, root, cwd, func(candidate terminalChatCandidate) {
		candidates = append(candidates, candidate)
	})
	return terminalTranscriptID(pane, candidates)
}
