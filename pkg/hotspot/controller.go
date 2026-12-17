package hotspot

import (
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	defaultSubnet    = "10.42.0.0/24"
	defaultIP        = "10.42.0.1"
	defaultInterface = "ap0"
	defaultRunDir    = "/run/routerd"
)

// Config carries configuration for initializing the AP Controller.
type Config struct {
	ParentIface     string
	SSID            string
	Password        string
	GatewayIP       string // Default "10.42.0.1"
	SubnetCIDR      string // Default "10.42.0.0/24"
	APInterface     string // Default "ap0"
	RunDir          string // Default "/run/routerd"
	ClientIsolation bool   // Default true (ap_isolate=1)
}

// Controller manages the lifecycle of hostapd, dnsmasq, and iptables NAT with LIFO rollback.
type Controller struct {
	cfg         Config
	mu          sync.Mutex
	running     bool
	healthy     bool
	channel     int
	hwMode      string
	apMAC       string
	blockedMACs map[string]bool
	cleanups    []func()
	hostapdCmd  *exec.Cmd
	dnsmasqCmd  *exec.Cmd
}

// ValidatePassphrase checks that a WPA2-PSK passphrase meets IEEE 802.11i length rules (8-63 chars).
func ValidatePassphrase(pass string) error {
	if len(pass) < 8 || len(pass) > 63 {
		return fmt.Errorf("invalid Wi-Fi passphrase length (%d): WPA2-PSK requires 8-63 characters", len(pass))
	}
	return nil
}

// Channel returns the active radio channel of the AP interface.
func (c *Controller) Channel() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.channel
}

// Band returns a human-readable band string ("5 GHz" or "2.4 GHz").
func (c *Controller) Band() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hwMode == "a" {
		return "5 GHz"
	}
	if c.hwMode == "g" {
		return "2.4 GHz"
	}
	return ""
}

// APMAC returns the active MAC address assigned to the virtual AP interface.
func (c *Controller) APMAC() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.apMAC
}

// GatewayIP returns the IPv4 gateway address assigned to the virtual AP interface.
func (c *Controller) GatewayIP() string {
	return c.cfg.GatewayIP
}

// NewController creates a new AP Controller instance with default parameters.
func NewController(cfg Config) *Controller {
	if cfg.GatewayIP == "" {
		cfg.GatewayIP = defaultIP
	}
	if cfg.SubnetCIDR == "" {
		cfg.SubnetCIDR = defaultSubnet
	}
	if cfg.APInterface == "" {
		cfg.APInterface = defaultInterface
	}
	if cfg.RunDir == "" {
		cfg.RunDir = defaultRunDir
	}
	return &Controller{
		cfg:         cfg,
		blockedMACs: make(map[string]bool),
	}
}

func (c *Controller) runtimePath(filename string) string {
	runDir := c.cfg.RunDir
	if runDir == "" {
		runDir = defaultRunDir
	}
	if err := os.MkdirAll(runDir, 0755); err == nil {
		return filepath.Join(runDir, filename)
	}
	return filepath.Join("/tmp", "routerd-"+filename)
}

func (c *Controller) addCleanup(fn func()) {
	c.cleanups = append(c.cleanups, fn)
}

func (c *Controller) rollback() {
	for i := len(c.cleanups) - 1; i >= 0; i-- {
		c.cleanups[i]()
	}
	c.cleanups = nil
}

