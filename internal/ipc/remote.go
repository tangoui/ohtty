package ipc

type RemoteTool struct {
	Offset      int64            `json:",omitempty"`
	GitWrite    *GitWriteRequest `json:",omitempty"`
	Directory   string
	Path        []byte
	NewName     string `json:",omitempty"`
	Permissions uint32 `json:",omitempty"`
	LocalPath   string
	Direction   string
	Conflict    string `json:",omitempty"`
	Parents     int    `json:",omitempty"`
	Command     []string
	Input       []byte
	Limit       int
}

type RemoteOutput struct {
	Data      []byte
	Exit      int
	Truncated bool
}

type FileTransfer struct {
	ID, Direction, Path, LocalPath, State, Error string
	Bytes, Total                                 int64
	StartedUnixMillis                            int64 `json:",omitempty"`
	Directory                                    bool  `json:",omitempty"`
}

type SFTPStatus struct {
	Ready         bool
	LatencyMillis int64
	Polished      bool
	FileMode      *uint32 `json:",omitempty"`
	Permissions   bool    `json:",omitempty"`
}
