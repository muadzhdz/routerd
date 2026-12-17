package dashboard

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type overlayMode int

const (
	overlayNone overlayMode = iota
	overlayMainMenu
	overlayOptions
	overlayHelp
)

type menuAnimMsg time.Time

func menuAnimCmd() tea.Cmd {
	return tea.Tick(140*time.Millisecond, func(t time.Time) tea.Msg {
		return menuAnimMsg(t)
	})
}

var routerdLogoLines = []string{
	` ██████╗  ██████╗ ██╗   ██╗████████╗███████╗██████╗ ██████╗ `,
	` ██╔══██╗██╔═══██╗██║   ██║╚══██╔══╝██╔════╝██╔══██╗██╔══██╗`,
	` ██████╔╝██║   ██║██║   ██║   ██║   █████╗  ██████╔╝██║  ██║`,
	` ██╔══██╗██║   ██║██║   ██║   ██║   ██╔══╝  ██╔══██╗██║  ██║`,
	` ██║  ██║╚██████╔╝╚██████╔╝   ██║   ███████╗██║  ██║██████╔╝`,
	` ╚═╝  ╚═╝ ╚═════╝  ╚═════╝    ╚═╝   ╚══════╝╚═╝  ╚═╝╚═════╝ `,
}

// Electric Cyan -> Cobalt Blue vertical gradient (ANSI 16-color adaptive palette).
var logoGradientColors = []string{"14", "14", "6", "6", "12", "4"}

var (
	styleMenuBorder  = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	styleMenuAccent  = lipgloss.NewStyle().Foreground(lipgloss.Color("14")).Bold(true)
	styleMenuSelect  = lipgloss.NewStyle().Background(lipgloss.Color("6")).Foreground(lipgloss.Color("0")).Bold(true)
	styleMenuVersion = lipgloss.NewStyle().Foreground(lipgloss.Color("7")).Italic(true)
	styleMenuKey     = lipgloss.NewStyle().Foreground(lipgloss.Color("14")).Bold(true)
)

func renderLogoBanner(version string, frame int, maxW int) []string {
	if version == "" {
		version = "dev"
	}
	logoW := lipgloss.Width(routerdLogoLines[0])
	if maxW < logoW {
		// Compact fallback for narrow terminals
		title := styleMenuAccent.Render("ROUTERD") + " " + styleMenuVersion.Render(version)
		return []string{centerLine(title, maxW)}
	}

	var out []string
	shimmerPos := (frame * 3) % (logoW + 12)
	for i, line := range routerdLogoLines {
		baseColor := logoGradientColors[i%len(logoGradientColors)]
		baseStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(baseColor)).Bold(true)
		shimmerStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("15")).Bold(true)

		runes := []rune(line)
		var sb strings.Builder
		for col, ch := range runes {
			if ch == ' ' {
				sb.WriteRune(' ')
				continue
			}
			dist := col - (shimmerPos - i*2)
			if dist >= 0 && dist <= 2 {
				sb.WriteString(shimmerStyle.Render(string(ch)))
			} else {
				sb.WriteString(baseStyle.Render(string(ch)))
			}
		}
		out = append(out, centerLine(sb.String(), maxW))
	}

	// Right-aligned italic version tucked cleanly under logo (like btop++ v1.4.8)
	verPad := logoW - len(version) - 2
	if verPad < 0 {
		verPad = 0
	}
	verLine := strings.Repeat(" ", verPad) + styleMenuVersion.Render(version) + "  "
	out = append(out, centerLine(verLine, maxW))
	return out
}

func centerLine(s string, width int) string {
	w := lipgloss.Width(s)
	if w >= width {
		return ansi.Truncate(s, width, "…")
	}
	left := (width - w) / 2
	right := width - w - left
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", right)
}

