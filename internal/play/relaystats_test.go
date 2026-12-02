package play

import "testing"

func TestRelayStats(t *testing.T) {
	before := Relay()
	RecordRelay(RelayEvent{Kind: EventResume, Name: "TF1 FHD", Seconds: 2})
	RecordRelay(RelayEvent{Kind: EventFallback, Name: "France 2 FHD", Other: "France 2 HD"})
	RecordRelay(RelayEvent{Kind: EventGiveUp, Name: "Canal Info", Seconds: 45})
	s := Relay()
	if s.Resumes != before.Resumes+1 || s.Fallbacks != before.Fallbacks+1 || s.GiveUps != before.GiveUps+1 {
		t.Fatalf("compteurs : %+v", s)
	}
	if s.Events[0].Kind != EventGiveUp || s.Events[0].At.IsZero() {
		t.Fatalf("dernier événement : %+v", s.Events[0])
	}
	for range relayEventsKept + 5 {
		RecordRelay(RelayEvent{Kind: EventVODCut})
	}
	if len(Relay().Events) != relayEventsKept {
		t.Fatalf("%d événements gardés", len(Relay().Events))
	}
}
