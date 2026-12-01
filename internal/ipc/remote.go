package ipc

type RemoteTool struct {
	Directory string
	Path      []byte
	LocalPath string
	Direction string
	Conflict  string `json:",omitempty"`
	Parents   int    `json:",omitempty"`
	Command   []string
	Input     []byte
	Limit     int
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
}
