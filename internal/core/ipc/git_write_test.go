package ipc

import "testing"

func TestGitWriteNegotiation(t *testing.T) {
	if AIControlV1&(GitWriteV1|SSHGitWriteV1) != 0 {
		t.Fatal("AI control and Git writes share a capability bit")
	}
	old := Hello{Min: 2, Max: 2, Capabilities: GitV1}
	current := LocalHello()
	for _, pair := range [][2]Hello{{old, current}, {current, old}} {
		welcome, err := Negotiate(pair[0], pair[1])
		if err != nil || welcome.Capabilities != GitV1 {
			t.Fatalf("mixed negotiation = %+v, %v", welcome, err)
		}
	}
	welcome, err := Negotiate(current, current)
	if err != nil || welcome.Capabilities&GitWriteV1 == 0 || InspectionCapability("gitWrite") != GitWriteV1 {
		t.Fatalf("Git write unavailable: %+v, %v", welcome, err)
	}
}
