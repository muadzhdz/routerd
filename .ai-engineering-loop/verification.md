# Project Verification Commands

## Discovered Verification Commands
- **lint**: `make lint` (`gofmt -l .` + `go vet ./...`)
- **bpf_compile**: `make verify-bpf` (`clang -O2 -g -target bpf` on `bpf/xdp_prog.c`)
- **unit_race**: `make test` (`go test -race -count=1 ./...`)
- **coverage**: `make coverage` (`go test -race -cover -count=1 ./...`)
- **build**: `make build` (`CGO_ENABLED=0` static stripped binary)
- **runtime_deps**: `make check-deps`

## Verification Protocol
1. Run `make lint` and `make test` before every commit.
2. Run `make verify-bpf` whenever `bpf/xdp_prog.c` is modified, and `make generate-bpf` to keep embedded objects in sync.
3. For live host verification (Linux kernel `6.6+` with systemd):
   - Confirm `systemctl is-active routerd` is `active`.
   - Confirm `ss -tulnp | grep ':53 '` shows `routerd` listening on `127.0.0.1:53` (UDP+TCP) and `10.42.0.1:53` (when hotspot is enabled).
   - Confirm `dnsmasq` stays running (`routerd status` reports Hotspot `healthy`).
   - Confirm DNS resolution succeeds and a blocked domain returns `0.0.0.0`.
   - Confirm `journalctl -u routerd` contains zero password leaks and zero subprocess crashes.
