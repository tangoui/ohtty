package ipc

type GitMessageEvent struct {
	Token     string
	Text      string `json:",omitempty"`
	Status    string
	Detail    string `json:",omitempty"`
	Truncated bool   `json:",omitempty"`
}
