package ipc

import (
	"encoding/json"
	"time"

	"github.com/tangoui/ohtty/internal/core/model"
)

const (
	InspectionChunk = 256 << 10
	MaxInspection   = 8 << 20
	FilePreviewMax  = 2 << 20
	FileDocumentMax = 5 << 20
)

type DiffKind string

const (
	WorktreeDiff  DiffKind = "worktree"
	StagedDiff    DiffKind = "staged"
	UntrackedDiff DiffKind = "untracked"
	CommitDiff    DiffKind = "commit"
)

type InspectionRequest struct {
	GitPreviewSide       string   `json:",omitempty"`
	GitPreviewOffset     int64    `json:",omitempty"`
	GitPreviewToken      string   `json:",omitempty"`
	GitIgnoreDirectories []string `json:",omitempty"`

	SearchCase, SearchWholeWord, SearchRegex bool   `json:",omitempty"`
	DocumentData                             []byte `json:",omitempty"`
	DocumentRevision                         string `json:",omitempty"`

	TrackDocument     bool   `json:",omitempty"`
	DocumentIdentity  string `json:",omitempty"`
	DocumentCandidate []byte `json:",omitempty"`
	DocumentCreate    bool   `json:",omitempty"`

	Path, Previous   []byte   `json:",omitempty"`
	Name             []byte   `json:",omitempty"`
	Query            string   `json:",omitempty"`
	RecentFiles      bool     `json:",omitempty"` // With findFileNames, list recent modifications in Path.
	Root             string   `json:",omitempty"`
	UseSessionDir    bool     `json:",omitempty"`
	UsePinnedRoot    bool     `json:",omitempty"`
	RespectIgnore    bool     `json:",omitempty"`
	HideDotfiles     bool     `json:",omitempty"`
	Diff             DiffKind `json:",omitempty"`
	Commit           string   `json:",omitempty"`
	Limit            int      `json:",omitempty"`
	Offset           int      `json:",omitempty"`
	HistoryHead      string   `json:",omitempty"`
	IgnoreWhitespace bool     `json:",omitempty"`
}

type InspectionRoot struct {
	Path, Fallback string
}

type DirectoryEntry struct {
	Name           []byte
	Dir            bool   `json:",omitempty"`
	Size, Modified int64  `json:",omitempty"`
	Permissions    uint32 `json:",omitempty"`
}

type Directory struct {
	Entries []DirectoryEntry
	Limited bool `json:",omitempty"`
}

type FilePreview struct {
	Data              []byte `json:",omitempty"`
	Size              int64
	MIME              string
	Special           string `json:",omitempty"`
	Binary, Truncated bool
	Revision          string `json:",omitempty"`
	ReadOnly          string `json:",omitempty"`
}

type FileAttribution struct {
	Source string
	Agent  model.CommandKind `json:",omitempty"`
	At     time.Time
}

type GitChange struct {
	Attribution                    *FileAttribution `json:",omitempty"`
	IndexAdded, IndexRemoved       int              `json:",omitempty"`
	WorktreeAdded, WorktreeRemoved int              `json:",omitempty"`
	Path, Previous                 []byte
	Index, Worktree                string
	Submodule                      string `json:",omitempty"`
	Added, Removed                 int    `json:",omitempty"`
}

type GitStatus struct {
	Repository, Unborn, Detached bool
	Branch, Upstream, Head       string
	Ahead, Behind                int
	Changes                      []GitChange
}

type GitCommit struct {
	ID, Subject, Author string
	UnixTime            int64
	Message             string `json:",omitempty"`
}

type GitHistory struct {
	Head        string
	More, Reset bool
	Commits     []GitCommit
}

type GitDiffPreview struct {
	Data        []byte
	Size        int64
	MIME, Token string
}

type GitDiff struct {
	Preview               *GitDiffPreview `json:",omitempty"`
	BeforeSize, AfterSize int64           `json:",omitempty"`
	PatchToken            string          `json:",omitempty"`
	Patch, Before, After  []byte
	Binary, Truncated     bool
	Added, Removed        int `json:",omitempty"`
}