func renderASCIIButton(label string, selected bool) []string {
	var art []string
	switch label {
	case "OPTIONS":
		art = []string{
			` ╔═╗╔═╗╔╦╗╦╔═╗╔╗╔╔═╗ `,
			` ║ ║╠═╝ ║ ║║ ║║║║╚═╗ `,
			` ╚═╝╩   ╩ ╩╚═╝╝╚╝╚═╝ `,
		}
	case "HELP":
		art = []string{
			` ╦ ╦╔═╗╦  ╔═╗ `,
			` ╠═╣║╣ ║  ╠═╝ `,
			` ╩ ╩╚═╝╩═╝╩   `,
		}
	case "DETACH":
		art = []string{
			` ╔╦╗╔═╗╔╦╗╔═╗╔═╗╦ ╦ `,
			`  ║║║╣  ║ ╠═╣║  ╠═╣ `,
			` ═╩╝╚═╝ ╩ ╩ ╩╚═╝╩ ╩ `,
		}
	default: // QUIT
		art = []string{
			` ╔═╗ ╦ ╦╦╔╦╗ `,
			` ║═╬╗║ ║║ ║  `,
			` ╚═╝╚╚═╝╩ ╩  `,
		}
	}

	style := styleMuted
	if selected {
		style = styleMenuAccent
	}
	out := make([]string, len(art))
	for i, l := range art {
		if selected {
			out[i] = styleMenuAccent.Render("▸") + style.Render(l) + styleMenuAccent.Render("◂")
		} else {
			out[i] = " " + style.Render(l) + " "
		}
	}
	return out
}

// renderMainMenuOverlay renders Screenshot 1: centered logo + OPTIONS / HELP / QUIT ASCII buttons.
func (m Model) renderMainMenuOverlay(totalW, totalH int) string {
	var body []string
	body = append(body, renderLogoBanner(m.cfg.Version, m.menuAnimFrame, totalW)...)
	body = append(body, "")

	quitLabel := "QUIT"
	if m.cfg.IsRemoteClient {
		quitLabel = "DETACH"
	}
	items := []string{"OPTIONS", "HELP", quitLabel}
	for idx, label := range items {
		btnLines := renderASCIIButton(label, idx == m.menuCursor)
		for _, bl := range btnLines {
			body = append(body, centerLine(bl, totalW))
		}
		if idx < len(items)-1 {
			body = append(body, "")
		}
	}

	body = append(body, "")
	hint := styleMuted.Render("↑/↓ select   ↵ open   Esc return to dashboard")
	body = append(body, centerLine(hint, totalW))

	return fitOverlayCanvas(body, totalW, totalH)
}

func (m *Model) toggleXDPPort(port uint16) {
	if m.portBlocked == nil {
		m.portBlocked = make(map[uint16]bool)
	}
	currentlyBlocked := m.portBlocked[port]
	action := "block"
	if currentlyBlocked {
		action = "unblock"
	}
	portStr := fmt.Sprintf("%d", port)
	if m.cfg.ActionFunc != nil {
		out, err := m.cfg.ActionFunc("ports", action, portStr)
		if err != nil {
			m.statusMsg = err.Error()
			return
		}
		m.statusMsg = out
	} else {
		m.statusMsg = fmt.Sprintf("Port %d set to %s", port, action)
	}
	m.portBlocked[port] = !currentlyBlocked
}

func (m Model) portStateLabel(port uint16) string {
	if m.portBlocked != nil && m.portBlocked[port] {
		return "BLOCKED"
	}
	return "OPEN"
}

type optionItem struct {
	name  string
	value string
	desc  string
	key   string
}