// Start launches Wi-Fi Hotspot, DHCP server, and Stealth NAT with atomic rollback guarantees.
func (c *Controller) Start() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.running {
		return errors.New("AP Controller is already running")
	}

	if err := ValidatePassphrase(c.cfg.Password); err != nil {
		return err
	}
	if c.cfg.Password == "routerd123" {
		log.Println("WARNING: Hotspot is using the default passphrase ('routerd123'). Change PASSWORD in /etc/routerd/routerd.conf.")
	}

	log.Printf("HOTSPOT: Setting up virtual interface [%s] on top of [%s]...", c.cfg.APInterface, c.cfg.ParentIface)

	// 1. Clean up lingering ap0 if present
	_ = exec.Command("iw", "dev", c.cfg.APInterface, "del").Run()

	// 2. Detect channel of parent interface
	ch, hwMode := c.getWifiChannel(c.cfg.ParentIface)
	c.channel = ch
	c.hwMode = hwMode
	log.Printf("HOTSPOT: Radio frequency sync -> Channel %d (Band %s)", ch, hwMode)

	// 3. Create virtual interface ap0 with locally administered MAC
	vmac := c.getVirtualMAC(c.cfg.ParentIface)
	var cmdAdd *exec.Cmd
	if vmac != "" {
		cmdAdd = exec.Command("iw", "dev", c.cfg.ParentIface, "interface", "add", c.cfg.APInterface, "type", "__ap", "addr", vmac)
	} else {
		cmdAdd = exec.Command("iw", "dev", c.cfg.ParentIface, "interface", "add", c.cfg.APInterface, "type", "__ap")
	}
	if out, err := cmdAdd.CombinedOutput(); err != nil {
		cmdFallback := exec.Command("iw", "dev", c.cfg.ParentIface, "interface", "add", c.cfg.APInterface, "type", "__ap")
		if out2, err2 := cmdFallback.CombinedOutput(); err2 != nil {
			return fmt.Errorf("failed to create virtual AP interface: %s / %s (%w)", string(out), string(out2), err2)
		}
	}
	if apIface, err := net.InterfaceByName(c.cfg.APInterface); err == nil && len(apIface.HardwareAddr) == 6 {
		c.apMAC = apIface.HardwareAddr.String()
	} else {
		c.apMAC = vmac
	}
	c.addCleanup(func() {
		_ = exec.Command("iw", "dev", c.cfg.APInterface, "del").Run()
	})

	// 4. Isolate from NetworkManager
	_ = exec.Command("nmcli", "device", "set", c.cfg.APInterface, "managed", "no").Run()
	c.addCleanup(func() {
		_ = exec.Command("nmcli", "device", "set", c.cfg.APInterface, "managed", "yes").Run()
	})

	// 5. Write hostapd configuration
	hostapdConf := c.runtimePath("hostapd.conf")
	hostapdLogPath := c.runtimePath("hostapd.log")
	dnsmasqLeasePath := c.runtimePath("dnsmasq.leases")

	isolateVal := 1
	if !c.cfg.ClientIsolation {
		isolateVal = 0
	}

	confContent := fmt.Sprintf(`interface=%s
driver=nl80211
ssid=%s
hw_mode=%s
channel=%d
ieee80211n=1
wmm_enabled=1
ht_capab=[HT20]
ap_isolate=%d
auth_algs=1
wpa=2
wpa_passphrase=%s
wpa_key_mgmt=WPA-PSK
rsn_pairwise=CCMP
`, c.cfg.APInterface, c.cfg.SSID, hwMode, ch, isolateVal, c.cfg.Password)

	if err := os.WriteFile(hostapdConf, []byte(confContent), 0600); err != nil {
		c.rollback()
		return fmt.Errorf("failed to write hostapd config: %w", err)
	}
	c.addCleanup(func() {
		_ = os.Remove(hostapdConf)
		_ = os.Remove(hostapdLogPath)
	})

	// 6. Launch hostapd
	hostapdLog, err := os.OpenFile(hostapdLogPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		c.rollback()
		return fmt.Errorf("failed to create hostapd log file: %w", err)
	}
	defer hostapdLog.Close()

	c.hostapdCmd = exec.Command("hostapd", "-d", hostapdConf)
	c.hostapdCmd.Stdout = hostapdLog
	c.hostapdCmd.Stderr = hostapdLog

	if err := c.hostapdCmd.Start(); err != nil {
		c.rollback()
		return fmt.Errorf("failed to start hostapd: %w", err)
	}
	c.addCleanup(func() {
		if c.hostapdCmd != nil && c.hostapdCmd.Process != nil {
			_ = c.hostapdCmd.Process.Kill()
			_ = c.hostapdCmd.Wait()
		}
	})

	// 7. Hostapd health-check
	time.Sleep(1 * time.Second)
	if err := c.hostapdCmd.Process.Signal(syscall.Signal(0)); err != nil {
		logData, _ := os.ReadFile(hostapdLogPath)
		c.rollback()
		return fmt.Errorf("hostapd CRASHED during driver/radio initialization:\n%s", string(logData))
	}

	runCmd := func(name string, args ...string) error {
		if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
			return fmt.Errorf("%s %v failed: %s (%w)", name, args, strings.TrimSpace(string(out)), err)
		}
		return nil
	}

	// 8. Assign Gateway IP to ap0
	if err := runCmd("ip", "addr", "add", c.cfg.GatewayIP+"/24", "dev", c.cfg.APInterface); err != nil {
		c.rollback()
		return err
	}
	if err := runCmd("ip", "link", "set", c.cfg.APInterface, "up"); err != nil {
		c.rollback()
		return err
	}

	// 9. Launch dnsmasq with captured logs and startup health-check
	dnsmasqLogPath := c.runtimePath("dnsmasq.log")
	dnsmasqLog, err := os.OpenFile(dnsmasqLogPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		c.rollback()
		return fmt.Errorf("failed to create dnsmasq log file: %w", err)
	}
	defer dnsmasqLog.Close()

	c.dnsmasqCmd = exec.Command("dnsmasq",
		"--user=root",
		"--no-hosts",
		"--keep-in-foreground",
		"--listen-address="+c.cfg.GatewayIP,
		"--dhcp-range=10.42.0.10,10.42.0.50,255.255.255.0,12h",
		"--dhcp-option=3,"+c.cfg.GatewayIP,
		"--dhcp-option=6,"+c.cfg.GatewayIP,
		"--dhcp-leasefile="+dnsmasqLeasePath,
		"-i", c.cfg.APInterface,
		"--bind-interfaces",
		"-p", "0",
	)
	c.dnsmasqCmd.Stdout = dnsmasqLog
	c.dnsmasqCmd.Stderr = dnsmasqLog
	if err := c.dnsmasqCmd.Start(); err != nil {
		c.rollback()
		return fmt.Errorf("failed to start dnsmasq: %w", err)
	}
	c.addCleanup(func() {
		if c.dnsmasqCmd != nil && c.dnsmasqCmd.Process != nil {
			_ = c.dnsmasqCmd.Process.Kill()
			_ = c.dnsmasqCmd.Wait()
		}
		_ = os.Remove(dnsmasqLeasePath)
		_ = os.Remove(dnsmasqLogPath)
	})

	// Verify dnsmasq stays alive after startup
	time.Sleep(300 * time.Millisecond)
	if err := c.dnsmasqCmd.Process.Signal(syscall.Signal(0)); err != nil {
		logData, _ := os.ReadFile(dnsmasqLogPath)
		c.rollback()
		return fmt.Errorf("dnsmasq exited during initialization: %s", strings.TrimSpace(string(logData)))
	}

	// 10. Firewall Routing & Zero-Trust Isolation NAT
	if err := runCmd("sysctl", "-w", "net.ipv4.ip_forward=1"); err != nil {
		c.rollback()
		return err
	}

	// Redirect DNS queries arriving on AP interface directly to Gateway IP (e.g. 10.42.0.1:53)
	dnsTarget := c.cfg.GatewayIP + ":53"
	if err := runCmd("iptables", "-t", "nat", "-I", "PREROUTING", "1", "-i", c.cfg.APInterface, "-p", "udp", "--dport", "53", "-j", "DNAT", "--to-destination", dnsTarget); err != nil {
		c.rollback()
		return err
	}
	c.addCleanup(func() {
		_ = exec.Command("iptables", "-t", "nat", "-D", "PREROUTING", "-i", c.cfg.APInterface, "-p", "udp", "--dport", "53", "-j", "DNAT", "--to-destination", dnsTarget).Run()
	})

	if err := runCmd("iptables", "-t", "nat", "-I", "PREROUTING", "1", "-i", c.cfg.APInterface, "-p", "tcp", "--dport", "53", "-j", "DNAT", "--to-destination", dnsTarget); err != nil {
		c.rollback()
		return err
	}
	c.addCleanup(func() {
		_ = exec.Command("iptables", "-t", "nat", "-D", "PREROUTING", "-i", c.cfg.APInterface, "-p", "tcp", "--dport", "53", "-j", "DNAT", "--to-destination", dnsTarget).Run()
	})

	// Zero-Trust Host INPUT Policy on AP interface: allow only DHCP (67/68), DNS (53), and established flows
	inputRules := [][]string{
		{"-i", c.cfg.APInterface, "-j", "DROP"},
		{"-i", c.cfg.APInterface, "-p", "tcp", "--dport", "53", "-j", "ACCEPT"},
		{"-i", c.cfg.APInterface, "-p", "udp", "--dport", "53", "-j", "ACCEPT"},
		{"-i", c.cfg.APInterface, "-p", "udp", "--dport", "67:68", "-j", "ACCEPT"},
		{"-i", c.cfg.APInterface, "-m", "state", "--state", "RELATED,ESTABLISHED", "-j", "ACCEPT"},
	}
	for _, rule := range inputRules {
		insArgs := append([]string{"-I", "INPUT", "1"}, rule...)
		delArgs := append([]string{"-D", "INPUT"}, rule...)
		if err := runCmd("iptables", insArgs...); err != nil {
			c.rollback()
			return err
		}
		dArgs := delArgs
		c.addCleanup(func() {
			_ = exec.Command("iptables", dArgs...).Run()
		})
	}

	// Masquerade NAT & Forward
	if err := runCmd("iptables", "-t", "nat", "-I", "POSTROUTING", "1", "-s", c.cfg.SubnetCIDR, "-o", c.cfg.ParentIface, "-j", "MASQUERADE"); err != nil {
		c.rollback()
		return err
	}
	c.addCleanup(func() {
		_ = exec.Command("iptables", "-t", "nat", "-D", "POSTROUTING", "-s", c.cfg.SubnetCIDR, "-o", c.cfg.ParentIface, "-j", "MASQUERADE").Run()
	})

	if err := runCmd("iptables", "-I", "FORWARD", "1", "-i", c.cfg.APInterface, "-o", c.cfg.ParentIface, "-j", "ACCEPT"); err != nil {
		c.rollback()
		return err
	}
	c.addCleanup(func() {
		_ = exec.Command("iptables", "-D", "FORWARD", "-i", c.cfg.APInterface, "-o", c.cfg.ParentIface, "-j", "ACCEPT").Run()
	})

	if err := runCmd("iptables", "-I", "FORWARD", "1", "-i", c.cfg.ParentIface, "-o", c.cfg.APInterface, "-m", "state", "--state", "RELATED,ESTABLISHED", "-j", "ACCEPT"); err != nil {
		c.rollback()
		return err
	}
	c.addCleanup(func() {
		_ = exec.Command("iptables", "-D", "FORWARD", "-i", c.cfg.ParentIface, "-o", c.cfg.APInterface, "-m", "state", "--state", "RELATED,ESTABLISHED", "-j", "ACCEPT").Run()
	})

	// IPv6 Leak Protection: Prevent unencrypted or unmonitored IPv6 traffic bypass
	if err := runCmd("ip6tables", "-I", "FORWARD", "1", "-i", c.cfg.APInterface, "-j", "DROP"); err != nil {
		log.Printf("Warning: failed to install IPv6 forward drop rule: %v", err)
	} else {
		c.addCleanup(func() {
			_ = exec.Command("ip6tables", "-D", "FORWARD", "-i", c.cfg.APInterface, "-j", "DROP").Run()
		})
	}

	c.running = true
	c.healthy = true

	// Launch active background process supervision
	go c.superviseProcess(c.hostapdCmd, "hostapd")
	go c.superviseProcess(c.dnsmasqCmd, "dnsmasq")

	log.Printf("SUCCESS: Wi-Fi Hotspot [%s] ACTIVE on [%s] (ClientIsolation: %v)", c.cfg.SSID, c.cfg.APInterface, c.cfg.ClientIsolation)
	log.Printf("SUCCESS: DHCP Server [10.42.0.10 - 10.42.0.50] ready to serve clients")
	log.Printf("SUCCESS: AP NAT & INPUT Policy Active -> client DNS redirected to %s", dnsTarget)
	return nil
}

