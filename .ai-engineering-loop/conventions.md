# Project Conventions

## Code Standards
- **Go**: Target Go `1.25.0`. Format with `gofmt`. Zero warnings from `go vet ./...`. Keep packages cohesive with clear interfaces (`StatsProvider`, `Controller`, `Server`).
- **eBPF C**: Keep `bpf/xdp_prog.c` verifier-safe with explicit bounds checks before every packet pointer dereference. Regenerate `pkg/engine/bpf/bpf_bpf.o` and `bpf_bpf.go` via `make generate-bpf` whenever C code changes.
- **Error Handling**: Never silently discard errors from `ip`, `iptables`, `sysctl`, or subprocess startup. Trigger LIFO rollback on partial initialization failure.
- **TUI Theming**: Use ANSI 16-color indices (`lipgloss.Color("0")`–`"15"`) so the dashboard inherits the user's terminal theme cleanly without hardcoded RGB overrides.
- **Documentation & Git**: Write all documentation, commit messages, PR descriptions, and release titles (`routerd vX.Y.Z`) in concise, professional English with no emojis.

## Forbidden Anti-Patterns
- Hardcoded or fabricated telemetry values in UI, CLI output, or documentation.
- Logging Wi-Fi passphrases, WireGuard private keys, or any credentials.
- Binding DNS to `0.0.0.0:53` or redirecting system DNS when the local resolver failed to start.
- Leaving orphan build artifacts (`*.o` outside `pkg/engine/bpf/bpf_bpf.o`, stray binaries) tracked in git.
- Leaving dead/unwired public flags or subcommands in CLI help.
