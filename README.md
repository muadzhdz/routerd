<p align="center">
  <img src="docs/assets/logo.png" alt="routerd" width="520" />
</p>

<p align="center">
  <a href="https://github.com/muadzhdz/routerd/actions/workflows/ci.yml?query=branch%3Amain"><img src="https://img.shields.io/github/actions/workflow/status/muadzhdz/routerd/ci.yml?branch=main&style=flat-square&logo=github&label=CI" alt="CI" /></a>
  <a href="https://github.com/muadzhdz/routerd/releases"><img src="https://img.shields.io/github/v/release/muadzhdz/routerd?style=flat-square&label=release" alt="Release" /></a>
  <img src="https://img.shields.io/badge/go-1.25+-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.25+" />
  <img src="https://img.shields.io/badge/ebpf-tcx%20%7C%20xdp-orange?style=flat-square" alt="eBPF" />
  <img src="https://img.shields.io/badge/kernel-6.6+-22c55e?style=flat-square&logo=linux&logoColor=white" alt="Linux 6.6+" />
  <a href="LICENSE"><img src="https://img.shields.io/github/license/muadzhdz/routerd?style=flat-square" alt="MIT License" /></a>
</p>

<p align="center">
  eBPF Linux network gateway with DoH/DoT DNS sinkhole, isolated Wi-Fi AP, WireGuard policy routing, and Bubbletea TUI.
</p>

<p align="center">
  <img src="docs/assets/dashboard.png" alt="routerd TUI dashboard" width="100%" />
</p>

<details>
<summary>Main Menu and Options overlays</summary>
<br />
<table>
  <tr>
    <td><img src="docs/assets/menu.png" alt="routerd main menu" width="100%" /></td>
    <td><img src="docs/assets/options.png" alt="routerd options overlay" width="100%" /></td>
  </tr>
</table>
</details>

## Architecture

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/architecture-dark.png" />
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/architecture.png" />
  <img alt="routerd architecture" src="docs/assets/architecture.png" width="100%" />
</picture>

- **eBPF Engine**: TCX ingress TCP MSS clamping (`1360` bytes, RFC 1624 checksum), TCX egress TLS ClientHello telemetry, dynamic XDP `blocked_ports` hash map (IPv4/IPv6), and `sys_enter_connect` IPv4 process attribution via BPF ring buffer.
- **DNS Sinkhole**: RFC 1035 UDP+TCP port 53 resolver bound explicitly to `127.0.0.1:53` and AP gateway (`10.42.0.1:53`), 89k+ in-memory domain rules, TTL + NXDOMAIN cache, and DoH/DoT failover (Cloudflare, Google, Quad9).
- **Isolated Wi-Fi AP**: Virtual `ap0` over a single wireless radio with `hostapd` (`ap_isolate=1`), supervised `dnsmasq` DHCP, host `INPUT` firewall (DHCP/DNS only), IPv6 forward drop, and LIFO rollback.
- **WireGuard & TUI**: Optional policy routing (`table 51820`), hardened systemd daemon with explicit Linux capabilities, and an ANSI-themed Bubbletea TUI attached over `/run/routerd/routerd.sock`.

## Quickstart

Requires **Linux kernel 6.6+** (for native TCX) and `iproute2`, `iptables`, `hostapd`, `dnsmasq`, `iw` (`wireguard-tools` optional).

```sh
git clone https://github.com/muadzhdz/routerd.git
cd routerd
make check-deps
make build
sudo make install
```

Edit `/etc/routerd/routerd.conf`, then start the daemon and attach the dashboard:

```sh
sudo systemctl enable --now routerd
routerd
```

## Commands

| Command | Description |
| --- | --- |
| `routerd` | Attach live TUI dashboard to running daemon |
| `routerd status` | Show WAN, eBPF XDP, DNS, Hotspot health, and VPN status |
| `routerd clients` | List connected Wi-Fi stations and DHCP leases |
| `routerd ports [list\|block\|unblock]` | Inspect or update XDP `blocked_ports` live |
| `routerd ping` | Probe daemon IPC responsiveness |
| `routerd version` | Print version, commit, and build timestamp |
| `routerd --help` | Show all CLI flags and configuration options |

## Documentation

- [Architecture Decision Records](docs/adr/) (`0001`–`0007`)
- [Changelog](CHANGELOG.md)
- [Agent & Engineering Context](AGENTS.md)

## License

[MIT](LICENSE)
