package dashboard

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
	"github.com/muadzhdz/routerd/pkg/dns"
	"github.com/muadzhdz/routerd/pkg/engine"
	"github.com/muadzhdz/routerd/pkg/hotspot"
	"github.com/muadzhdz/routerd/pkg/telemetry"
)

var sparkBlocks = []rune{' ', ' ', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

// Adaptive ANSI 16-color palette that inherits the user's terminal theme (like btop).
var (
	styleBorder      = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	styleBorderEbpf  = lipgloss.NewStyle().Foreground(lipgloss.Color("4"))
	styleBorderAP    = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	styleBorderNet   = lipgloss.NewStyle().Foreground(lipgloss.Color("5"))
	styleBorderFeed  = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	styleTab         = lipgloss.NewStyle().Foreground(lipgloss.Color("6")).Bold(true)
	styleTabAP       = lipgloss.NewStyle().Foreground(lipgloss.Color("2")).Bold(true)
	styleTabNet      = lipgloss.NewStyle().Foreground(lipgloss.Color("5")).Bold(true)
	styleTabFeed     = lipgloss.NewStyle().Foreground(lipgloss.Color("3")).Bold(true)
	styleMuted       = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	styleAccent      = lipgloss.NewStyle().Foreground(lipgloss.Color("4"))
	styleCyan        = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	styleGood        = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	styleWarn        = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	styleAlert       = lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Bold(true)
	styleUpload      = lipgloss.NewStyle().Foreground(lipgloss.Color("5"))
	styleSelectedRow = lipgloss.NewStyle().Background(lipgloss.Color("3")).Foreground(lipgloss.Color("0")).Bold(true)
	styleHeaderCol   = lipgloss.NewStyle().Foreground(lipgloss.Color("7")).Bold(true)
)

// Config carries initial parameters for dashboard initialization.
type Config struct {
	Version          string
	WANIface         string
	WANIP            string
	XDPStatus        string
	DNSActive        bool
	DNSRules         int
	DNSUpstreams     string
	HotspotActive    bool
	HotspotHealthy   bool
	SSID             string
	APMAC            string
	APChannel        int
	APBand           string
	APGateway        string
	VPNActive        bool
	VPNIface         string
	StatsProvider    engine.StatsProvider
	DNSEventChan     <-chan dns.DNSEvent
	ProcessEventChan <-chan engine.ProcessEvent
	SnapshotChan     <-chan telemetry.Snapshot
	IsRemoteClient   bool
	ActionFunc       func(cmd string, args ...string) (string, error)
	ShutdownFunc     func()
}

// Model represents the complete state of the TUI dashboard (The Elm Architecture).
type Model struct {
	cfg       Config
	collector *telemetry.Collector
	width     int
	height    int
	startTime time.Time

	// Counters
	prevClampCount  uint64
	totalClampCount uint64
	clampRate       int
	peakClampRate   int
	clampHistory    []int

	prevHelloCount  uint64
	totalHelloCount uint64
	helloRate       int
	totalDropCount  uint64

	totalDNSCount uint64
	dnsRate       int
	peakDNSRate   int
	avgDNSLatency time.Duration
	dnsHistory    []int

	// Bandwidth Telemetry (from /proc/net/dev)
	prevRxBytes uint64
	prevTxBytes uint64
	totalRx     uint64
	totalTx     uint64
	rxRate      uint64 // B/s
	txRate      uint64 // B/s
	rxPeak      uint64
	txPeak      uint64
	rxHistory   []int // in KB/s
	txHistory   []int // in KB/s

	// LAN / Hotspot Bandwidth Telemetry (ap0)
	prevApRx    uint64
	prevApTx    uint64
	totalApRx   uint64
	totalApTx   uint64
	apRxRate    uint64
	apTxRate    uint64
	apRxPeak    uint64
	apTxPeak    uint64
	apRxHistory []int // in KB/s
	apTxHistory []int // in KB/s

	// Interactivity & Focus
	focusPane        int // 0 = STATIONS, 1 = LIVE FEED
	feedFilterMode   int // 0 = ALL, 1 = DNS, 2 = SOCK, 3 = BLOCKED
	feedPaused       bool
	searchActive     bool
	searchQuery      string
	statusMsg        string
	overlay          overlayMode
	menuCursor       int
	menuAnimFrame    int
	optTab           int
	optCursor        int
	helpScroll       int
	useBlockGraph    bool
	portBlocked      map[uint16]bool
	maxLogs          int
	selectedIdx      int
	selectedLogIdx   int
	logViewportStart int
	netModeIdx       int // 0 = WAN, 1 = LAN Hotspot (ap0)

	clients        []hotspot.ConnectedClient
	filterClientIP string
	logs           []string
	quitting       bool
}

type tickMsg time.Time
type dnsMsg dns.DNSEvent
type snapshotMsg telemetry.Snapshot
type processMsg engine.ProcessEvent

func waitForProcessEvent(ch <-chan engine.ProcessEvent) tea.Cmd {
	return func() tea.Msg {
		if ch == nil {
			return nil
		}
		ev, ok := <-ch
		if !ok {
			return nil
		}
		return processMsg(ev)
	}
}

func tickCmd() tea.Cmd {
	return tea.Tick(1*time.Second, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func waitForDNSEvent(ch <-chan dns.DNSEvent) tea.Cmd {
	return func() tea.Msg {
		if ch == nil {
			return nil
		}
		ev, ok := <-ch
		if !ok {
			return nil
		}
		return dnsMsg(ev)
	}
}

func waitForSnapshot(ch <-chan telemetry.Snapshot) tea.Cmd {
	return func() tea.Msg {
		if ch == nil {
			return nil
		}
		snap, ok := <-ch
		if !ok {
			return nil
		}
		return snapshotMsg(snap)
	}
}

// NewModel creates a new instance of the dashboard Model.
func NewModel(cfg Config) Model {
	histLen := 50
	var col *telemetry.Collector
	if cfg.SnapshotChan == nil {
		col = telemetry.NewCollector(telemetry.Config{
			WANIface:      cfg.WANIface,
			HotspotActive: cfg.HotspotActive,
			StatsProvider: cfg.StatsProvider,
		})
	}

	initLog := fmt.Sprintf("[%s] Engine initialized. All eBPF hooks mounted.", time.Now().Format("15:04:05"))
	if cfg.IsRemoteClient {
		initLog = fmt.Sprintf("[%s] Attached to routerd daemon via Unix socket.", time.Now().Format("15:04:05"))
	}

	return Model{
		cfg:          cfg,
		collector:    col,
		startTime:    time.Now(),
		maxLogs:      500,
		portBlocked:  map[uint16]bool{8080: true},
		clampHistory: make([]int, histLen),
		dnsHistory:   make([]int, histLen),
		rxHistory:    make([]int, histLen),
		txHistory:    make([]int, histLen),
		apRxHistory:  make([]int, histLen),
		apTxHistory:  make([]int, histLen),
		clients:      []hotspot.ConnectedClient{},
		logs:         []string{initLog},
	}
}

func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{
		waitForDNSEvent(m.cfg.DNSEventChan),
	}
	if m.cfg.ProcessEventChan != nil {
		cmds = append(cmds, waitForProcessEvent(m.cfg.ProcessEventChan))
	}
	if m.cfg.SnapshotChan != nil {
		cmds = append(cmds, waitForSnapshot(m.cfg.SnapshotChan))
	} else {
		cmds = append(cmds, tickCmd())
	}
	return tea.Batch(cmds...)
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case menuAnimMsg:
		if m.overlay != overlayNone {
			m.menuAnimFrame++
			cmds = append(cmds, menuAnimCmd())
		}

	case tea.KeyMsg:
		// 1. Overlay keyboard routing (Main Menu -> Options -> Help)
		if m.overlay != overlayNone {
			switch m.overlay {
			case overlayMainMenu:
				switch msg.String() {
				case "esc":
					m.overlay = overlayNone
				case "up", "k":
					m.menuCursor = (m.menuCursor + 2) % 3
				case "down", "j":
					m.menuCursor = (m.menuCursor + 1) % 3
				case "enter", " ":
					switch m.menuCursor {
					case 0:
						m.overlay = overlayOptions
					case 1:
						m.overlay = overlayHelp
						m.helpScroll = 0
					case 2:
						m.quitting = true
						if m.cfg.ShutdownFunc != nil {
							m.cfg.ShutdownFunc()
						}
						return m, tea.Quit
					}
				case "q", "ctrl+c":
					m.quitting = true
					if m.cfg.ShutdownFunc != nil {
						m.cfg.ShutdownFunc()
					}
					return m, tea.Quit
				}
				return m, nil

			case overlayOptions:
				items := m.optionsForTab(m.optTab)
				switch msg.String() {
				case "esc":
					m.overlay = overlayMainMenu
				case "tab":
					m.optTab = (m.optTab + 1) % 4
					m.optCursor = 0
				case "shift+tab":
					m.optTab = (m.optTab + 3) % 4
					m.optCursor = 0
				case "1":
					m.optTab, m.optCursor = 0, 0
				case "2":
					m.optTab, m.optCursor = 1, 0
				case "3":
					m.optTab, m.optCursor = 2, 0
				case "4":
					m.optTab, m.optCursor = 3, 0
				case "up", "k":
					if len(items) > 0 {
						m.optCursor = (m.optCursor + len(items) - 1) % len(items)
					}
				case "down", "j":
					if len(items) > 0 {
						m.optCursor = (m.optCursor + 1) % len(items)
					}
				case "left", "right", "h", "l", "enter", " ":
					if len(items) > 0 && m.optCursor < len(items) {
						switch items[m.optCursor].key {
						case "graph_symbol":
							m.useBlockGraph = !m.useBlockGraph
						case "feed_buffer":
							switch m.maxLogs {
							case 200:
								m.maxLogs = 500
							case 500:
								m.maxLogs = 1000
							default:
								m.maxLogs = 200
							}
						case "auto_scroll":
							m.feedPaused = !m.feedPaused
						case "feed_mode":
							m.feedFilterMode = (m.feedFilterMode + 1) % 4
						case "port_8080":
							m.toggleXDPPort(8080)
						case "port_445":
							m.toggleXDPPort(445)
						}
					}
				case "q", "ctrl+c":
					m.overlay = overlayNone
				}
				return m, nil

			case overlayHelp:
				switch msg.String() {
				case "esc", "q", "?":
					m.overlay = overlayNone
				case "up", "k":
					if m.helpScroll > 0 {
						m.helpScroll--
					}
				case "down", "j":
					if m.helpScroll < len(helpEntries)-1 {
						m.helpScroll++
					}
				case "pgup":
					m.helpScroll = max(0, m.helpScroll-6)
				case "pgdown":
					m.helpScroll = min(len(helpEntries)-1, m.helpScroll+6)
				case "ctrl+c":
					m.quitting = true
					if m.cfg.ShutdownFunc != nil {
						m.cfg.ShutdownFunc()
					}
					return m, tea.Quit
				}
				return m, nil
			}
		}

		if m.searchActive {
			switch msg.Type {
			case tea.KeyEsc:
				m.searchActive = false
				m.searchQuery = ""
				m.selectedLogIdx = 0
				m.logViewportStart = 0
			case tea.KeyEnter:
				m.searchActive = false
				m.selectedLogIdx = 0
				m.logViewportStart = 0
			case tea.KeyBackspace:
				if len(m.searchQuery) > 0 {
					m.searchQuery = m.searchQuery[:len(m.searchQuery)-1]
					m.selectedLogIdx = 0
					m.logViewportStart = 0
				}
			case tea.KeyRunes:
				m.searchQuery += string(msg.Runes)
				m.selectedLogIdx = 0
				m.logViewportStart = 0
			}
			return m, nil
		}

		switch msg.String() {
		case "q", "ctrl+c":
			m.quitting = true
			if m.cfg.ShutdownFunc != nil {
				m.cfg.ShutdownFunc()
			}
			return m, tea.Quit
		case "tab":
			m.focusPane = (m.focusPane + 1) % 2
		case "b", "n":
			if m.cfg.HotspotActive {
				m.netModeIdx = (m.netModeIdx + 1) % 2
			}
		case "c":
			m.logs = []string{fmt.Sprintf("[%s] Activity buffer cleared.", time.Now().Format("15:04:05"))}
			m.selectedLogIdx = 0
			m.logViewportStart = 0
		case "?", "f1":
			m.overlay = overlayHelp
			m.helpScroll = 0
			return m, menuAnimCmd()
		case "o", "f2":
			m.overlay = overlayOptions
			return m, menuAnimCmd()
		case " ":
			m.feedPaused = !m.feedPaused
			if m.feedPaused {
				m.statusMsg = "Feed paused (Space to resume)"
			} else {
				m.statusMsg = "Feed resumed"
			}
		case "/":
			m.searchActive = true
			m.focusPane = 1
		case "1":
			m.feedFilterMode = 0
			m.selectedLogIdx = 0
			m.logViewportStart = 0
		case "2":
			m.feedFilterMode = 1
			m.selectedLogIdx = 0
			m.logViewportStart = 0
		case "3":
			m.feedFilterMode = 2
			m.selectedLogIdx = 0
			m.logViewportStart = 0
		case "4":
			m.feedFilterMode = 3
			m.selectedLogIdx = 0
			m.logViewportStart = 0
		case "K":
			if m.focusPane == 0 && m.cfg.ActionFunc != nil && len(m.clients) > 0 && m.selectedIdx >= 0 && m.selectedIdx < len(m.clients) {
				target := m.clients[m.selectedIdx]
				if out, err := m.cfg.ActionFunc("kick", target.MAC); err != nil {
					m.statusMsg = "Kick failed: " + err.Error()
				} else {
					m.statusMsg = out
				}
			}
		case "X":
			if m.focusPane == 0 && m.cfg.ActionFunc != nil && len(m.clients) > 0 && m.selectedIdx >= 0 && m.selectedIdx < len(m.clients) {
				target := m.clients[m.selectedIdx]
				action := "block_client"
				if target.Blocked {
					action = "unblock_client"
				}
				if out, err := m.cfg.ActionFunc(action, target.MAC); err != nil {
					m.statusMsg = "Client filter failed: " + err.Error()
				} else {
					m.statusMsg = out
					m.clients[m.selectedIdx].Blocked = !target.Blocked
				}
			}
		case "B":
			if m.focusPane == 1 && m.cfg.ActionFunc != nil {
				filtered := m.filteredLogs()
				if len(filtered) > 0 && m.selectedLogIdx >= 0 && m.selectedLogIdx < len(filtered) {
					if dom := extractDomainFromLog(filtered[m.selectedLogIdx]); dom != "" {
						if out, err := m.cfg.ActionFunc("dns_block", dom); err != nil {
							m.statusMsg = "Block domain failed: " + err.Error()
						} else {
							m.statusMsg = out
						}
					}
				}
			}
		case "r":
			if m.cfg.HotspotActive && !m.cfg.IsRemoteClient {
				clients, _ := hotspot.GetConnectedClients()
				m.clients = clients
			}
		case "up", "k":
			if m.focusPane == 0 {
				if m.selectedIdx > 0 {
					m.selectedIdx--
				}
			} else {
				if m.selectedLogIdx > 0 {
					m.selectedLogIdx--
				}
			}
		case "down", "j":
			if m.focusPane == 0 {
				if m.selectedIdx < len(m.clients)-1 {
					m.selectedIdx++
				}
			} else {
				m.selectedLogIdx++
			}
		case "pgup":
			if m.focusPane == 1 {
				m.selectedLogIdx -= 6
				if m.selectedLogIdx < 0 {
					m.selectedLogIdx = 0
				}
			}
		case "pgdown":
			if m.focusPane == 1 {
				m.selectedLogIdx += 6
			}
		case "end", "G":
			if m.focusPane == 1 {
				m.selectedLogIdx = 999999
			}
		case "home", "g":
			if m.focusPane == 1 {
				m.selectedLogIdx = 0
			}
		case "enter":
			if m.focusPane == 0 {
				if len(m.clients) > 0 && m.selectedIdx >= 0 && m.selectedIdx < len(m.clients) {
					targetIP := m.clients[m.selectedIdx].IP
					if m.filterClientIP == targetIP {
						m.filterClientIP = "" // toggle off
					} else {
						m.filterClientIP = targetIP // toggle on
					}
					m.selectedLogIdx = 0
					m.logViewportStart = 0
				}
			}
		case "esc":
			if m.searchActive || m.searchQuery != "" || m.filterClientIP != "" || m.feedFilterMode != 0 || m.statusMsg != "" {
				m.searchActive = false
				m.searchQuery = ""
				m.statusMsg = ""
				m.filterClientIP = ""
				m.feedFilterMode = 0
				m.selectedLogIdx = 0
				m.logViewportStart = 0
			} else {
				m.overlay = overlayMainMenu
				m.menuCursor = 0
				return m, menuAnimCmd()
			}
		}

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height

	case snapshotMsg:
		snap := telemetry.Snapshot(msg)
		m.applySnapshot(snap)
		m.dnsHistory = append(m.dnsHistory[1:], m.dnsRate)
		m.dnsRate = 0
		if m.cfg.SnapshotChan != nil {
			cmds = append(cmds, waitForSnapshot(m.cfg.SnapshotChan))
		}

	case tickMsg:
		if m.collector != nil {
			snap := m.collector.Sample()
			m.applySnapshot(snap)
		}

		m.dnsHistory = append(m.dnsHistory[1:], m.dnsRate)
		m.dnsRate = 0

		cmds = append(cmds, tickCmd())

	case dnsMsg:
		m.totalDNSCount++
		m.dnsRate++
		if m.dnsRate > m.peakDNSRate {
			m.peakDNSRate = m.dnsRate
		}
		if m.avgDNSLatency == 0 {
			m.avgDNSLatency = msg.Latency
		} else {
			m.avgDNSLatency = (m.avgDNSLatency*4 + msg.Latency) / 5
		}

		statusStr := "OK"
		if !msg.Success {
			statusStr = "FAIL"
		}
		logLine := fmt.Sprintf("[%s] DNS %-15s -> %-24s (%v) [%s]",
			time.Now().Format("15:04:05"),
			msg.ClientIP,
			msg.Domain,
			msg.Latency.Round(time.Millisecond),
			statusStr,
		)
		m.addLog(logLine)

		cmds = append(cmds, waitForDNSEvent(m.cfg.DNSEventChan))

	case processMsg:
		ev := engine.ProcessEvent(msg)
		logLine := fmt.Sprintf("[%s] SOCK %-14s -> %s:%d (PID %d)",
			time.Now().Format("15:04:05"),
			runewidth.Truncate(ev.Comm, 14, "…"),
			ev.DestIP.String(),
			ev.DestPort,
			ev.PID,
		)
		m.addLog(logLine)

		if m.cfg.ProcessEventChan != nil {
			cmds = append(cmds, waitForProcessEvent(m.cfg.ProcessEventChan))
		}
	}

	return m, tea.Batch(cmds...)
}

func (m *Model) addLog(entry string) {
	wasAtEnd := !m.feedPaused && ((m.selectedLogIdx >= len(m.logs)-1) || (m.selectedLogIdx == 0 && len(m.logs) == 0))
	m.logs = append(m.logs, entry)
	maxLogs := m.maxLogs
	if maxLogs <= 0 {
		maxLogs = 500
	}
	if len(m.logs) > maxLogs {
		m.logs = m.logs[len(m.logs)-maxLogs:]
		if m.selectedLogIdx > 0 {
			m.selectedLogIdx--
		}
	}
	if wasAtEnd {
		m.selectedLogIdx = len(m.logs) - 1
	}
}

func matchesClientIP(logLine, ip string) bool {
	if ip == "" {
		return true
	}
	return strings.Contains(logLine, " "+ip+":") || strings.Contains(logLine, " "+ip+" ")
}

func extractDomainFromLog(logLine string) string {
	idx := strings.Index(logLine, "] DNS ")
	if idx == -1 {
		return ""
	}
	arrow := strings.Index(logLine[idx:], "-> ")
	if arrow == -1 {
		return ""
	}
	rest := strings.TrimSpace(logLine[idx+arrow+3:])
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return ""
	}
	dom := strings.TrimSuffix(fields[0], ".")
	if dom == "" || dom == "malformed" {
		return ""
	}
	return dom
}