func (m Model) optionsForTab(tab int) []optionItem {
	switch tab {
	case 0: // general
		graphSym := "braille"
		if m.useBlockGraph {
			graphSym = "blocks"
		}
		autoScroll := "True"
		if m.feedPaused {
			autoScroll = "False"
		}
		feedMode := []string{"ALL", "DNS", "PROC", "BLOCKED"}[m.feedFilterMode%4]
		return []optionItem{
			{
				key:   "graph_symbol",
				name:  "Graph symbol",
				value: graphSym,
				desc:  "Select waveform rendering style for eBPF and Network panels.\n\n\"braille\" uses high-resolution Unicode Braille dots.\n\"blocks\" uses solid vertical block sparklines.",
			},
			{
				key:   "feed_buffer",
				name:  "Feed buffer size",
				value: fmt.Sprintf("%d", m.maxLogs),
				desc:  "Maximum number of live DNS and kernel process events kept in memory.\n\nCycle between 200, 500, and 1000 entries.",
			},
			{
				key:   "auto_scroll",
				name:  "Live feed auto-scroll",
				value: autoScroll,
				desc:  "Automatically follow newest incoming DNS and kernel socket events.\n\nSet to False (or press Space) to freeze the feed while inspecting entries.",
			},
			{
				key:   "feed_mode",
				name:  "Default feed filter",
				value: feedMode,
				desc:  "Filter which event stream is visible in the Live Feed pane.\n\nOptions: ALL, DNS, PROC, or BLOCKED (sinkholed domains only).",
			},
		}
	case 1: // ebpf
		xdp := m.cfg.XDPStatus
		if xdp == "" {
			xdp = "DISABLED"
		}
		return []optionItem{
			{
				key:   "xdp_mode",
				name:  "XDP attach mode",
				value: xdp,
				desc:  "Current kernel XDP attachment mode reported by pkg/engine.\n\nWired interfaces attach GENERIC mode automatically; physical wireless interfaces skip XDP in auto mode to avoid link flapping.",
			},
			{
				key:   "tcx_mss",
				name:  "TCX TCP MSS clamp",
				value: "1360 bytes",
				desc:  "In-kernel TCX ingress clamps SYN/SYN-ACK TCP MSS to 1360 bytes using RFC 1624 incremental checksum updates to prevent PMTU blackholes.",
			},
			{
				key:   "port_8080",
				name:  "XDP block TCP 8080",
				value: m.portStateLabel(8080),
				desc:  "Press Enter or Left/Right to toggle TCP port 8080 (BLOCKED / OPEN) in the live kernel eBPF blocked_ports hash map via Unix socket IPC.",
			},
			{
				key:   "port_445",
				name:  "XDP block TCP 445",
				value: m.portStateLabel(445),
				desc:  "Press Enter or Left/Right to toggle SMB TCP port 445 (BLOCKED / OPEN) in the live kernel eBPF blocked_ports hash map via Unix socket IPC.",
			},
		}
	case 2: // dns
		dnsState := "ACTIVE (UDP+TCP)"
		if !m.cfg.DNSActive && m.cfg.SnapshotChan == nil {
			dnsState = "INACTIVE"
		}
		up := m.cfg.DNSUpstreams
		if up == "" {
			up = "Cloudflare / Google / Quad9 (DoH + DoT)"
		}
		return []optionItem{
			{
				key:   "dns_state",
				name:  "DNS listener",
				value: dnsState,
				desc:  "Explicitly bound to 127.0.0.1:53 (and 10.42.0.1:53 when hotspot is active) on both UDP and TCP with a 256-worker concurrency semaphore.",
			},
			{
				key:   "dns_rules",
				name:  "Blocklist rules",
				value: fmt.Sprintf("%d domains", m.cfg.DNSRules),
				desc:  "In-memory O(1) domain and subdomain suffix sinkhole returning 0.0.0.0 (A) or :: (AAAA).\n\nPress B on any DNS row in Live Feed to sinkhole a domain immediately.",
			},
			{
				key:   "dns_upstreams",
				name:  "Encrypted upstreams",
				value: fmt.Sprintf("%d configured", len(strings.Split(up, ","))),
				desc:  "Sequential DoH (RFC 8484) and DoT (RFC 7858) failover endpoints:\n\n" + up,
			},
		}
	default: // hotspot
		apState := "DISABLED"
		if m.cfg.HotspotActive {
			apState = "ACTIVE"
			if !m.cfg.HotspotHealthy && m.cfg.SnapshotChan != nil {
				apState = "DEGRADED"
			}
		}
		radio := "N/A"
		if m.cfg.APChannel > 0 && m.cfg.APBand != "" {
			radio = fmt.Sprintf("Ch %d · %s HT20", m.cfg.APChannel, m.cfg.APBand)
		}
		return []optionItem{
			{
				key:   "ap_state",
				name:  "Virtual AP (ap0)",
				value: apState,
				desc:  fmt.Sprintf("SSID: %s\nGateway: %s/24\nMAC: %s\n\nManaged by hostapd + supervised dnsmasq DHCP with LIFO rollback.", m.cfg.SSID, m.cfg.APGateway, m.cfg.APMAC),
			},
			{
				key:   "ap_radio",
				name:  "Radio frequency",
				value: radio,
				desc:  "Synchronized automatically to the physical parent wireless card channel so WAN and virtual AP operate concurrently on one radio.",
			},
			{
				key:   "ap_fw",
				name:  "Host INPUT firewall",
				value: "INPUT DROP",
				desc:  "Zero-trust AP host policy: permits only ESTABLISHED flows, DHCP (UDP 67/68), and DNS (UDP/TCP 53). All other client traffic to the host is dropped, plus IPv6 forwarding drop.",
			},
		}
	}
}

