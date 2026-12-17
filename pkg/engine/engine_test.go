package engine

import (
	"testing"
)

// FakeStatsProvider verifies that the StatsProvider interface can be mocked for non-root testing.
type FakeStatsProvider struct {
	snapshot StatsSnapshot
	err      error
}

func (f *FakeStatsProvider) Stats() (StatsSnapshot, error) {
	return f.snapshot, f.err
}

func TestStatsProviderInterface(t *testing.T) {
	var provider StatsProvider = &FakeStatsProvider{
		snapshot: StatsSnapshot{
			ClampedPackets: 42,
			ClientHellos:   1337,
			DroppedPackets: 7,
		},
	}

	snap, err := provider.Stats()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if snap.ClampedPackets != 42 {
		t.Errorf("expected ClampedPackets=42, got %d", snap.ClampedPackets)
	}
	if snap.ClientHellos != 1337 {
		t.Errorf("expected ClientHellos=1337, got %d", snap.ClientHellos)
	}
	if snap.DroppedPackets != 7 {
		t.Errorf("expected DroppedPackets=7, got %d", snap.DroppedPackets)
	}
}

func TestEngineInvalidInterface(t *testing.T) {
	cfg := Config{
		InterfaceName: "nonexistent_iface_xyz_999",
		XDPMode:       XDPModeDisabled,
	}

	eng, err := Start(cfg)
	if err == nil {
		_ = eng.Close()
		t.Fatal("expected error for non-existent interface, got nil")
	}
}

func TestEngineCloseIdempotent(t *testing.T) {
	eng := &Engine{
		closed: false,
	}

	if err := eng.Close(); err != nil {
		t.Fatalf("first close failed: %v", err)
	}

	// Idempotent: closing a second time must not error or panic
	if err := eng.Close(); err != nil {
		t.Fatalf("second close failed: %v", err)
	}

	// Stats after close must return an error
	_, err := eng.Stats()
	if err == nil {
		t.Fatal("expected error when querying stats on closed engine, got nil")
	}

	// Dynamic port operations after close must return error
	if err := eng.BlockPort(8080); err == nil {
		t.Fatal("expected error on BlockPort after close, got nil")
	}
	if err := eng.UnblockPort(8080); err == nil {
		t.Fatal("expected error on UnblockPort after close, got nil")
	}
	if _, err := eng.BlockedPorts(); err == nil {
		t.Fatal("expected error on BlockedPorts after close, got nil")
	}
}

func TestBlockedPortsMethods(t *testing.T) {
	eng := &Engine{closed: true}

	if err := eng.BlockPort(8080); err == nil {
		t.Fatal("expected error on closed engine")
	}

	if err := eng.UnblockPort(8080); err == nil {
		t.Fatal("expected error on closed engine")
	}

	if eng.IsPortBlocked(8080) {
		t.Fatal("expected false on closed engine")
	}

	if _, err := eng.BlockedPorts(); err == nil {
		t.Fatal("expected error on closed engine")
	}
}

func TestProcessEventsChannel(t *testing.T) {
	ch := make(chan ProcessEvent, 1)
	eng := &Engine{
		procEventsCh: ch,
	}

	if eng.ProcessEvents() != ch {
		t.Fatal("expected matching channel instance")
	}

	ev := ProcessEvent{
		PID:      1234,
		UID:      1000,
		DestPort: 443,
		Comm:     "curl",
	}
	ch <- ev

	select {
	case received := <-eng.ProcessEvents():
		if received.PID != 1234 || received.Comm != "curl" || received.DestPort != 443 {
			t.Fatalf("unexpected event data: %+v", received)
		}
	default:
		t.Fatal("expected event in channel")
	}
}

func TestEngineXDPStatus(t *testing.T) {
	eng := &Engine{}
	if got := eng.XDPStatus(); got != "DISABLED" {
		t.Fatalf("expected default XDPStatus DISABLED, got %s", got)
	}
	eng.xdpActiveMode = "GENERIC"
	if got := eng.XDPStatus(); got != "GENERIC" {
		t.Fatalf("expected XDPStatus GENERIC, got %s", got)
	}
}
