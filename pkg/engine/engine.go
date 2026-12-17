package engine

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	"github.com/cilium/ebpf/ringbuf"
	"github.com/cilium/ebpf/rlimit"
	"github.com/muadzhdz/routerd/pkg/engine/bpf"
	"github.com/muadzhdz/routerd/pkg/netutil"
)

// XDPMode determines how XDP hooks are attached to the network interface.
type XDPMode int

const (
	// XDPModeAuto automatically detects the interface type: skips XDP if wireless
	// to prevent Wi-Fi card link flapping; attaches if loopback or wired ethernet.
	XDPModeAuto XDPMode = iota
	// XDPModeDisabled disables the XDP ingress hook entirely.
	XDPModeDisabled
	// XDPModeGeneric forces XDP to run in generic SKB mode.
	XDPModeGeneric
	// XDPModeDriver attempts to attach XDP at native driver level.
	XDPModeDriver
)

// Config holds initialization parameters for the Packet Engine.
type Config struct {
	InterfaceName string
	XDPMode       XDPMode
	BlockedPorts  []uint16
}

// StatsSnapshot is an immutable telemetry data record sampled from kernel eBPF maps.
type StatsSnapshot struct {
	ClampedPackets uint64
	ClientHellos   uint64
	DroppedPackets uint64
}

// StatsProvider is a consumer interface for components requiring telemetry metrics.
type StatsProvider interface {
	Stats() (StatsSnapshot, error)
}

// Engine manages the lifecycle of eBPF programs and network hooks in the Linux kernel.
type ProcessEvent struct {
	PID       uint32
	UID       uint32
	DestIP    net.IP
	DestPort  uint16
	Protocol  uint16
	Comm      string
	Timestamp time.Time
}

type Engine struct {
	cfg           Config
	iface         *net.Interface
	objs          bpf.BpfObjects
	tcxEgress     link.Link
	tcxIngress    link.Link
	xdpLink       link.Link
	xdpActiveMode string
	tpLink        link.Link
	ringReader    *ringbuf.Reader
	procEventsCh  chan ProcessEvent
	mu            sync.Mutex
	closed        bool
}