// renderOptionsOverlay renders Screenshot 2: logo + 2-column tabbed Options modal.
func (m Model) renderOptionsOverlay(totalW, totalH int) string {
	var canvas []string
	logo := renderLogoBanner(m.cfg.Version, m.menuAnimFrame, totalW)
	canvas = append(canvas, logo...)

	boxW := min(totalW-4, 92)
	if boxW < 56 {
		boxW = totalW - 2
	}
	boxH := totalH - len(logo) - 1
	if boxH < 12 {
		boxH = 12
	}

	tabNames := []string{"general", "²ebpf", "³dns", "⁴hotspot"}
	var tabBarParts []string
	for i, name := range tabNames {
		if i == m.optTab {
			tabBarParts = append(tabBarParts, styleMenuAccent.Render("["+name+"]"))
		} else {
			tabBarParts = append(tabBarParts, styleMuted.Render(" "+name+" "))
		}
	}
	tabBar := centerLine(strings.Join(tabBarParts, "    "), boxW-4)

	items := m.optionsForTab(m.optTab)
	if m.optCursor >= len(items) {
		m.optCursor = max(0, len(items)-1)
	}

	innerW := boxW - 4
	leftW := int(float64(innerW) * 0.42)
	if leftW < 24 {
		leftW = 24
	}
	rightW := innerW - leftW - 3
	if rightW < 20 {
		rightW = 20
	}

	var leftLines []string
	for i, it := range items {
		isSel := i == m.optCursor
		title := centerLine(it.name, leftW)
		val := centerLine(it.value, leftW)
		if isSel {
			val = centerLine("←  "+it.value+"  →", leftW)
			leftLines = append(leftLines, styleMenuSelect.Render(title))
			leftLines = append(leftLines, styleMenuSelect.Render(val))
		} else {
			leftLines = append(leftLines, styleHeaderCol.Render(title))
			leftLines = append(leftLines, styleMuted.Render(val))
		}
		leftLines = append(leftLines, "")
	}

	var rightLines []string
	if len(items) > 0 {
		sel := items[m.optCursor]
		rightLines = append(rightLines, styleMenuAccent.Render(sel.name))
		rightLines = append(rightLines, "")
		for _, para := range strings.Split(sel.desc, "\n") {
			rightLines = append(rightLines, wrapText(para, rightW)...)
		}
		if m.statusMsg != "" {
			rightLines = append(rightLines, "", styleGood.Render("Status: "+m.statusMsg))
		}
	}

	var boxBody []string
	boxBody = append(boxBody, tabBar)
	boxBody = append(boxBody, styleMenuBorder.Render(strings.Repeat("─", innerW)))

	bodyRows := boxH - 4
	for r := 0; r < bodyRows; r++ {
		l := ""
		if r < len(leftLines) {
			l = leftLines[r]
		}
		if pad := leftW - lipgloss.Width(l); pad > 0 {
			l += strings.Repeat(" ", pad)
		}
		rg := ""
		if r < len(rightLines) {
			rg = rightLines[r]
		}
		if pad := rightW - lipgloss.Width(rg); pad > 0 {
			rg += strings.Repeat(" ", pad)
		}
		boxBody = append(boxBody, l+styleMenuBorder.Render(" │ ")+rg)
	}

	boxStr := renderStyledBtopBox(boxW, boxH, styleMenuBorder, styleMenuAccent, []string{"tab→"}, "", "Esc back", "↑↓ select  ←→/↵ toggle  Tab category", "", boxBody)
	for _, bl := range strings.Split(boxStr, "\n") {
		canvas = append(canvas, centerLine(bl, totalW))
	}

	return fitOverlayCanvas(canvas, totalW, totalH)
}

var helpEntries = [][2]string{
	{"Esc", "Open main menu (or clear active filter/search first)"},
	{"o, F2", "Open Options modal directly"},
	{"?, F1", "Open this Help window directly"},
	{"Tab", "Switch focus between Stations and Live Feed"},
	{"Up, Down, j, k", "Move selection cursor up or down"},
	{"PgUp, PgDn", "Scroll Live Feed or Help window by page"},
	{"g, Home", "Jump to oldest entry"},
	{"G, End", "Jump to latest entry"},
	{"Enter", "Filter Live Feed by selected wireless station IP"},
	{"1 / 2 / 3 / 4", "Filter Live Feed: 1=All, 2=DNS, 3=Proc, 4=Blocked"},
	{"/", "Live inline text search in Live Feed"},
	{"Space", "Pause or resume Live Feed auto-scroll"},
	{"K (Stations)", "Kick selected Wi-Fi station from ap0 via IPC"},
	{"X (Stations)", "Block or unblock selected client MAC via iptables"},
	{"B (Live Feed)", "Instantly sinkhole domain from selected DNS entry"},
	{"b, n", "Switch Network panel between WAN and LAN (ap0)"},
	{"c", "Clear Live Feed activity buffer"},
	{"q, Ctrl+C", "Quit standalone mode or detach from daemon"},
}