// GetConnectedClients reads connected clients from DHCP leases and Wi-Fi radio using pure parsers.
func (c *Controller) GetConnectedClients() ([]ConnectedClient, error) {
	leases := make(map[string]ConnectedClient)
	leasePath := c.runtimePath("dnsmasq.leases")
	if data, err := os.ReadFile(leasePath); err == nil {
		leases = ParseDHCPLeases(string(data))
	} else if data, err := os.ReadFile("/tmp/routerd-dnsmasq.leases"); err == nil {
		leases = ParseDHCPLeases(string(data))
	}

	stats := make(map[string]StationStats)
	if out, err := exec.Command("iw", "dev", c.cfg.APInterface, "station", "dump").Output(); err == nil {
		stats = ParseStationDump(string(out))
	}

	clients := MergeClientStats(leases, stats)
	c.mu.Lock()
	for i := range clients {
		if c.blockedMACs[strings.ToLower(clients[i].MAC)] {
			clients[i].Blocked = true
		}
	}
	c.mu.Unlock()
	return clients, nil
}

// KickClient forcefully disconnects a wireless station from the AP interface.
func (c *Controller) KickClient(mac string) error {
	hw, err := net.ParseMAC(strings.TrimSpace(mac))
	if err != nil {
		return fmt.Errorf("invalid MAC address %q: %w", mac, err)
	}
	c.mu.Lock()
	running := c.running
	ap := c.cfg.APInterface
	c.mu.Unlock()
	if !running {
		return errors.New("hotspot is not active")
	}
	if out, err := exec.Command("iw", "dev", ap, "station", "del", hw.String()).CombinedOutput(); err != nil {
		return fmt.Errorf("failed to kick station %s: %s (%w)", hw.String(), strings.TrimSpace(string(out)), err)
	}
	return nil
}