func (m Model) filteredLogs() []string {
	var out []string
	q := strings.ToLower(strings.TrimSpace(m.searchQuery))
	for _, l := range m.logs {
		switch m.feedFilterMode {
		case 1:
			if !strings.Contains(l, "] DNS ") {
				continue
			}
		case 2:
			if !strings.Contains(l, "] SOCK ") {
				continue
			}
		case 3:
			if !strings.Contains(l, "(blocked)") {
				continue
			}
		}
		if m.filterClientIP != "" && !matchesClientIP(l, m.filterClientIP) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(l), q) {
			continue
		}
		out = append(out, l)
	}
	return out
}

func colorizeLogLine(raw string) string {
	// Colorize structured DNS / SOCK log lines with ANSI 16-color terminal palette
	if strings.HasPrefix(raw, "[") {
		if closeIdx := strings.Index(raw, "] "); closeIdx > 0 {
			ts := styleMuted.Render(raw[:closeIdx+1])
			rest := raw[closeIdx+2:]
			if strings.HasPrefix(rest, "DNS ") {
				body := rest[4:]
				badge := styleCyan.Bold(true).Render("DNS ")
				if strings.Contains(body, "(blocked)") {
					body = strings.Replace(body, "(blocked)", styleAlert.Render("(blocked)"), 1)
				} else if strings.Contains(body, "(cache)") {
					body = strings.Replace(body, "(cache)", styleGood.Render("(cache)"), 1)
				}
				body = strings.Replace(body, "[OK]", styleGood.Render("[OK]"), 1)
				body = strings.Replace(body, "[FAIL]", styleAlert.Render("[FAIL]"), 1)
				return ts + " " + badge + body
			}
			if strings.HasPrefix(rest, "SOCK ") {
				body := rest[5:]
				badge := styleUpload.Bold(true).Render("SOCK")
				return ts + " " + badge + " " + body
			}
			return ts + " " + styleMuted.Render(rest)
		}
	}
	return raw
}