// renderHelpOverlay renders Screenshot 3: logo + scrollable 2-column Key/Description Help modal.
func (m Model) renderHelpOverlay(totalW, totalH int) string {
	var canvas []string
	logo := renderLogoBanner(m.cfg.Version, m.menuAnimFrame, totalW)
	canvas = append(canvas, logo...)

	boxW := min(totalW-4, 86)
	if boxW < 54 {
		boxW = totalW - 2
	}
	boxH := totalH - len(logo) - 1
	if boxH < 10 {
		boxH = 10
	}

	innerW := boxW - 4
	rowsAvail := boxH - 5 // header + divider + footer link
	if rowsAvail < 4 {
		rowsAvail = 4
	}
	totalPages := (len(helpEntries) + rowsAvail - 1) / rowsAvail
	if totalPages < 1 {
		totalPages = 1
	}
	maxScroll := max(0, len(helpEntries)-rowsAvail)
	scroll := m.helpScroll
	if scroll > maxScroll {
		scroll = maxScroll
	}
	if scroll < 0 {
		scroll = 0
	}
	curPage := (scroll / rowsAvail) + 1
	if curPage > totalPages {
		curPage = totalPages
	}

	keyColW := 18
	descColW := innerW - keyColW - 2
	if descColW < 20 {
		descColW = 20
	}

	var boxBody []string
	boxBody = append(boxBody, styleHeaderCol.Render(fmt.Sprintf("%*s  %s", keyColW, "Key:", "Description:")))
	boxBody = append(boxBody, styleMenuBorder.Render(strings.Repeat("─", innerW)))

	endIdx := min(len(helpEntries), scroll+rowsAvail)
	for i := scroll; i < endIdx; i++ {
		k := styleMenuKey.Render(fmt.Sprintf("%*s", keyColW, helpEntries[i][0]))
		d := ansi.Truncate(helpEntries[i][1], descColW, "…")
		boxBody = append(boxBody, k+"  "+d)
	}
	for len(boxBody) < boxH-3 {
		boxBody = append(boxBody, "")
	}
	boxBody = append(boxBody, centerLine(styleMuted.Render("https://github.com/muadzhdz/routerd"), innerW))

	pageLabel := fmt.Sprintf("↑ page %d/%d ↓", curPage, totalPages)
	boxStr := renderStyledBtopBox(boxW, boxH, styleMenuBorder, styleMenuAccent, []string{"help"}, "", "Esc back", pageLabel, "", boxBody)
	for _, bl := range strings.Split(boxStr, "\n") {
		canvas = append(canvas, centerLine(bl, totalW))
	}

	return fitOverlayCanvas(canvas, totalW, totalH)
}

func fitOverlayCanvas(lines []string, totalW, totalH int) string {
	// Vertically center if shorter than totalH, or clip cleanly to exact totalH lines
	if len(lines) < totalH {
		padTop := (totalH - len(lines)) / 2
		padded := make([]string, 0, totalH)
		empty := strings.Repeat(" ", totalW)
		for i := 0; i < padTop; i++ {
			padded = append(padded, empty)
		}
		padded = append(padded, lines...)
		for len(padded) < totalH {
			padded = append(padded, empty)
		}
		lines = padded
	} else if len(lines) > totalH {
		lines = lines[:totalH]
	}

	for i, l := range lines {
		if lipgloss.Width(l) > totalW {
			lines[i] = ansi.Truncate(l, totalW, "…")
		}
	}
	return strings.Join(lines, "\n")
}

func wrapText(s string, maxW int) []string {
	if s == "" || maxW <= 4 {
		return []string{s}
	}
	words := strings.Fields(s)
	if len(words) == 0 {
		return []string{""}
	}
	var lines []string
	cur := words[0]
	for _, w := range words[1:] {
		if len(cur)+1+len(w) <= maxW {
			cur += " " + w
		} else {
			lines = append(lines, cur)
			cur = w
		}
	}
	lines = append(lines, cur)
	return lines
}
