# Changelog

All notable changes to `routerd` are documented in this file.

## routerd v1.3.0 (#2)

### Fixed
- Bind DNS explicitly to `127.0.0.1:53` and AP gateway (`10.42.0.1:53`) instead of `0.0.0.0:53` to avoid collisions with `systemd-resolved`, Docker, and libvirt.
- Add DNS-over-TCP listener on port 53 alongside UDP and enforce a concurrency semaphore.
- Skip `resolvectl` redirection when the local DNS server fails to start.
- Restore `CAP_SETUID`, `CAP_SETGID`, and `CAP_DAC_OVERRIDE` in `systemd/routerd.service` to prevent `dnsmasq` exit status 5, and add startup health checks with captured stderr.
- Add host `INPUT` firewall policy on `ap0` (allow DHCP, DNS, and established flows; drop all other client traffic to the host).
- Redact Wi-Fi passphrase from logs and validate WPA2-PSK length (8-63 characters).
- Align XDP IPv6 port filtering with the dynamic `blocked_ports` map and filter port 0 noise in `trace_connect`.
- Fix `-a`/`--attach` behavior when daemon is stopped, reject unknown positional arguments, and handle `help` subcommand.
- Replace all hardcoded dashboard values with live runtime telemetry.

### Added
- Stream kernel process connect events over Unix Domain Socket IPC to attached TUI clients.
- Add `routerd ports` subcommand (`list`, `block <port>`, `unblock <port>`) and enriched `routerd status`.
- Adaptive ANSI 16-color terminal theming, feed filters (`1`/`2`/`3`), and `?` help overlay in the Bubbletea TUI.
- Multi-arch release workflow (`linux/amd64`, `linux/arm64`), BPF compilation checks in CI, and English living documentation.

## routerd v1.2.0

- Kernel process attribution via `sys_enter_connect` tracepoint and BPF ring buffer.
- Dynamic `blocked_ports` eBPF hash map with `BLOCKED_PORTS` configuration.
- Expanded in-memory DNS blocklist to 89k+ rules.

## routerd v1.1.0

- In-kernel TCX ingress TCP MSS clamping (1360 bytes) with RFC 1624 incremental checksum updates.
- DNS-over-TLS (RFC 7858) multi-protocol failover alongside DoH.
- AP client isolation (`ap_isolate=1`) and IPv6 forwarding leak protection.

## routerd v1.0.0

- Initial release with eBPF TCX/XDP engine, RFC 1035 DoH DNS sinkhole, virtual Wi-Fi AP (`ap0`), WireGuard policy routing, Unix socket IPC, and Bubbletea TUI.