func (m *Model) applySnapshot(snap telemetry.Snapshot) {
	m.totalClampCount = snap.ClampedPackets
	m.clampRate = snap.ClampRate
	m.peakClampRate = snap.PeakClampRate
	if len(snap.ClampHistory) > 0 {
		m.clampHistory = snap.ClampHistory
	}

	m.totalHelloCount = snap.ClientHellos
	m.helloRate = snap.ClientHelloRate
	m.totalDropCount = snap.DroppedPackets

	m.totalRx = snap.WAN.RxBytes
	m.totalTx = snap.WAN.TxBytes
	m.rxRate = snap.WAN.RxRate
	m.txRate = snap.WAN.TxRate
	m.rxPeak = snap.WAN.RxPeak
	m.txPeak = snap.WAN.TxPeak
	if len(snap.WAN.RxHistory) > 0 {
		m.rxHistory = snap.WAN.RxHistory
	}
	if len(snap.WAN.TxHistory) > 0 {
		m.txHistory = snap.WAN.TxHistory
	}

	if m.cfg.HotspotActive || snap.LAN.RxBytes > 0 || len(snap.Clients) > 0 {
		m.totalApRx = snap.LAN.RxBytes
		m.totalApTx = snap.LAN.TxBytes
		m.apRxRate = snap.LAN.RxRate
		m.apTxRate = snap.LAN.TxRate
		m.apRxPeak = snap.LAN.RxPeak
		m.apTxPeak = snap.LAN.TxPeak
		if len(snap.LAN.RxHistory) > 0 {
			m.apRxHistory = snap.LAN.RxHistory
		}
		if len(snap.LAN.TxHistory) > 0 {
			m.apTxHistory = snap.LAN.TxHistory
		}
		m.clients = snap.Clients
		if m.selectedIdx >= len(m.clients) && len(m.clients) > 0 {
			m.selectedIdx = len(m.clients) - 1
		}
	}
}

