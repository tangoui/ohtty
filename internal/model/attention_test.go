package model

import (
	"testing"
	"time"
)

func TestAttentionReplacementReadAndOrder(t *testing.T) {
	var a Attention
	at := time.Unix(50, 0)
	first := a.Publish(AttentionEvent{PaneID: "a", Reason: Approval, At: at}, false)
	a.Latest["a"] = func() AttentionEvent { e := a.Latest["a"]; e.DeliveredID = "old"; return e }()
	next := a.Publish(AttentionEvent{PaneID: "a", Reason: Done, At: at}, false)
	a.Publish(AttentionEvent{PaneID: "b", Reason: Failure, At: at}, false)
	if first.Sequence != 1 || next.Sequence != 2 || a.Sequence != 3 || len(a.Withdraw) != 1 || a.Withdraw[0] != "old" {
		t.Fatalf("%+v", a)
	}
	if a.Read("a", first.Sequence) {
		t.Fatal("obsolete acknowledgement marked a replacement read")
	}
	if !a.Read("a", next.Sequence) || a.Latest["a"].Unread {
		t.Fatal("latest event should be read")
	}
	list := a.Unread()
	if len(list) != 1 || list[0].PaneID != "b" {
		t.Fatalf("%+v", list)
	}
}

func TestNotificationSettingsDefaultsAndMute(t *testing.T) {
	now := time.Unix(100, 0)
	var s NotificationSettings
	if !s.Allows(Approval, "a", now) || !s.PlaySound() || s.Threshold(0) != 10*time.Second || s.Threshold(7) != 3*time.Second {
		t.Fatal("phase one state has wrong defaults")
	}
	s.MutedSessions = map[string]bool{"a": true}
	s.DisabledReasons = map[Reason]bool{Done: true}
	if s.Allows(Approval, "a", now) || s.Allows(Done, "b", now) || !s.Allows(Approval, "b", now) {
		t.Fatal("incorrect session or reason mute")
	}
	s.MutedUntil = now.Add(time.Hour)
	if s.Allows(Approval, "b", now) || !s.Allows(Approval, "b", now.Add(time.Hour)) {
		t.Fatal("incorrect timed mute")
	}
}
