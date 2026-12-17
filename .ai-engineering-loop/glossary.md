# Domain Glossary

- **Packet Engine**: Core subsystem (`pkg/engine/`) managing eBPF program lifecycles, TCX/XDP hook attachments, `blocked_ports` map operations, and ringbuf process attribution.
- **Hook**: Kernel attachment point (XDP ingress, TCX ingress/egress, or `sys_enter_connect` tracepoint).
- **MSS Clamper**: In-kernel TCX ingress logic clamping TCP MSS options on SYN/SYN-ACK frames to `1360` bytes with RFC 1624 incremental checksum updates.
- **TLS Inspector**: In-kernel TCX egress logic detecting outbound port 443 TLS ClientHello headers and incrementing `client_hello_count`.
- **Stats Snapshot**: Immutable record of kernel eBPF counters (`ClampedPackets`, `ClientHellos`, `DroppedPackets`) sampled from BPF maps.
- **DNS Resolver**: Subsystem (`pkg/dns/`) listening on UDP+TCP port 53 (`127.0.0.1:53` and AP gateway), resolving queries over DoH (RFC 8484) and DoT (RFC 7858) with TTL/NXDOMAIN caching and domain sinkholing.
- **Wire Codec**: Direct RFC 1035 octet parser and response builder (`pkg/dns/wire.go`) with zero third-party DNS library dependencies.
- **AP Controller**: Subsystem (`pkg/hotspot/`) managing virtual `ap0`, `hostapd` (`ap_isolate=1`), `dnsmasq` DHCP, NAT, AP `INPUT` firewall, IPv6 forward drop, and LIFO rollback.
- **Telemetry Collector**: Subsystem (`pkg/telemetry/`) sampling `/proc/net/dev` and eBPF stats into immutable 1 Hz `Snapshot` records.
