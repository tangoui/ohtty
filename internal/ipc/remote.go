package ipc

type RemoteTool struct {
	Directory string
	Path      []byte
	LocalPath string
	Direction string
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
}
