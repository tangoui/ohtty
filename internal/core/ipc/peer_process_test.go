package ipc

import "testing"

func TestPeerProcessRejectsIdentityChange(t *testing.T) {
	before := ProcessIdentity{PID: 42, Birth: 100, Executable: "/fixture/window"}
	peer := PeerProcess{process: before, version: 7}
	if !peer.matches(before, 7) {
		t.Fatal("unchanged process rejected")
	}
	after := before
	after.Executable = "/fixture/other"
	if peer.matches(after, 7) || peer.matches(before, 8) {
		t.Fatal("changed executable or generation retained authorization")
	}
	after = before
	after.Birth++
	if peer.matches(after, 7) {
		t.Fatal("reused PID retained authorization")
	}
}