// Start raises kernel rlimit, loads BPF programs, and attaches TCX and XDP hooks
// to the target interface. If an error occurs during setup, Start automatically
// rolls back and cleans up any hooks attached so far.
func Start(cfg Config) (*Engine, error) {
	// 1. Raise kernel locked memory limit for eBPF map and program allocation
	if err := rlimit.RemoveMemlock(); err != nil {
		return nil, fmt.Errorf("failed to remove memlock rlimit: %w", err)
	}

	// 2. Resolve target interface
	var iface *net.Interface
	var err error
	if cfg.InterfaceName == "" {
		iface, err = netutil.GetDefaultInterface()
		if err != nil {
			return nil, fmt.Errorf("failed to auto-detect network interface: %w", err)
		}
	} else {
		iface, err = net.InterfaceByName(cfg.InterfaceName)
		if err != nil {
			return nil, fmt.Errorf("network interface %s not found: %w", cfg.InterfaceName, err)
		}
	}

	eng := &Engine{
		cfg:           cfg,
		iface:         iface,
		xdpActiveMode: "DISABLED",
		procEventsCh:  make(chan ProcessEvent, 256),
	}

	// 3. Load eBPF objects into kernel
	if err := bpf.LoadBpfObjects(&eng.objs, nil); err != nil {
		return nil, fmt.Errorf("failed to load eBPF objects into kernel: %w", err)
	}

	if eng.objs.BlockedPorts != nil {
		for _, port := range cfg.BlockedPorts {
			action := uint8(1)
			_ = eng.objs.BlockedPorts.Put(port, action)
		}
	}

	// Rollback helper if attachment fails midway
	rollback := func(cause error) (*Engine, error) {
		_ = eng.Close()
		return nil, cause
	}

	// 4. Attach TCX Egress (DPI Hunter)
	lTcEgress, err := link.AttachTCX(link.TCXOptions{
		Program:   eng.objs.TcEgressFunc,
		Attach:    ebpf.AttachTCXEgress,
		Interface: iface.Index,
	})
	if err != nil {
		return rollback(fmt.Errorf("failed to attach TCX Egress to %s: %w", iface.Name, err))
	}
	eng.tcxEgress = lTcEgress

	// 5. Attach TCX Ingress (TCP Window Clamper)
	lTcIngress, err := link.AttachTCX(link.TCXOptions{
		Program:   eng.objs.TcIngressFunc,
		Attach:    ebpf.AttachTCXIngress,
		Interface: iface.Index,
	})
	if err != nil {
		return rollback(fmt.Errorf("failed to attach TCX Ingress to %s: %w", iface.Name, err))
	}
	eng.tcxIngress = lTcIngress

	// 6. Attach XDP Ingress based on policy
	shouldAttachXDP := false
	var xdpFlags link.XDPAttachFlags

	switch cfg.XDPMode {
	case XDPModeAuto:
		if iface.Name == "lo" {
			shouldAttachXDP = true
			xdpFlags = link.XDPGenericMode
		} else if !netutil.IsWireless(iface.Name) {
			// Wired Ethernet: safe to attach generic XDP
			shouldAttachXDP = true
			xdpFlags = link.XDPGenericMode
		}
		// Physical wireless: default to skip to avoid driver link-flap
	case XDPModeGeneric:
		shouldAttachXDP = true
		xdpFlags = link.XDPGenericMode
	case XDPModeDriver:
		shouldAttachXDP = true
		xdpFlags = link.XDPDriverMode
	case XDPModeDisabled:
		shouldAttachXDP = false
	}

	if shouldAttachXDP {
		lXdp, err := link.AttachXDP(link.XDPOptions{
			Program:   eng.objs.XdpRouterFunc,
			Interface: iface.Index,
			Flags:     xdpFlags,
		})
		if err != nil {
			if cfg.XDPMode != XDPModeAuto {
				return rollback(fmt.Errorf("failed to attach XDP to %s: %w", iface.Name, err))
			}
		} else {
			eng.xdpLink = lXdp
			if xdpFlags == link.XDPDriverMode {
				eng.xdpActiveMode = "DRIVER"
			} else {
				eng.xdpActiveMode = "GENERIC"
			}
		}
	}

	if eng.objs.TraceConnect != nil && eng.objs.ConnectEvents != nil {
		tp, err := link.Tracepoint("syscalls", "sys_enter_connect", eng.objs.TraceConnect, nil)
		if err == nil {
			eng.tpLink = tp
			rd, err := ringbuf.NewReader(eng.objs.ConnectEvents)
			if err == nil {
				eng.ringReader = rd
				go eng.pollProcessEvents(rd)
			}
		}
	}

	return eng, nil
}

// InterfaceName returns the name of the network interface managed by Engine.
func (e *Engine) InterfaceName() string {
	if e.iface != nil {
		return e.iface.Name
	}
	return ""
}

// Interface returns the active *net.Interface pointer.
func (e *Engine) Interface() *net.Interface {
	return e.iface
}

// XDPStatus returns the actual attached XDP mode: "DRIVER", "GENERIC", or "DISABLED".
func (e *Engine) XDPStatus() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.xdpActiveMode == "" {
		return "DISABLED"
	}
	return e.xdpActiveMode
}

// Stats reads the latest counter values from kernel BPF maps.
func (e *Engine) Stats() (StatsSnapshot, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.closed {
		return StatsSnapshot{}, errors.New("engine is closed")
	}

	var snap StatsSnapshot
	const key = uint32(0)

	if e.objs.SynackClampCount != nil {
		_ = e.objs.SynackClampCount.Lookup(key, &snap.ClampedPackets)
	}
	if e.objs.ClientHelloCount != nil {
		_ = e.objs.ClientHelloCount.Lookup(key, &snap.ClientHellos)
	}
	if e.objs.TcpDropCount != nil {
		_ = e.objs.TcpDropCount.Lookup(key, &snap.DroppedPackets)
	}

	return snap, nil
}

// BlockPort adds a destination port to the kernel eBPF drop map.
func (e *Engine) BlockPort(port uint16) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.closed {
		return errors.New("engine is closed")
	}
	if e.objs.BlockedPorts == nil {
		return errors.New("blocked_ports map not loaded")
	}
	action := uint8(1)
	return e.objs.BlockedPorts.Put(port, action)
}

