package dashboard

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muadzhdz/routerd/pkg/hotspot"
	"github.com/muadzhdz/routerd/pkg/telemetry"
	"github.com/muesli/termenv"
)

func TestDashboardNewFeatures(t *testing.T) {
	cfg := Config{
		WANIface:      "wlp2s0",
		WANIP:         "10.100.2.185",
		HotspotActive: true,
		SSID:          "routerd",
	}
	m := NewModel(cfg)
	m.width = 140
	m.height = 36

	m.clients = []hotspot.ConnectedClient{
		{
			MAC:       "de:47:28:4a:77:58",
			IP:        "10.42.0.38",
			Hostname:  "OPPO-A18",
			Signal:    "-48 dBm",
			TxBitrate: "58.5 MBit/s",
		},
	}
	for i := 1; i <= 30; i++ {
		m.logs = append(m.logs, strings.Repeat("log entry ", 2)+string(rune('A'+(i%26))))
	}
	m.clampHistory[45] = 20
	m.dnsHistory[48] = 15
	m.rxHistory[42] = 50
	m.txHistory[45] = 30
	m.peakClampRate = 20
	m.peakDNSRate = 15
	m.rxPeak = 50 * 1024
	m.txPeak = 30 * 1024

	// 1. Check initial view contains Braille characters
	v1 := m.View()
	if !strings.Contains(v1, "WAN: 10.100.2.185") {
		t.Errorf("View should initially show WAN mode")
	}

	// 2. Switch network mode to LAN using 'n'
	m2, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	model2 := m2.(Model)
	if model2.netModeIdx != 1 {
		t.Errorf("expected netModeIdx=1 after 'n', got %d", model2.netModeIdx)
	}
	v2 := model2.View()
	if !strings.Contains(v2, "LAN: 10.42.0.1") {
		t.Errorf("View should switch to LAN: 10.42.0.1")
	}

	// 3. Switch back to WAN using 'b'
	m3, _ := model2.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'b'}})
	model3 := m3.(Model)
	if model3.netModeIdx != 0 {
		t.Errorf("expected netModeIdx=0 after 'b', got %d", model3.netModeIdx)
	}

	// 4. Test Tab to switch focus to Live Feed
	m4, _ := model3.Update(tea.KeyMsg{Type: tea.KeyTab})
	model4 := m4.(Model)
	if model4.focusPane != 1 {
		t.Errorf("expected focusPane=1 after tab, got %d", model4.focusPane)
	}
	v4 := model4.View()
	if !strings.Contains(v4, "LIVE FEED [ACTIVE · ALL · SELECTOR") {
		t.Errorf("View should indicate Live Feed is active with selector")
	}

	// 5. Test moving selector down in Live Feed
	m5, _ := model4.Update(tea.KeyMsg{Type: tea.KeyDown})
	model5 := m5.(Model)
	if model5.selectedLogIdx != 1 {
		t.Errorf("expected selectedLogIdx=1 after Down, got %d", model5.selectedLogIdx)
	}

	// 6. Test End key to jump to latest log
	m6, _ := model5.Update(tea.KeyMsg{Type: tea.KeyEnd})
	model6 := m6.(Model)
	if model6.selectedLogIdx != 999999 {
		t.Errorf("expected selectedLogIdx=999999 after End, got %d", model6.selectedLogIdx)
	}
	v6 := model6.View()
	if !strings.Contains(v6, "▸ ") {
		t.Errorf("View should contain selector cursor '▸ '")
	}

	// 7. Test Box 2 Dual-Card layout
	if !strings.Contains(v1, "Wi-Fi AP (ap0)") || !strings.Contains(v1, "NAT & Firewall Pipeline") {
		t.Errorf("View should contain dual-card layout for Box 2")
	}

	// 7. Test width constraints
	lines := strings.Split(v1, "\n")
	for i, line := range lines {
		w := lipgloss.Width(line)
		if w > m.width {
			t.Errorf("line %d width %d exceeds max %d", i, w, m.width)
		}
	}
}