// BlockClient drops all forwarded internet traffic from a wireless client MAC address.
func (c *Controller) BlockClient(mac string) error {
	hw, err := net.ParseMAC(strings.TrimSpace(mac))
	if err != nil {
		return fmt.Errorf("invalid MAC address %q: %w", mac, err)
	}
	norm := strings.ToLower(hw.String())

	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.running {
		return errors.New("hotspot is not active")
	}
	if c.blockedMACs[norm] {
		return nil
	}
	if out, err := exec.Command("iptables", "-I", "FORWARD", "1", "-i", c.cfg.APInterface, "-m", "mac", "--mac-source", norm, "-j", "DROP").CombinedOutput(); err != nil {
		return fmt.Errorf("failed to block client %s: %s (%w)", norm, strings.TrimSpace(string(out)), err)
	}
	c.blockedMACs[norm] = true
	return nil
}

// UnblockClient restores forwarded internet traffic for a previously blocked client MAC address.
func (c *Controller) UnblockClient(mac string) error {
	hw, err := net.ParseMAC(strings.TrimSpace(mac))
	if err != nil {
		return fmt.Errorf("invalid MAC address %q: %w", mac, err)
	}
	norm := strings.ToLower(hw.String())

	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.blockedMACs[norm] {
		return nil
	}
	_ = exec.Command("iptables", "-D", "FORWARD", "-i", c.cfg.APInterface, "-m", "mac", "--mac-source", norm, "-j", "DROP").Run()
	delete(c.blockedMACs, norm)
	return nil
}