// UnblockPort removes a destination port from the kernel eBPF drop map.
func (e *Engine) UnblockPort(port uint16) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.closed {
		return errors.New("engine is closed")
	}
	if e.objs.BlockedPorts == nil {
		return errors.New("blocked_ports map not loaded")
	}
	err := e.objs.BlockedPorts.Delete(port)
	if err != nil && !errors.Is(err, ebpf.ErrKeyNotExist) {
		return err
	}
	return nil
}

// BlockedPorts returns all ports currently marked for drop in kernel eBPF map.
func (e *Engine) BlockedPorts() ([]uint16, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.closed {
		return nil, errors.New("engine is closed")
	}
	if e.objs.BlockedPorts == nil {
		return nil, nil
	}

	var ports []uint16
	var port uint16
	var action uint8
	iter := e.objs.BlockedPorts.Iterate()
	for iter.Next(&port, &action) {
		if action == 1 {
			ports = append(ports, port)
		}
	}
	return ports, iter.Err()
}

// Close detaches all hooks (TCX and XDP) and frees eBPF objects in kernel.
// This method is idempotent.
func (e *Engine) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.closed {
		return nil
	}
	e.closed = true

	var errs []error

	if e.xdpLink != nil {
		if err := e.xdpLink.Close(); err != nil {
			errs = append(errs, fmt.Errorf("failed to close xdp link: %w", err))
		}
		e.xdpLink = nil
	}

	if e.tcxIngress != nil {
		if err := e.tcxIngress.Close(); err != nil {
			errs = append(errs, fmt.Errorf("failed to close tcx ingress: %w", err))
		}
		e.tcxIngress = nil
	}

	if e.tcxEgress != nil {
		if err := e.tcxEgress.Close(); err != nil {
			errs = append(errs, fmt.Errorf("failed to close tcx egress: %w", err))
		}
		e.tcxEgress = nil
	}

	if e.ringReader != nil {
		_ = e.ringReader.Close()
		e.ringReader = nil
	}

	if e.tpLink != nil {
		if err := e.tpLink.Close(); err != nil {
			errs = append(errs, fmt.Errorf("failed to close tracepoint link: %w", err))
		}
		e.tpLink = nil
	}

	if err := e.objs.Close(); err != nil {
		errs = append(errs, fmt.Errorf("failed to close bpf objects: %w", err))
	}

	return errors.Join(errs...)
}

func (e *Engine) IsPortBlocked(port uint16) bool {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.closed || e.objs.BlockedPorts == nil {
		return false
	}

	var val uint8
	err := e.objs.BlockedPorts.Lookup(port, &val)
	return err == nil && val == 1
}

func (e *Engine) ProcessEvents() <-chan ProcessEvent {
	return e.procEventsCh
}

func (e *Engine) pollProcessEvents(rd *ringbuf.Reader) {
	for {
		rec, err := rd.Read()
		if err != nil {
			if errors.Is(err, ringbuf.ErrClosed) {
				return
			}
			continue
		}

		if len(rec.RawSample) < 32 {
			continue
		}

		raw := rec.RawSample
		pid := binary.LittleEndian.Uint32(raw[0:4])
		uid := binary.LittleEndian.Uint32(raw[4:8])
		daddr := raw[8:12]
		dport := binary.BigEndian.Uint16(raw[12:14])
		proto := binary.LittleEndian.Uint16(raw[14:16])

		commBytes := raw[16:32]
		nullIdx := bytes.IndexByte(commBytes, 0)
		if nullIdx >= 0 {
			commBytes = commBytes[:nullIdx]
		}
		comm := string(commBytes)

		destIP := net.IPv4(daddr[0], daddr[1], daddr[2], daddr[3])

		ev := ProcessEvent{
			PID:       pid,
			UID:       uid,
			DestIP:    destIP,
			DestPort:  dport,
			Protocol:  proto,
			Comm:      comm,
			Timestamp: time.Now(),
		}

		select {
		case e.procEventsCh <- ev:
		default:
		}
	}
}