func TestDashboardRemoteClientMode(t *testing.T) {
	snapCh := make(chan telemetry.Snapshot, 1)
	cfg := Config{
		WANIface:       "wlp2s0",
		WANIP:          "10.100.2.185",
		HotspotActive:  true,
		SSID:           "routerd",
		SnapshotChan:   snapCh,
		IsRemoteClient: true,
	}

	m := NewModel(cfg)
	m.width = 120
	m.height = 30

	// 1. Initial log contains attached message
	if len(m.logs) == 0 || !strings.Contains(m.logs[0], "Attached to routerd daemon") {
		t.Errorf("expected initial log to indicate attached to daemon, got: %v", m.logs)
	}

	// 2. Receive snapshotMsg
	sampleSnap := telemetry.Snapshot{
		ClampedPackets: 250,
		ClientHellos:   120,
		WAN: telemetry.BandwidthStats{
			RxRate: 40960,
			TxRate: 20480,
		},
	}
	m2, _ := m.Update(snapshotMsg(sampleSnap))
	model2 := m2.(Model)

	if model2.totalClampCount != 250 {
		t.Errorf("expected totalClampCount=250, got %d", model2.totalClampCount)
	}
	if model2.rxRate != 40960 {
		t.Errorf("expected RxRate=40960, got %d", model2.rxRate)
	}

	// 3. Footer shows 'q detach'
	v := model2.View()
	if !strings.Contains(v, "q detach") {
		t.Errorf("expected footer to show 'q detach', got:\n%s", v)
	}

	// 4. Quitting shows detached message
	m3, _ := model2.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	model3 := m3.(Model)
	vQuit := model3.View()
	if !strings.Contains(vQuit, "Detached from routerd daemon") {
		t.Errorf("expected quit view to show detached message, got: %s", vQuit)
	}
}

func TestDashboardNoHardcodedFakeValues(t *testing.T) {
	m := NewModel(Config{
		WANIface:      "eth0",
		HotspotActive: true,
		SSID:          "lab-ap",
		XDPStatus:     "GENERIC",
	})
	m.width = 120
	m.height = 32

	v := m.View()
	forbidden := []string{
		"9e:12:21:07:03:5f",
		"10.100.2.185",
		"route_localnet=1",
		"XDP Native Protection ENABLED",
		"TLS Scramble",
		"802.11ac Virtual AP",
	}
	for _, s := range forbidden {
		if strings.Contains(v, s) {
			t.Errorf("dashboard output must not contain hardcoded fake string %q", s)
		}
	}

	// Verify help overlay opens cleanly with '?' and closes with Esc
	mHelp, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	if !strings.Contains(mHelp.(Model).View(), "Description:") {
		t.Error("expected '?' to open help overlay")
	}
	mClosed, _ := mHelp.(Model).Update(tea.KeyMsg{Type: tea.KeyEsc})
	if strings.Contains(mClosed.(Model).View(), "Description:") {
		t.Error("expected Esc to close help overlay")
	}
}

