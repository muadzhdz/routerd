package netutil

import (
	"errors"
	"testing"
)

func TestIsWireless(t *testing.T) {
	orig := netutilStat
	defer func() { netutilStat = orig }()

	netutilStat = func(name string) (any, error) {
		if name == "/sys/class/net/wlp2s0/wireless" {
			return struct{}{}, nil
		}
		return nil, errors.New("not found")
	}

	if !IsWireless("wlp2s0") {
		t.Fatal("expected wlp2s0 to be detected as wireless")
	}
	if IsWireless("eth0") {
		t.Fatal("expected eth0 not to be detected as wireless")
	}
}