func formatBytes(b uint64) string {
	const (
		kb = 1024
		mb = kb * 1024
		gb = mb * 1024
	)
	switch {
	case b >= gb:
		return fmt.Sprintf("%.1f GiB", float64(b)/float64(gb))
	case b >= mb:
		return fmt.Sprintf("%.1f MiB", float64(b)/float64(mb))
	case b >= kb:
		return fmt.Sprintf("%.1f KiB", float64(b)/float64(kb))
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func formatRate(bps uint64) string {
	const (
		kb = 1024
		mb = kb * 1024
		gb = mb * 1024
	)
	switch {
	case bps >= gb:
		return fmt.Sprintf("%.2f GiB/s", float64(bps)/float64(gb))
	case bps >= mb:
		val := float64(bps) / float64(mb)
		if val >= 100 {
			return fmt.Sprintf("%.0f MiB/s", val)
		} else if val >= 10 {
			return fmt.Sprintf("%.1f MiB/s", val)
		}
		return fmt.Sprintf("%.2f MiB/s", val)
	case bps >= kb:
		val := float64(bps) / float64(kb)
		if val >= 100 {
			return fmt.Sprintf("%.0f KiB/s", val)
		} else if val >= 10 {
			return fmt.Sprintf("%.1f KiB/s", val)
		}
		return fmt.Sprintf("%.2f KiB/s", val)
	default:
		return fmt.Sprintf("%d Byte/s", bps)
	}
}

func formatBits(bytes uint64) string {
	bits := bytes * 8
	const (
		kb = 1000
		mb = kb * 1000
		gb = mb * 1000
	)
	switch {
	case bits >= gb:
		return fmt.Sprintf("%.2f Gibps", float64(bits)/float64(gb))
	case bits >= mb:
		val := float64(bits) / float64(mb)
		if val >= 100 {
			return fmt.Sprintf("%.0f Mibps", val)
		} else if val >= 10 {
			return fmt.Sprintf("%.1f Mibps", val)
		}
		return fmt.Sprintf("%.2f Mibps", val)
	case bits >= kb:
		val := float64(bits) / float64(kb)
		if val >= 100 {
			return fmt.Sprintf("%.0f Kibps", val)
		} else if val >= 10 {
			return fmt.Sprintf("%.1f Kibps", val)
		}
		return fmt.Sprintf("%.2f Kibps", val)
	default:
		return fmt.Sprintf("%d bps", bits)
	}
}

func formatShortScale(b uint64) string {
	const (
		kb = 1024
		mb = kb * 1024
		gb = mb * 1024
	)
	if b <= 10*kb {
		return "10K"
	}
	switch {
	case b >= gb:
		return fmt.Sprintf("%dG", b/gb)
	case b >= mb:
		return fmt.Sprintf("%dM", b/mb)
	case b >= kb:
		return fmt.Sprintf("%dK", b/kb)
	default:
		return "10K"
	}
}

// makeGaugeBar generates a btop progress bar: [██████░░░░░░]
func makeGaugeBar(val, max int, width int) string {
	if width <= 2 {
		return ""
	}
	barLen := width - 2
	if max <= 0 {
		return "[" + strings.Repeat("░", barLen) + "]"
	}
	ratio := float64(val) / float64(max)
	if ratio > 1.0 {
		ratio = 1.0
	}
	if ratio < 0.0 {
		ratio = 0.0
	}
	filled := int(ratio * float64(barLen))
	empty := barLen - filled
	return "[" + strings.Repeat("█", filled) + strings.Repeat("░", empty) + "]"
}

// makeSolidMeter generates a compact high-resolution meter bar using ▰ and ▱ characters.
func makeSolidMeter(val, max int, width int) string {
	if width <= 0 {
		return ""
	}
	if max <= 0 {
		return strings.Repeat("▱", width)
	}
	ratio := float64(val) / float64(max)
	if ratio > 1.0 {
		ratio = 1.0
	}
	if ratio < 0.0 {
		ratio = 0.0
	}
	filled := int(ratio * float64(width))
	empty := width - filled
	return strings.Repeat("▰", filled) + strings.Repeat("▱", empty)
}

// renderSparkline transforms a value slice into a Unicode block graph.
func renderSparkline(values []int, width int) string {
	if len(values) == 0 || width <= 0 {
		return ""
	}
	slice := values
	if len(slice) > width {
		slice = slice[len(slice)-width:]
	}

	max := 1
	for _, v := range slice {
		if v > max {
			max = v
		}
	}

	var sb strings.Builder
	for _, v := range slice {
		idx := int((float64(v) / float64(max)) * float64(len(sparkBlocks)-1))
		if idx < 0 {
			idx = 0
		}
		if idx >= len(sparkBlocks) {
			idx = len(sparkBlocks) - 1
		}
		sb.WriteRune(sparkBlocks[idx])
	}
	if len(slice) < width {
		sb.WriteString(strings.Repeat(" ", width-len(slice)))
	}
	return sb.String()
}

// renderBtopBox renders a box panel in btop style with default muted border.
func renderBtopBox(width, height int, tabs []string, centerTitle string, rightTitle string, contentLines []string) string {
	return renderStyledBtopBox(width, height, styleBorder, styleTab, tabs, centerTitle, rightTitle, "", "", contentLines)
}

// renderStyledBtopBox renders an authentic btop-style rounded box with notch tabs and optional bottom bar.
func renderStyledBtopBox(width, height int, borderStyle, tabStyle lipgloss.Style, tabs []string, centerTitle, rightTitle, bottomLeft, bottomRight string, contentLines []string) string {
	if width < 12 || height < 3 {
		return ""
	}

	var sb strings.Builder

	// 1. Top border: ╭─tab1┐┌tab2┐─────────┐center┌─────────┐right┌─╮
	var header strings.Builder
	header.WriteString(borderStyle.Render("╭─"))
	for i, t := range tabs {
		if i > 0 {
			header.WriteString(borderStyle.Render("┐┌"))
		}
		header.WriteString(tabStyle.Render(t))
	}
	if len(tabs) > 0 {
		header.WriteString(borderStyle.Render("┐"))
	} else {
		header.WriteString(borderStyle.Render("─"))
	}

	headStr := header.String()
	headW := lipgloss.Width(headStr)

	if headW >= width-4 {
		sb.WriteString(borderStyle.Render("╭"+strings.Repeat("─", width-2)+"╮") + "\n")
	} else {
		candidates := []string{rightTitle}
		if strings.Contains(rightTitle, "sync auto zero ") {
			candidates = append(candidates, strings.Replace(rightTitle, "sync auto zero ", "", 1))
		}

		var rightDec string
		var rightW int
		for _, cand := range candidates {
			if cand != "" {
				rightDec = borderStyle.Render("┌") + styleMuted.Render(cand) + borderStyle.Render("─")
			} else {
				rightDec = borderStyle.Render("─")
			}
			rightW = lipgloss.Width(rightDec)
			if headW+rightW < width-3 {
				break
			}
		}
		if headW+rightW >= width-3 {
			rightDec = borderStyle.Render("─")
			rightW = 1
		}

		var centerDec string
		if centerTitle != "" {
			centerDec = borderStyle.Render("┐") + tabStyle.Render(centerTitle) + borderStyle.Render("┌")
		}
		centerW := lipgloss.Width(centerDec)

		rem := width - headW - rightW - centerW - 1
		if rem < 2 {
			centerDec = ""
			rem = width - headW - rightW - 1
			if rem < 0 {
				rem = 0
			}
		}

		leftFill := rem / 2
		rightFill := rem - leftFill
		sb.WriteString(headStr)
		sb.WriteString(borderStyle.Render(strings.Repeat("─", leftFill)))
		sb.WriteString(centerDec)
		sb.WriteString(borderStyle.Render(strings.Repeat("─", rightFill)))
		sb.WriteString(rightDec)
		sb.WriteString(borderStyle.Render("╮") + "\n")
	}

	// 2. Middle content lines (ANSI-aware truncation guarantees zero line wrapping)
	innerWidth := width - 4
	innerRows := height - 2
	for r := 0; r < innerRows; r++ {
		line := ""
		if r < len(contentLines) {
			line = contentLines[r]
		}
		lineW := lipgloss.Width(line)
		if lineW > innerWidth {
			line = ansi.Truncate(line, innerWidth, "…")
			lineW = lipgloss.Width(line)
		}
		pad := innerWidth - lineW
		if pad < 0 {
			pad = 0
		}
		sb.WriteString(borderStyle.Render("│") + " " + line + strings.Repeat(" ", pad) + " " + borderStyle.Render("│") + "\n")
	}

	// 3. Bottom border: ╰─hints─────────────────────────9/522─╯
	botInner := width - 2
	if bottomLeft == "" && bottomRight == "" {
		sb.WriteString(borderStyle.Render("╰" + strings.Repeat("─", botInner) + "╯"))
	} else {
		bl := ""
		if bottomLeft != "" {
			bl = borderStyle.Render("─") + styleMuted.Render(bottomLeft) + borderStyle.Render("└")
		}
		br := ""
		if bottomRight != "" {
			br = borderStyle.Render("┘") + tabStyle.Render(bottomRight) + borderStyle.Render("─")
		}
		usedW := lipgloss.Width(bl) + lipgloss.Width(br)
		if usedW >= botInner {
			bl = ""
			usedW = lipgloss.Width(br)
		}
		fill := botInner - usedW
		if fill < 0 {
			fill = 0
		}
		sb.WriteString(borderStyle.Render("╰") + bl + borderStyle.Render(strings.Repeat("─", fill)) + br + borderStyle.Render("╯"))
	}

	return sb.String()
}

func makeLegendRow(innerW int, borderStyle lipgloss.Style, left, right string) string {
	contentW := lipgloss.Width(left) + lipgloss.Width(right)
	pad := innerW - contentW
	if pad < 1 {
		pad = 1
	}
	return borderStyle.Render("│") + " " + left + strings.Repeat(" ", pad) + right + " " + borderStyle.Render("│")
}

func makeHairlineDivider(width int, borderStyle, labelStyle lipgloss.Style, leftLabel, rightLabel string) string {
	l := borderStyle.Render("─") + labelStyle.Render(leftLabel)
	r := labelStyle.Render(rightLabel) + borderStyle.Render("─")
	rem := width - lipgloss.Width(l) - lipgloss.Width(r)
	if rem < 1 {
		rem = 1
	}
	return l + borderStyle.Render(strings.Repeat("─", rem)) + r
}

func makeBrailleMeter(val, maxVal, width int, fillStyle lipgloss.Style) string {
	if width <= 0 {
		return ""
	}
	ratio := 0.0
	if maxVal > 0 {
		ratio = float64(val) / float64(maxVal)
	}
	if ratio > 1.0 {
		ratio = 1.0
	}
	if ratio < 0.0 {
		ratio = 0.0
	}
	filled := int(ratio * float64(width))
	empty := width - filled
	return fillStyle.Render(strings.Repeat("⣿", filled)) + styleMuted.Render(strings.Repeat("⣿", empty))
}

var brailleMap = [4][2]int{
	{0x01, 0x08},
	{0x02, 0x10},
	{0x04, 0x20},
	{0x40, 0x80},
}

// renderBidirectionalBraille generates high-resolution Braille graph lines (RX/Clamp upwards, TX/DNS downwards).
func renderBidirectionalBraille(width, height int, topData, botData []int, maxTop, maxBot int) []string {
	if maxTop <= 0 {
		maxTop = 10
	}
	if maxBot <= 0 {
		maxBot = 10
	}
	if width <= 0 || height <= 2 {
		return make([]string, height)
	}

	subW := width * 2
	mid := height / 2
	topSubH := mid * 4
	botSubH := (height - 1 - mid) * 4

	topDots := make([]int, subW)
	botDots := make([]int, subW)

	for i := 0; i < subW; i++ {
		dataIdx := len(topData) - subW + i
		valTop := 0
		valBot := 0
		if dataIdx >= 0 && dataIdx < len(topData) {
			valTop = topData[dataIdx]
		}
		if dataIdx >= 0 && dataIdx < len(botData) {
			valBot = botData[dataIdx]
		}
		topDots[i] = int(float64(valTop) / float64(maxTop) * float64(topSubH))
		if topDots[i] > topSubH {
			topDots[i] = topSubH
		}
		botDots[i] = int(float64(valBot) / float64(maxBot) * float64(botSubH))
		if botDots[i] > botSubH {
			botDots[i] = botSubH
		}
	}

	lines := make([]string, height)
	for r := 0; r < height; r++ {
		var sb strings.Builder
		if r < mid {
			for c := 0; c < width; c++ {
				mask := 0
				for dotR := 0; dotR < 4; dotR++ {
					subY := (mid-1-r)*4 + (3 - dotR) + 1
					for dotC := 0; dotC < 2; dotC++ {
						sx := c*2 + dotC
						if sx < subW && topDots[sx] >= subY {
							mask |= brailleMap[dotR][dotC]
						}
					}
				}
				if mask == 0 {
					sb.WriteRune(' ')
				} else {
					sb.WriteRune(rune(0x2800 + mask))
				}
			}
		} else if r == mid {
			for c := 0; c < width; c++ {
				sx0 := c * 2
				sx1 := c*2 + 1
				hasTraffic := (sx0 < subW && (topDots[sx0] > 0 || botDots[sx0] > 0)) ||
					(sx1 < subW && (topDots[sx1] > 0 || botDots[sx1] > 0))
				if hasTraffic {
					sb.WriteString("┼")
				} else {
					sb.WriteString("┄")
				}
			}
		} else {
			for c := 0; c < width; c++ {
				mask := 0
				for dotR := 0; dotR < 4; dotR++ {
					subY := (r-mid-1)*4 + dotR + 1
					for dotC := 0; dotC < 2; dotC++ {
						sx := c*2 + dotC
						if sx < subW && botDots[sx] >= subY {
							mask |= brailleMap[dotR][dotC]
						}
					}
				}
				if mask == 0 {
					sb.WriteRune(' ')
				} else {
					sb.WriteRune(rune(0x2800 + mask))
				}
			}
		}
		lines[r] = sb.String()
	}
	return lines
}

// renderBidirectionalBlocks generates solid vertical block waveforms when Graph symbol is set to "blocks".
func renderBidirectionalBlocks(width, height int, topData, botData []int, maxTop, maxBot int) []string {
	if maxTop <= 0 {
		maxTop = 10
	}
	if maxBot <= 0 {
		maxBot = 10
	}
	if width <= 0 || height <= 2 {
		return make([]string, height)
	}

	mid := height / 2
	topRows := mid
	botRows := height - 1 - mid
	topLevels := make([]int, width)
	botLevels := make([]int, width)

	for i := 0; i < width; i++ {
		dataIdx := len(topData) - width + i
		vt, vb := 0, 0
		if dataIdx >= 0 && dataIdx < len(topData) {
			vt = topData[dataIdx]
		}
		if dataIdx >= 0 && dataIdx < len(botData) {
			vb = botData[dataIdx]
		}
		topLevels[i] = int(float64(vt) / float64(maxTop) * float64(topRows))
		if topLevels[i] > topRows {
			topLevels[i] = topRows
		}
		botLevels[i] = int(float64(vb) / float64(maxBot) * float64(botRows))
		if botLevels[i] > botRows {
			botLevels[i] = botRows
		}
	}

	lines := make([]string, height)
	for r := 0; r < height; r++ {
		var sb strings.Builder
		switch {
		case r < mid:
			threshold := mid - r
			for c := 0; c < width; c++ {
				if topLevels[c] >= threshold {
					sb.WriteRune('█')
				} else {
					sb.WriteRune(' ')
				}
			}
		case r == mid:
			sb.WriteString(strings.Repeat("┄", width))
		default:
			threshold := r - mid
			for c := 0; c < width; c++ {
				if botLevels[c] >= threshold {
					sb.WriteRune('█')
				} else {
					sb.WriteRune(' ')
				}
			}
		}
		lines[r] = sb.String()
	}
	return lines
}

// renderEbpfBox renders Box 1 in authentic btop ¹cpu layout: left bidirectional Braille graph with center divider + right framed Kernel Engine sub-box.
func renderEbpfBox(width, height int, currTime string, uptime time.Duration, cfg Config, useBlocks bool,
	clampRate, peakClampRate int, totalClamp uint64, clampHistory []int,
	dnsRate, peakDNSRate int, totalDNS uint64, avgDNSLatency time.Duration, dnsHistory []int,
	helloRate int, totalHello uint64, totalDrops uint64) string {

	innerW := width - 4
	innerH := height - 2
	if innerW < 44 || innerH < 5 {
		return renderStyledBtopBox(width, height, styleBorderEbpf, styleTab, []string{"¹ebpf", "tcx"}, currTime, "", "", "", nil)
	}

	// 1. Widescreen btop ¹cpu split: wide left Braille graph + right framed Kernel Engine sub-box
	matrixW := 50
	if innerW < 100 {
		matrixW = int(float64(innerW) * 0.48)
	}
	if matrixW < 40 {
		matrixW = 40
	}
	if matrixW > innerW-16 {
		matrixW = innerW - 16
	}
	graphSectionW := innerW - matrixW - 2
	if graphSectionW < 10 {
		graphSectionW = 10
	}

	maxClamp := peakClampRate
	if maxClamp <= 0 {
		maxClamp = 10
	}
	maxDNS := peakDNSRate
	if maxDNS <= 0 {
		maxDNS = 10
	}

	graphH := innerH - 1 // leave bottom line for "up Xh Ym" like btop
	if graphH < 3 {
		graphH = 3
	}
	var brailleLines []string
	if useBlocks {
		brailleLines = renderBidirectionalBlocks(graphSectionW, graphH, clampHistory, dnsHistory, maxClamp, maxDNS)
	} else {
		brailleLines = renderBidirectionalBraille(graphSectionW, graphH, clampHistory, dnsHistory, maxClamp, maxDNS)
	}

	// 2. Build Framed Inner Sub-Box (just like btop's CPU model sub-box)
	xdpStatus := cfg.XDPStatus
	if xdpStatus == "" {
		xdpStatus = "DISABLED"
	}
	dnsStatus := "ACTIVE"
	if !cfg.DNSActive && cfg.SnapshotChan == nil && cfg.DNSUpstreams != "" {
		dnsStatus = "INACTIVE"
	}
	wanIface := cfg.WANIface
	if wanIface == "" {
		wanIface = "none"
	}
	upstreamStr := cfg.DNSUpstreams
	if upstreamStr == "" {
		upstreamStr = "DoH/DoT default"
	}

	subInnerW := matrixW - 4
	barW := 10
	if subInnerW < 44 {
		barW = 6
	}
	clampBar := makeBrailleMeter(clampRate, max(maxClamp, 10), barW, styleGood)
	dnsBar := makeBrailleMeter(dnsRate, max(maxDNS, 10), barW, styleCyan)
	helloBar := makeBrailleMeter(helloRate, 20, barW, styleUpload)

	clampSpark := styleGood.Render(renderSparkline(clampHistory, 8))
	dnsSpark := styleCyan.Render(renderSparkline(dnsHistory, 8))

	xdpBadge := styleMuted.Render(xdpStatus)
	if xdpStatus == "DRIVER" || xdpStatus == "GENERIC" {
		xdpBadge = styleGood.Bold(true).Render(xdpStatus)
	}
	dnsBadge := styleGood.Bold(true).Render(dnsStatus)
	if dnsStatus != "ACTIVE" {
		dnsBadge = styleAlert.Render(dnsStatus)
	}

	subBody := []string{
		fmt.Sprintf("%s %s %s %s", styleHeaderCol.Render("MSS "), clampBar, styleGood.Render(fmt.Sprintf("%3d/s", clampRate)), styleMuted.Render(fmt.Sprintf("(%d) ", totalClamp))+clampSpark),
		fmt.Sprintf("%s %s %s %s", styleHeaderCol.Render("DNS "), dnsBar, styleCyan.Render(fmt.Sprintf("%3d/s", dnsRate)), styleMuted.Render(fmt.Sprintf("(%d) ", totalDNS))+dnsSpark),
		fmt.Sprintf("%s %s %s %s", styleHeaderCol.Render("TLS "), helloBar, styleUpload.Render(fmt.Sprintf("%3d/s", helloRate)), styleMuted.Render(fmt.Sprintf("ClientHello: %d", totalHello))),
		fmt.Sprintf("%s %s  %s %s", styleHeaderCol.Render("XDP "), xdpBadge, styleMuted.Render("Drops:"), styleWarn.Render(fmt.Sprintf("%d pkts", totalDrops))),
		fmt.Sprintf("%s %s  %s %s  %s %s", styleHeaderCol.Render("DoH "), dnsBadge, styleMuted.Render("Avg:"), styleCyan.Render(avgDNSLatency.Round(time.Millisecond).String()), styleMuted.Render("Rules:"), styleGood.Render(fmt.Sprintf("%d", cfg.DNSRules))),
		fmt.Sprintf("%s %s", styleMuted.Render("Up  "), styleMuted.Render(runewidth.Truncate(upstreamStr, max(8, subInnerW-5), "…"))),
	}

	subBoxH := len(subBody) + 2
	if subBoxH > innerH {
		subBoxH = innerH
	}
	subTitleLeft := fmt.Sprintf("Kernel Engine · %s", wanIface)
	subTitleRight := "RFC 1624"
	subBoxStr := renderStyledBtopBox(matrixW, subBoxH, styleBorder, styleTab, []string{subTitleLeft}, "", subTitleRight, "", "", subBody)
	subLines := strings.Split(subBoxStr, "\n")

	subPadTop := (innerH - len(subLines)) / 2
	if subPadTop < 0 {
		subPadTop = 0
	}

	// Build centered divider label on mid row of Braille graph like "total─▲▼─gpu-totals"
	mid := graphH / 2
	midLabel := styleMuted.Render("clamp") + styleGood.Render("▲") + styleCyan.Render("▼") + styleMuted.Render("dns")
	midLabelW := lipgloss.Width(midLabel)
	midRem := graphSectionW - midLabelW
	midLeft := midRem / 2
	if midLeft < 0 {
		midLeft = 0
	}
	midRight := midRem - midLeft
	if midRight < 0 {
		midRight = 0
	}
	midDivider := styleBorderEbpf.Render(strings.Repeat("─", midLeft)) + midLabel + styleBorderEbpf.Render(strings.Repeat("─", midRight))

	var contentLines []string
	for r := 0; r < innerH; r++ {
		var leftSide string
		if r < graphH {
			if r == mid {
				leftSide = midDivider
			} else if r < mid {
				leftSide = styleGood.Render(brailleLines[r])
			} else {
				leftSide = styleCyan.Render(brailleLines[r])
			}
		} else {
			upStr := fmt.Sprintf("up %s  ·  %s", uptime.Round(time.Second), wanIface)
			leftSide = styleMuted.Render(upStr)
		}
		if padL := graphSectionW - lipgloss.Width(leftSide); padL > 0 {
			leftSide += strings.Repeat(" ", padL)
		}

		rightSide := ""
		sIdx := r - subPadTop
		if sIdx >= 0 && sIdx < len(subLines) {
			rightSide = subLines[sIdx]
		}
		if padR := matrixW - lipgloss.Width(rightSide); padR > 0 {
			rightSide += strings.Repeat(" ", padR)
		}

		contentLines = append(contentLines, leftSide+"  "+rightSide)
	}

	topTabs := []string{"¹ebpf", "tcx", "tls"}
	topRight := fmt.Sprintf("WAN %s", wanIface)
	return renderStyledBtopBox(width, height, styleBorderEbpf, styleTab, topTabs, currTime, topRight, "", "", contentLines)
}

// renderBtopNetBox renders Box 3 in authentic btop ³net layout: full-height dual-color Braille/block graph + rounded floating download/upload legend sub-box.
func renderBtopNetBox(width, height int, modeLabel, ifaceName, ipStr string, useBlocks bool, rxRate, txRate, rxPeak, txPeak, totalRx, totalTx uint64, rxHist, txHist []int) string {
	innerW := width - 4
	innerH := height - 2
	tabs := []string{"³net", modeLabel + ": " + ipStr}
	if innerW < 40 || innerH < 5 {
		return renderStyledBtopBox(width, height, styleBorderNet, styleTabNet, tabs, "", ifaceName, "", "", nil)
	}

	// 1. Rounded floating Legend Sub-Box (matching btop ³net)
	legendW := 31
	if innerW < 54 {
		legendW = 27
	}
	innerLegendW := legendW - 4
	topTitle := "download"
	botTitle := "upload"
	topFill := legendW - 3 - len(topTitle)
	if topFill < 1 {
		topFill = 1
	}
	botFill := legendW - 3 - len(botTitle)
	if botFill < 1 {
		botFill = 1
	}

	topBorder := styleBorderNet.Render("╭─") + styleCyan.Bold(true).Render(topTitle) + styleBorderNet.Render(strings.Repeat("─", topFill)+"╮")
	botBorder := styleBorderNet.Render("╰─") + styleWarn.Bold(true).Render(botTitle) + styleBorderNet.Render(strings.Repeat("─", botFill)+"╯")

	legend := []string{
		topBorder,
		makeLegendRow(innerLegendW, styleBorderNet, styleCyan.Render("▼ "+formatRate(rxRate)), styleMuted.Render("("+formatBits(rxRate)+")")),
		makeLegendRow(innerLegendW, styleBorderNet, styleMuted.Render("▼ Top:"), styleCyan.Render("("+formatBits(rxPeak)+")")),
		makeLegendRow(innerLegendW, styleBorderNet, styleMuted.Render("▼ Total:"), styleHeaderCol.Render(formatBytes(totalRx))),
		styleBorderNet.Render("│") + strings.Repeat(" ", legendW-2) + styleBorderNet.Render("│"),
		makeLegendRow(innerLegendW, styleBorderNet, styleWarn.Render("▲ "+formatRate(txRate)), styleMuted.Render("("+formatBits(txRate)+")")),
		makeLegendRow(innerLegendW, styleBorderNet, styleMuted.Render("▲ Top:"), styleWarn.Render("("+formatBits(txPeak)+")")),
		makeLegendRow(innerLegendW, styleBorderNet, styleMuted.Render("▲ Total:"), styleHeaderCol.Render(formatBytes(totalTx))),
		botBorder,
	}

	// 2. Remaining width for dual-color Braille Waveform
	scaleW := 4
	graphW := innerW - legendW - scaleW - 2
	if graphW < 4 {
		graphW = 4
	}

	maxRx := int(rxPeak / 1024)
	if maxRx <= 0 {
		maxRx = 10
	}
	maxTx := int(txPeak / 1024)
	if maxTx <= 0 {
		maxTx = 10
	}

	var brailleLines []string
	if useBlocks {
		brailleLines = renderBidirectionalBlocks(graphW, innerH, rxHist, txHist, maxRx, maxTx)
	} else {
		brailleLines = renderBidirectionalBraille(graphW, innerH, rxHist, txHist, maxRx, maxTx)
	}

	var contentLines []string
	legendStart := (innerH - len(legend)) / 2
	if legendStart < 0 {
		legendStart = 0
	}

	mid := innerH / 2
	for r := 0; r < innerH; r++ {
		scaleStr := "    "
		if r == 0 {
			scaleStr = fmt.Sprintf("%-4s", formatShortScale(rxPeak))
		} else if r == innerH-1 {
			scaleStr = fmt.Sprintf("%-4s", formatShortScale(txPeak))
		}

		graphStr := brailleLines[r]
		if r < mid {
			graphStr = styleCyan.Render(graphStr)
		} else if r > mid {
			graphStr = styleWarn.Render(graphStr)
		} else {
			graphStr = styleBorderNet.Render(strings.Repeat("┄", graphW))
		}

		legStr := strings.Repeat(" ", legendW)
		if r >= legendStart && r < legendStart+len(legend) {
			legStr = legend[r-legendStart]
		}

		row := fmt.Sprintf("%s %s %s", styleMuted.Render(scaleStr), graphStr, legStr)
		contentLines = append(contentLines, row)
	}

	rightTitle := fmt.Sprintf("sync auto zero ↢b %s n↣", ifaceName)
	return renderStyledBtopBox(width, height, styleBorderNet, styleTabNet, tabs, "", rightTitle, "", "", contentLines)
}

func formatCardTop(title string, width int) string {
	titleW := runewidth.StringWidth(title)
	rem := width - titleW - 5
	if rem < 0 {
		return "┌" + strings.Repeat("─", max(0, width-2)) + "┐"
	}
	return "┌─ " + title + " " + strings.Repeat("─", rem) + "┐"
}

func formatCardLine(content string, width int) string {
	inner := width - 4
	if inner < 0 {
		inner = 0
	}
	str := runewidth.Truncate(content, inner, "…")
	pad := inner - runewidth.StringWidth(str)
	if pad < 0 {
		pad = 0
	}
	return "│ " + str + strings.Repeat(" ", pad) + " │"
}

func formatCardBot(width int) string {
	return "└" + strings.Repeat("─", max(0, width-2)) + "┘"
}

// renderHotspotBox renders Box 2 in authentic btop ²mem layout: full-width titled hairline sections, Braille lease meters, and ASCII routing art.
func renderHotspotBox(width, height int, cfg Config, clientsCount int) string {
	innerW := width - 4
	innerH := height - 2
	tabs := []string{"²hotspot", "ap0"}
	if cfg.VPNActive {
		tabs = append(tabs, "vpn")
	}

	if innerW < 30 || innerH < 4 {
		return renderStyledBtopBox(width, height, styleBorderAP, styleTabAP, tabs, "", "", "", "", nil)
	}

	apGateway := cfg.APGateway
	if apGateway == "" {
		apGateway = "10.42.0.1"
	}
	apMAC := cfg.APMAC
	if apMAC == "" {
		apMAC = "N/A"
	}
	radioLine := "802.11n HT20"
	if cfg.APChannel > 0 && cfg.APBand != "" {
		radioLine = fmt.Sprintf("Ch %d · %s HT20", cfg.APChannel, cfg.APBand)
	}
	wanTarget := cfg.WANIface
	if cfg.VPNActive && cfg.VPNIface != "" {
		wanTarget = cfg.VPNIface + " (vpn)"
	} else if wanTarget == "" {
		wanTarget = "WAN"
	}

	statusBadge := styleMuted.Render("○ DISABLED")
	hotspotRight := "DISABLED"
	if cfg.HotspotActive {
		if cfg.HotspotHealthy || cfg.SnapshotChan == nil {
			statusBadge = styleGood.Bold(true).Render("● ACTIVE")
			hotspotRight = "HEALTHY"
		} else {
			statusBadge = styleAlert.Render("● DEGRADED")
			hotspotRight = "DEGRADED"
		}
	}

	leasePct := (clientsCount * 100) / 41
	if leasePct > 100 {
		leasePct = 100
	}
	meterW := innerW
	if meterW < 10 {
		meterW = 10
	}
	leaseBar := makeBrailleMeter(clientsCount, 41, meterW, styleGood)
	shieldBar := makeBrailleMeter(1, 1, meterW, styleCyan)
	if !cfg.HotspotActive {
		shieldBar = makeBrailleMeter(0, 1, meterW, styleMuted)
	}

	// Build clean full-width btop ²mem-style rows
	ssidName := cfg.SSID
	if ssidName == "" {
		ssidName = "none"
	}
	topHeaderLeft := styleHeaderCol.Render("SSID: "+ssidName) + "  " + statusBadge
	topHeaderRight := styleGood.Render(apGateway + "/24")
	topPad := innerW - lipgloss.Width(topHeaderLeft) - lipgloss.Width(topHeaderRight)
	if topPad < 1 {
		topPad = 1
	}

	pipelineArt := fmt.Sprintf("  %s %s %s %s %s %s %s",
		styleGood.Bold(true).Render("ap0"),
		styleMuted.Render("══►"),
		styleCyan.Render("[DNAT :53]"),
		styleMuted.Render("══►"),
		styleWarn.Render("[MASQ]"),
		styleMuted.Render("══►"),
		styleAccent.Bold(true).Render(wanTarget),
	)

	lines := []string{
		topHeaderLeft + strings.Repeat(" ", topPad) + topHeaderRight,
		makeHairlineDivider(innerW, styleBorderAP, styleTabAP, "Wi-Fi AP (ap0)", radioLine),
		fmt.Sprintf("  %s %-18s  %s %s", styleMuted.Render("MAC:"), styleHeaderCol.Render(apMAC), styleMuted.Render("Isolate:"), styleGood.Render("ap_isolate=1")),
		makeHairlineDivider(innerW, styleBorderAP, styleTabAP, fmt.Sprintf("DHCP Pool (%d%%)", leasePct), fmt.Sprintf("%d/41 leases", clientsCount)),
		leaseBar,
		makeHairlineDivider(innerW, styleBorderAP, styleTabAP, "NAT & Firewall Pipeline", "INPUT DROP · IPv6 DROP"),
		pipelineArt,
		shieldBar,
	}

	// Vertically center if extra height is available
	var contentLines []string
	padTop := (innerH - len(lines)) / 2
	if padTop < 0 {
		padTop = 0
	}
	for r := 0; r < padTop; r++ {
		contentLines = append(contentLines, "")
	}
	contentLines = append(contentLines, lines...)

	return renderStyledBtopBox(width, height, styleBorderAP, styleTabAP, tabs, "", hotspotRight, "", "", contentLines)
}

// View renders full-screen grid matching btop layout.
func (m Model) View() string {
	if m.quitting {
		if m.cfg.IsRemoteClient {
			return "Detached from routerd daemon. Daemon is still active in background.\n"
		}
		return "Shutting down routerd cleanly...\n"
	}

	totalW := m.width
	totalH := m.height
	if totalW < 80 {
		totalW = 80
	}
	if totalH < 24 {
		totalH = 24
	}

	if m.overlay != overlayNone {
		switch m.overlay {
		case overlayMainMenu:
			return m.renderMainMenuOverlay(totalW, totalH)
		case overlayOptions:
			return m.renderOptionsOverlay(totalW, totalH)
		case overlayHelp:
			return m.renderHelpOverlay(totalW, totalH)
		}
	}

	uptime := time.Since(m.startTime).Round(time.Second)
	currTime := time.Now().Format("15:04:05")

	// ==========================================
	// 1. TOP BOX: [¹ebpf-tcx] [tls-telemetry]
	// ==========================================
	topHeight := int(float64(totalH) * 0.34)
	if topHeight < 11 {
		topHeight = 11
	}

	topBoxStr := renderEbpfBox(totalW, topHeight, currTime, uptime, m.cfg, m.useBlockGraph,
		m.clampRate, m.peakClampRate, m.totalClampCount, m.clampHistory,
		m.dnsRate, m.peakDNSRate, m.totalDNSCount, m.avgDNSLatency, m.dnsHistory,
		m.helloRate, m.totalHelloCount, m.totalDropCount)

	// ==========================================
	// 2. BOTTOM SECTION: TWO-COLUMN GRID
	// ==========================================
	bottomH := totalH - topHeight - 1
	leftW := int(float64(totalW) * 0.44)
	if leftW < 38 {
		leftW = 38
	}
	rightW := totalW - leftW

	// --- 2A. BOX 2: [²hotspot] [nat-firewall] (Top Left) ---
	box2H := int(float64(bottomH) * 0.50)
	box2Str := renderHotspotBox(leftW, box2H, m.cfg, len(m.clients))

	// --- 2B. BOX 3: [³net] (Bottom Left - Authentic btop Net Panel WAN / LAN) ---
	box3H := bottomH - box2H
	var netModeLabel string
	var netIface string
	var netIP string
	var netRxRate, netTxRate, netRxPeak, netTxPeak, netTotalRx, netTotalTx uint64
	var netRxHist, netTxHist []int

	if m.netModeIdx == 1 && m.cfg.HotspotActive {
		netModeLabel = "LAN"
		netIface = "ap0"
		netIP = m.cfg.APGateway
		if netIP == "" {
			netIP = "10.42.0.1"
		}
		netRxRate = m.apRxRate
		netTxRate = m.apTxRate
		netRxPeak = m.apRxPeak
		netTxPeak = m.apTxPeak
		netTotalRx = m.totalApRx
		netTotalTx = m.totalApTx
		netRxHist = m.apRxHistory
		netTxHist = m.apTxHistory
	} else {
		netModeLabel = "WAN"
		netIface = m.cfg.WANIface
		netIP = m.cfg.WANIP
		if netIP == "" {
			netIP = "N/A"
		}
		netRxRate = m.rxRate
		netTxRate = m.txRate
		netRxPeak = m.rxPeak
		netTxPeak = m.txPeak
		netTotalRx = m.totalRx
		netTotalTx = m.totalTx
		netRxHist = m.rxHistory
		netTxHist = m.txHistory
	}

	box3Str := renderBtopNetBox(leftW, box3H, netModeLabel, netIface, netIP, m.useBlockGraph,
		netRxRate, netTxRate, netRxPeak, netTxPeak, netTotalRx, netTotalTx, netRxHist, netTxHist)

	leftCol := lipgloss.JoinVertical(lipgloss.Left, box2Str, box3Str)

	// --- 2C. BOX 4: [⁴stations] [filter] [pause] (Right Column, Full Height, btop ⁴proc style) ---
	activeTabLabel := "1:all"
	switch m.feedFilterMode {
	case 1:
		activeTabLabel = "2:dns"
	case 2:
		activeTabLabel = "3:proc"
	case 3:
		activeTabLabel = "4:blk"
	}
	box4Tabs := []string{"⁴stations", activeTabLabel}
	if m.feedPaused {
		box4Tabs = append(box4Tabs, "PAUSED")
	}
	if m.searchQuery != "" || m.searchActive {
		box4Tabs = append(box4Tabs, "filter")
	}
	box4Right := fmt.Sprintf("Clients: %d", len(m.clients))

	var box4Lines []string
	box4InnerW := rightW - 4

	// Client Table Header (adaptive to column width)
	hostW := 14
	if box4InnerW < 72 {
		hostW = 10
	}
	headerLine := styleHeaderCol.Render(fmt.Sprintf("  %-*s %-15s %-9s %-9s %-10s",
		hostW, "HOSTNAME", "IP ADDRESS", "SIGNAL", "TRAFFIC", "SPEED/STATE"))
	box4Lines = append(box4Lines, headerLine)
	box4Lines = append(box4Lines, styleMuted.Render(strings.Repeat("─", box4InnerW)))

	// Client rows with arrow selection, traffic bytes, and block status
	maxClientRows := 5
	if len(m.clients) == 0 {
		box4Lines = append(box4Lines, styleMuted.Render("  No active wireless stations connected yet."))
	} else {
		if m.selectedIdx < 0 {
			m.selectedIdx = 0
		}
		if m.selectedIdx >= len(m.clients) {
			m.selectedIdx = len(m.clients) - 1
		}

		startClientIdx := 0
		if m.selectedIdx >= maxClientRows {
			startClientIdx = m.selectedIdx - maxClientRows + 1
		}
		endClientIdx := startClientIdx + maxClientRows
		if endClientIdx > len(m.clients) {
			endClientIdx = len(m.clients)
		}

		for i := startClientIdx; i < endClientIdx; i++ {
			c := m.clients[i]
			prefix := "  "
			isSelected := (i == m.selectedIdx && m.focusPane == 0)
			if isSelected {
				prefix = "▸ "
			}
			trafficStr := formatBytes(c.RxBytes + c.TxBytes)
			stateStr := runewidth.Truncate(c.TxBitrate, 10, "")
			if c.Blocked {
				stateStr = "[BLOCKED]"
			} else if m.filterClientIP == c.IP {
				stateStr = "[FILTER]"
			}

			rawLine := fmt.Sprintf("%s%-*s %-15s %-9s %-9s %-10s",
				prefix,
				hostW,
				runewidth.Truncate(c.Hostname, hostW, "…"),
				c.IP,
				c.Signal,
				trafficStr,
				stateStr,
			)
			if isSelected {
				if pad := box4InnerW - lipgloss.Width(rawLine); pad > 0 {
					rawLine += strings.Repeat(" ", pad)
				}
				box4Lines = append(box4Lines, styleSelectedRow.Render(rawLine))
			} else if c.Blocked {
				box4Lines = append(box4Lines, styleAlert.Render(rawLine))
			} else {
				box4Lines = append(box4Lines, rawLine)
			}
		}
	}

	// Separator / Status banner to Live Feed
	if m.statusMsg != "" {
		box4Lines = append(box4Lines, styleWarn.Render("  "+m.statusMsg))
	} else {
		box4Lines = append(box4Lines, "")
	}

	// Filter logs by feed mode (All / DNS / SOCK / Blocked), client IP, and search query
	displayLogs := m.filteredLogs()
	if len(displayLogs) == 0 && (m.filterClientIP != "" || m.feedFilterMode != 0 || m.searchQuery != "") {
		displayLogs = append(displayLogs, "No matching activity recorded yet.")
	}

	// Clamp selectedLogIdx to displayLogs boundaries
	if m.selectedLogIdx < 0 {
		m.selectedLogIdx = 0
	}
	if len(displayLogs) > 0 && m.selectedLogIdx >= len(displayLogs) {
		m.selectedLogIdx = len(displayLogs) - 1
	}

	totalLogs := len(displayLogs)
	currentLogNum := m.selectedLogIdx + 1
	if totalLogs == 0 {
		currentLogNum = 0
	}

	modeTag := "ALL"
	switch m.feedFilterMode {
	case 1:
		modeTag = "DNS"
	case 2:
		modeTag = "PROC"
	case 3:
		modeTag = "BLOCKED"
	}

	pauseTag := ""
	if m.feedPaused {
		pauseTag = " · PAUSED"
	}
	searchTag := ""
	if m.searchActive {
		searchTag = fmt.Sprintf(" · /%s_", m.searchQuery)
	} else if m.searchQuery != "" {
		searchTag = fmt.Sprintf(" · /%s", m.searchQuery)
	}

	filterLabel := fmt.Sprintf("LIVE FEED [%s%s%s]", modeTag, pauseTag, searchTag)
	if m.focusPane == 1 {
		if m.filterClientIP != "" {
			filterLabel = fmt.Sprintf("LIVE FEED [FILTERED: %s · %s · SELECTOR %d/%d%s%s]", m.filterClientIP, modeTag, currentLogNum, totalLogs, pauseTag, searchTag)
		} else {
			filterLabel = fmt.Sprintf("LIVE FEED [ACTIVE · %s · SELECTOR %d/%d%s%s]", modeTag, currentLogNum, totalLogs, pauseTag, searchTag)
		}
	} else if m.filterClientIP != "" {
		filterLabel = fmt.Sprintf("LIVE FEED [FILTERED: %s · %s · %d items%s%s]", m.filterClientIP, modeTag, totalLogs, pauseTag, searchTag)
	}
	box4Lines = append(box4Lines, styleTabFeed.Render(filterLabel))
	box4Lines = append(box4Lines, styleMuted.Render(strings.Repeat("─", box4InnerW)))

	// Live Logs with btop-style SELECTOR BAR & VERTICAL SCROLLBAR (↑ █ ↓)
	remainingLogRows := (box4H_rows(bottomH)) - len(box4Lines)
	if remainingLogRows > 0 {
		if m.selectedLogIdx < m.logViewportStart {
			m.logViewportStart = m.selectedLogIdx
		}
		if m.selectedLogIdx >= m.logViewportStart+remainingLogRows {
			m.logViewportStart = m.selectedLogIdx - remainingLogRows + 1
		}
		maxStart := len(displayLogs) - remainingLogRows
		if maxStart < 0 {
			maxStart = 0
		}
		if m.logViewportStart > maxStart {
			m.logViewportStart = maxStart
		}
		if m.logViewportStart < 0 {
			m.logViewportStart = 0
		}

		// Compute proportional btop scrollbar thumb position
		trackRows := remainingLogRows - 2
		thumbStart, thumbSize := 0, 0
		if trackRows > 0 && len(displayLogs) > 0 {
			thumbSize = max(1, (trackRows*remainingLogRows)/max(len(displayLogs), remainingLogRows))
			if maxStart > 0 {
				thumbStart = (m.logViewportStart * (trackRows - thumbSize)) / maxStart
			}
		}

		logContentW := box4InnerW - 2 // reserve 2 chars on right for " " + scrollbar glyph
		if logContentW < 10 {
			logContentW = 10
		}

		for row := 0; row < remainingLogRows; row++ {
			idx := m.logViewportStart + row
			var lineStr string
			if idx < len(displayLogs) {
				raw := displayLogs[idx]
				isSelected := (idx == m.selectedLogIdx && m.focusPane == 1)
				if isSelected {
					plain := runewidth.Truncate("▸ "+raw, logContentW, "…")
					if pad := logContentW - lipgloss.Width(plain); pad > 0 {
						plain += strings.Repeat(" ", pad)
					}
					lineStr = styleSelectedRow.Render(plain)
				} else {
					truncated := runewidth.Truncate(raw, logContentW-2, "…")
					colored := "  " + colorizeLogLine(truncated)
					if pad := logContentW - lipgloss.Width(colored); pad > 0 {
						colored += strings.Repeat(" ", pad)
					}
					lineStr = colored
				}
			} else {
				lineStr = strings.Repeat(" ", logContentW)
			}

			// Right-edge btop scrollbar glyph
			var sbGlyph string
			switch {
			case row == 0:
				sbGlyph = styleTabFeed.Render("↑")
			case row == remainingLogRows-1:
				sbGlyph = styleTabFeed.Render("↓")
			default:
				trackIdx := row - 1
				if trackIdx >= thumbStart && trackIdx < thumbStart+thumbSize {
					sbGlyph = styleTabFeed.Render("█")
				} else {
					sbGlyph = styleMuted.Render("│")
				}
			}
			box4Lines = append(box4Lines, lineStr+" "+sbGlyph)
		}
	}

	box4BottomLeft := "↑↓ select  ↵ filter  K kick  X block"
	if m.focusPane == 1 {
		box4BottomLeft = "↑↓ scroll  B sinkhole  / search  Space pause"
	}
	box4BottomRight := fmt.Sprintf("%d/%d", currentLogNum, totalLogs)
	box4Str := renderStyledBtopBox(rightW, bottomH, styleBorderFeed, styleTabFeed, box4Tabs, "", box4Right, box4BottomLeft, box4BottomRight, box4Lines)

	// Join Left and Right Columns
	bottomSection := lipgloss.JoinHorizontal(lipgloss.Top, leftCol, box4Str)

	// 3. FOOTER LINE (single line, exact width, never wraps)
	quitAction := "quit"
	if m.cfg.IsRemoteClient {
		quitAction = "detach"
	}
	footerMsg := fmt.Sprintf("Esc menu   o options   ? help   tab focus   1-4 mode   / search   Space pause   b/n net   q %s", quitAction)
	footerMsg = runewidth.Truncate(footerMsg, totalW, "…")
	footerStyle := lipgloss.NewStyle().
		Faint(true).
		Width(totalW).
		Align(lipgloss.Center)
	footer := footerStyle.Render(footerMsg)

	return lipgloss.JoinVertical(lipgloss.Left, topBoxStr, bottomSection, footer)
}

func box4H_rows(totalH int) int {
	return totalH - 2
}
