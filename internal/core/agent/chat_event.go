package agent

type ChatEvent struct {
	Seq       uint64
	ID        string
	Kind      string
	Role      string
	Text      string
	Context   string `json:",omitempty"`
	Detail    string `json:",omitempty"`
	ExitCode  *int   `json:",omitempty"`
	Turn      string
	Item      string
	Request   string
	Choices   []string
	Options   []string
	Questions []Question
}

type Question struct {
	ID       string
	Text     string
	Options  []string
	Multiple bool
}