// IsHealthy returns true if the hotspot and its child processes are running normally.
func (c *Controller) IsHealthy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running && c.healthy
}

func (c *Controller) superviseProcess(cmd *exec.Cmd, name string) {
	if cmd == nil {
		return
	}
	err := cmd.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running {
		c.healthy = false
		log.Printf("HOTSPOT ALERT: Subprocess [%s] died unexpectedly: %v", name, err)
	}
}

// Close stops hostapd, dnsmasq, and removes all iptables rules in LIFO order.
func (c *Controller) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.running {
		return nil
	}
	c.running = false
	c.healthy = false

	log.Println("HOTSPOT: Stopping Wi-Fi Hotspot and cleaning up NAT in LIFO order...")
	for mac := range c.blockedMACs {
		_ = exec.Command("iptables", "-D", "FORWARD", "-i", c.cfg.APInterface, "-m", "mac", "--mac-source", mac, "-j", "DROP").Run()
	}
	c.blockedMACs = make(map[string]bool)
	c.rollback()
	log.Println("SUCCESS: Hotspot & NAT cleaned up safely!")
	return nil
}

func (c *Controller) getWifiChannel(iface string) (int, string) {
	out, err := exec.Command("iw", "dev", iface, "info").Output()
	if err != nil {
		return 36, "a"
	}
	re := regexp.MustCompile(`channel\s+(\d+)`)
	matches := re.FindStringSubmatch(string(out))
	if len(matches) > 1 {
		ch, err := strconv.Atoi(matches[1])
		if err == nil {
			if ch <= 14 {
				return ch, "g"
			}
			return ch, "a"
		}
	}
	return 36, "a"
}

func (c *Controller) getVirtualMAC(iface string) string {
	netIface, err := net.InterfaceByName(iface)
	if err != nil || len(netIface.HardwareAddr) != 6 {
		return ""
	}
	mac := make([]byte, 6)
	copy(mac, netIface.HardwareAddr)
	mac[0] ^= 0x02
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", mac[0], mac[1], mac[2], mac[3], mac[4], mac[5])
}
