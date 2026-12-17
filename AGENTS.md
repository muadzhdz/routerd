# AGENTS.md — routerd

## Overview
`routerd` is a single-binary Linux network gateway written in Go and eBPF C. It combines in-kernel eBPF packet processing (TCX MSS clamping, XDP dynamic port filtering, `sys_enter_connect` process attribution via BPF ring buffer), an RFC 1035 DoH/DoT DNS sinkhole (UDP+TCP port 53), a single-radio virtual Wi-Fi AP (`ap0`) with host INPUT firewall and client isolation, WireGuard policy routing, and a decoupled Bubbletea TUI over a Unix Domain Socket.

## Progressive Disclosure & Living Context
Read only what is relevant to conserve context and keep a single source of truth:
- **`AGENTS.md`** *(this file)* — repository map, stack, verification commands, and mandatory invariants.
- **`.ai-engineering-loop/`** — canonical project context:
  - `.ai-engineering-loop/architecture.md` — subsystem boundaries, packet flow, and invariants.
  - `.ai-engineering-loop/conventions.md` — Go, eBPF C, TUI theming, and forbidden anti-patterns.
  - `.ai-engineering-loop/verification.md` — verification catalog and runtime checks.
  - `.ai-engineering-loop/glossary.md` — canonical domain terminology.
  - `.ai-engineering-loop/lessons.md` — lessons learned from production audits and incidents.
- **`docs/adr/`** — Architecture Decision Records (`0001`–`0007`).
- **`STATUS.md`** *(optional, local-only via `.git/info/exclude`)* — active work, local test state, and next steps.

## Tech Stack
- **Daemon & CLI**: Go `1.25.0`, static `CGO_ENABLED=0` binary.
- **Kernel eBPF**: C (`bpf/xdp_prog.c`) compiled with `clang`/`bpf2go` via `github.com/cilium/ebpf` (Linux kernel `6.6+` required for TCX).
- **Dashboard**: Bubbletea + Lipgloss using adaptive ANSI 16-color terminal palette.
- **Linux Runtime**: `iproute2`, `iptables`, `hostapd`, `dnsmasq`, `iw`, `systemd`, `wireguard-tools` (optional).

## Repository Map
- `main.go` — CLI parsing, subcommands (`status`, `clients`, `ports`, `ping`, `version`, `help`), daemon orchestration, IPC wiring.
- `bpf/xdp_prog.c` — eBPF XDP, TCX ingress/egress, and `sys_enter_connect` tracepoint programs.
- `pkg/engine/` — eBPF lifecycle, map operations, XDP status, ringbuf reader, and generated `pkg/engine/bpf/` bindings.
- `pkg/dns/` — RFC 1035 wire codec, UDP+TCP listener, bounded cache, domain blocklist filter, DoH/DoT failover resolver.
- `pkg/hotspot/` — virtual AP (`ap0`), `hostapd`/`dnsmasq` supervision, NAT, AP `INPUT` firewall, LIFO rollback, lease/station parsers.
- `pkg/vpn/` — WireGuard runtime config sanitization, policy routing table `51820`, `rp_filter` management.
- `pkg/telemetry/` — `/proc/net/dev` and eBPF stats sampling, rates, peaks, and ring-buffer history.
- `pkg/ipc/` — NDJSON Unix Domain Socket (`/run/routerd/routerd.sock`) server and client.
- `pkg/dashboard/` — responsive, ANSI-themed Bubbletea TUI.
- `pkg/config/`, `pkg/netutil/` — `/etc/routerd/routerd.conf` loader and interface/wireless detection.
- `systemd/routerd.service` — hardened systemd unit with explicit Linux capabilities.

## Primary Verification Commands
```sh
make lint          # gofmt check + go vet ./...
make verify-bpf    # compile bpf/xdp_prog.c with clang -target bpf
make test          # go test -race -count=1 ./...
make coverage      # go test -race -cover -count=1 ./...
make build         # CGO_ENABLED=0 static stripped binary
```

## Mandatory Invariants
1. **Honest Telemetry & Docs**: Never hardcode fake MACs, IPs, channels, rates, or XDP/DNS statuses in TUI, CLI, or docs. Every displayed metric must come from live runtime state.
2. **No Secrets in Logs**: Never log Wi-Fi passphrases, WireGuard private keys, or credentials.
3. **Explicit DNS Binding**: Bind DNS explicitly to `127.0.0.1:53` (and AP gateway `10.42.0.1:53` when hotspot is active); never bind `0.0.0.0:53` and never redirect `resolvectl` if DNS fails to start.
4. **BPF Source Sync**: After any edit to `bpf/xdp_prog.c`, run `make generate-bpf` and `make verify-bpf` before committing.
5. **LIFO Rollback & Checked Errors**: Every `ip`, `iptables`, `ip6tables`, or `sysctl` mutation must be checked and paired with LIFO cleanup.
6. **Clean Style**: Keep commits, PRs, release titles (`routerd vX.Y.Z`), and documentation concise, professional, and free of emojis.
