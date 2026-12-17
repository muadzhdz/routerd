# Lessons Learned

1. **Systemd capabilities and `dnsmasq` exit 5**: `dnsmasq --user=root` requires `CAP_SETUID`, `CAP_SETGID`, and `CAP_DAC_OVERRIDE` in `CapabilityBoundingSet` and `AmbientCapabilities`; omitting them causes immediate exit code 5 on startup. Always capture `dnsmasq` stderr and verify process survival during startup.
2. **Never bind DNS to `0.0.0.0:53`**: Modern Linux hosts run `systemd-resolved` (`127.0.0.53:53`), Docker (`172.17.0.1:53`), or libvirt (`192.168.122.1:53`). Explicit binding to `127.0.0.1:53` and `10.42.0.1:53` avoids port collisions and prevents exposing DNS on WAN.
3. **Never redirect `resolvectl` when DNS fails to start**: Redirecting host DNS to `127.0.0.1` without an active listener causes silent DNS timeouts.
4. **Keep TUI telemetry 100% live**: Hardcoded MACs, fallback IPs, channels, or XDP labels quickly diverge from actual hardware and undermine trust.
5. **Stream all daemon telemetry over IPC**: Any kernel event (such as BPF ringbuf process attribution) must be broadcast over the Unix socket so attached TUI sessions see the exact same data as foreground sessions.
