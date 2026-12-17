# Project Architecture

## System Overview
`routerd` is an eBPF-powered Linux network gateway daemon with a decoupled terminal dashboard. A privileged background daemon (`routerd --headless` under systemd) manages kernel hooks, DNS resolution, Wi-Fi AP networking, and WireGuard routing while unprivileged clients attach over `/run/routerd/routerd.sock`.

## Main Components
- `main.go`: CLI router, config precedence (`CLI > /etc/routerd/routerd.conf > defaults`), lifecycle orchestration, and IPC command registration.
- `bpf/xdp_prog.c` & `pkg/engine/`: XDP ingress port guard (`blocked_ports` hash map), TCX ingress TCP MSS clamper (`1360` bytes, RFC 1624 incremental checksum), TCX egress TLS ClientHello counter, and `sys_enter_connect` IPv4 ringbuf tracepoint.
- `pkg/dns/`: RFC 1035 wire codec, UDP+TCP port 53 listeners bound explicitly to `127.0.0.1:53` and AP gateway (`10.42.0.1:53`), bounded concurrency semaphore, in-memory domain blocklist sinkhole (`0.0.0.0` / `::`), TTL + NXDOMAIN cache, and DoH/DoT sequential failover.
- `pkg/hotspot/`: Virtual AP (`ap0`) creation on top of physical Wi-Fi, `hostapd` (`ap_isolate=1`), `dnsmasq` DHCP supervision, DNS DNAT, host `INPUT` firewall (allow DHCP/DNS/ESTABLISHED, `DROP` rest), IPv6 forward drop, and LIFO rollback.
- `pkg/vpn/`: Optional WireGuard uplink with `DNS=` sanitization, policy routing table `51820`, `rp_filter=0` with restore, and iptables TCPMSS clamping.
- `pkg/telemetry/` & `pkg/ipc/`: Atomic 1 Hz `/proc/net/dev` + eBPF snapshot sampling, multiplexed with DNS and kernel process events over NDJSON Unix Domain Socket.
- `pkg/dashboard/`: Bubbletea TUI using adaptive ANSI 16-color terminal styling.

## Architectural Decision Records
See [`docs/adr/`](../docs/adr/) (`0001`–`0007`) for detailed design rationales.

## Boundary Invariants
- `main.go` never touches raw eBPF maps or links directly; all kernel interactions stay inside `pkg/engine/`.
- `pkg/dashboard/` never mutates system networking or invokes privileged OS commands directly when attached as a remote IPC client.
- `pkg/hotspot/` and `pkg/vpn/` clean up all network state in strict LIFO order on startup failure or shutdown.