func TestDashboardInteractiveControlsAndScrollbar(t *testing.T) {
	var actions []string
	m := NewModel(Config{
		WANIface:      "wlp2s0",
		HotspotActive: true,
		SSID:          "lab",
		ActionFunc: func(cmd string, args ...string) (string, error) {
			actions = append(actions, cmd+":"+strings.Join(args, ","))
			return "ok " + cmd, nil
		},
	})
	m.width = 140
	m.height = 36
	m.clients = []hotspot.ConnectedClient{
		{MAC: "aa:bb:cc:dd:ee:ff", IP: "10.42.0.10", Hostname: "Phone", Signal: "-50 dBm", RxBytes: 4096, TxBytes: 2048},
	}
	m.logs = []string{
		"[12:00:01] DNS 10.42.0.1:5300 -> example.com (5ms) [OK]",
		"[12:00:02] DNS 10.42.0.10:5301 -> ads.tracker.com (blocked) (0ms) [OK]",
	}

	// Exact IP filter must not confuse 10.42.0.1 with 10.42.0.10
	if matchesClientIP(m.logs[1], "10.42.0.1") {
		t.Error("exact IP filter matched prefix 10.42.0.1 against 10.42.0.10")
	}
	if !matchesClientIP(m.logs[1], "10.42.0.10") {
		t.Error("exact IP filter should match 10.42.0.10")
	}

	// Kick (K) and Block (X) in Stations pane
	m1, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'K'}})
	m2, _ := m1.(Model).Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'X'}})
	model2 := m2.(Model)
	if !model2.clients[0].Blocked {
		t.Error("expected client to be marked Blocked after 'X'")
	}

	// Switch to Live Feed (Tab), filter Blocked (4), Sinkhole domain (B), Pause (Space)
	m3, _ := model2.Update(tea.KeyMsg{Type: tea.KeyTab})
	m4, _ := m3.(Model).Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'4'}})
	m5, _ := m4.(Model).Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'B'}})
	m6, _ := m5.(Model).Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}})
	model6 := m6.(Model)
	if !model6.feedPaused {
		t.Error("expected feedPaused=true after Space")
	}

	v := model6.View()
	if !strings.Contains(v, "↑") || !strings.Contains(v, "↓") || !strings.Contains(v, "1/1") {
		t.Errorf("expected btop scrollbar arrows and counter in view")
	}

	expectedActions := []string{
		"kick:aa:bb:cc:dd:ee:ff",
		"block_client:aa:bb:cc:dd:ee:ff",
		"dns_block:ads.tracker.com",
	}
	if strings.Join(actions, "|") != strings.Join(expectedActions, "|") {
		t.Errorf("unexpected IPC actions: got %v, want %v", actions, expectedActions)
	}
}

func TestDashboardExactGeometryWithANSIColors(t *testing.T) {
	origProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.ANSI256)
	defer lipgloss.SetColorProfile(origProfile)

	sizes := [][2]int{{80, 24}, {100, 32}, {140, 40}, {200, 50}}
	for _, sz := range sizes {
		m := NewModel(Config{
			WANIface:       "wlp2s0",
			WANIP:          "10.100.15.84",
			XDPStatus:      "DISABLED",
			DNSActive:      true,
			DNSRules:       89099,
			DNSUpstreams:   "https://1.1.1.1/dns-query, tls://9.9.9.9:853",
			HotspotActive:  true,
			HotspotHealthy: true,
			SSID:           "test-ap",
			APMAC:          "aa:bb:cc:dd:ee:ff",
			APChannel:      44,
			APBand:         "5 GHz",
			APGateway:      "10.42.0.1",
		})
		m.width = sz[0]
		m.height = sz[1]
		m.logs = []string{
			"[22:43:12] SOCK redis-cli      -> 127.0.0.1:6379 (PID 2855116)",
			"[22:43:13] DNS 10.42.0.10:5301 -> ads.doubleclick.net (blocked) (0ms) [OK]",
		}

		v := m.View()
		lines := strings.Split(v, "\n")
		if len(lines) != sz[1] {
			t.Errorf("%dx%d: expected exact %d lines, got %d", sz[0], sz[1], sz[1], len(lines))
		}
		for i, line := range lines {
			if w := lipgloss.Width(line); w > sz[0] {
				t.Errorf("%dx%d: line %d visual width %d exceeds %d", sz[0], sz[1], i, w, sz[0])
			}
		}

		// Also verify Main Menu, Options, and Help overlays obey exact geometry with ANSI256
		for _, mode := range []overlayMode{overlayMainMenu, overlayOptions, overlayHelp} {
			m.overlay = mode
			ovLines := strings.Split(m.View(), "\n")
			if len(ovLines) != sz[1] {
				t.Errorf("%dx%d overlay %d: expected exact %d lines, got %d", sz[0], sz[1], mode, sz[1], len(ovLines))
			}
			for i, line := range ovLines {
				if w := lipgloss.Width(line); w > sz[0] {
					t.Errorf("%dx%d overlay %d: line %d visual width %d exceeds %d", sz[0], sz[1], mode, i, w, sz[0])
				}
			}
		}
	}
}