type GitDiscovery struct {
	Entries []GitRepositoryEntry
	Limited bool
}
type GitRepositoryEntry struct {
	Path         []byte
	Parent       []byte `json:",omitempty"`
	Kind, Branch string
	Changes      int
}
type InspectionResult struct {
	GitWriteMode GitWriteMode  `json:",omitempty"`
	SFTP         *SFTPStatus   `json:",omitempty"`
	Repositories *GitDiscovery `json:",omitempty"`

	Root             InspectionRoot
	Directory        *Directory        `json:",omitempty"`
	File             *FilePreview      `json:",omitempty"`
	Status           *GitStatus        `json:",omitempty"`
	Commits          []GitCommit       `json:",omitempty"`
	History          *GitHistory       `json:",omitempty"`
	Commit           *GitCommit        `json:",omitempty"`
	Changes          []GitChange       `json:",omitempty"`
	Diff             *GitDiff          `json:",omitempty"`
	Path             *ResolvedFilePath `json:",omitempty"`
	Search           *FileSearch       `json:",omitempty"`
	DocumentStatus   string            `json:",omitempty"`
	DocumentIdentity string            `json:",omitempty"`
	FileConflict     bool              `json:",omitempty"`
}

type FileSearch struct {
	Matches []FileMatch
	Limited bool
}

type FileMatch struct {
	Path   []byte
	Line   int
	Text   string
	Ranges []FileMatchRange `json:",omitempty"`
}

type FileMatchRange struct {
	Start, End int // Byte offsets in Text.
}

type ResolvedFilePath struct {
	Absolute, Relative []byte
	Directory          bool
}

func InspectionCapability(op string) uint64 {
	switch op {
	case "gitWrite", "gitWriteCancel":
		return GitWriteV1
	case "remoteFileNavigate", "remoteFileChange", "remoteFileTerminal", "remoteTransferClear":
		return SFTPPolishV1
	case "sshTool", "openRemoteTab", "remoteFileList", "remoteFileRead", "remoteTransferStart", "remoteTransferList", "remoteTransferCancel", "remoteTransferRetry":
		return RemoteToolsV1
	case "listDir", "readFile":
		return FilesV1
	case "resolveFilePath", "pinFileRoot", "openFileSplit", "openFileSession":
		return FileActionsV1
	case "createFile", "createDirectory", "renameFile", "copyFile", "trashFile":
		return FileWritesV1
	case "searchFiles":
		return FileSearchV1
	case "findFileNames", "findInFiles":
		return WorkspaceSearchV1
	case "openDocument", "saveDocument":
		return FileDocumentV1
	case "openInspectionTab", "openFileTerminalTab":
		return TypedTabsV1
	case "discoverGit", "gitWorktrees", "openGitWorktree":
		return GitDiscoveryV1
	case "gitStatus", "gitDiff", "gitLog", "gitCommitFiles":
		return GitV1
	}
	return 0
}

func InspectionFrames(id uint64, result Result) ([]Frame, error) {
	data, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	if len(data) > MaxInspection {
		return nil, ErrFrameSize
	}
	if len(data) <= InspectionChunk {
		return []Frame{{Kind: Response, ID: id, Payload: data}}, nil
	}
	frames := make([]Frame, 0, (len(data)+InspectionChunk-1)/InspectionChunk+1)
	for len(data) > 0 {
		size := min(len(data), InspectionChunk)
		frames = append(frames, Frame{Kind: InspectionData, ID: id, Sequence: uint64(len(frames)), Payload: data[:size]})
		data = data[size:]
	}
	return append(frames, Frame{Kind: Response, ID: id, Sequence: uint64(len(frames))}), nil
}

type InspectionResponse struct {
	data []byte
	next uint64
}

func (r *InspectionResponse) Accept(f Frame, result *Result) (bool, error) {
	if f.Sequence != r.next || f.Stream != 0 {
		return false, ErrProtocol
	}
	switch f.Kind {
	case InspectionData:
		if len(f.Payload) == 0 || len(f.Payload) > InspectionChunk || len(r.data)+len(f.Payload) > MaxInspection {
			return false, ErrFrameSize
		}
		r.data = append(r.data, f.Payload...)
		r.next++
		return false, nil
	case Response:
		data := f.Payload
		if r.next != 0 {
			if len(data) != 0 {
				return false, ErrProtocol
			}
			data = r.data
		}
		return true, Decode(data, result)
	}
	return false, ErrProtocol
}
