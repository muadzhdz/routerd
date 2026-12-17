package dns

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"time"
)

const defaultMaxConcurrency = 256

// DNSEvent represents a single DNS resolution activity for dashboard telemetry.
type DNSEvent struct {
	ClientIP string
	Domain   string
	Latency  time.Duration
	Success  bool
}

// ServerConfig stores configuration parameters for the DNS Resolver Server.
type ServerConfig struct {
	ListenAddr     string
	ListenAddrs    []string
	Upstreams      []string
	QueryTimeout   time.Duration
	CacheEntries   int
	MaxConcurrency int
	BlockAds       bool
	BlocklistPath  string
}

// Server manages UDP/TCP listener sockets, cache, ad filter, and upstream DoH/DoT resolution.
type Server struct {
	cfg          ServerConfig
	pcs          []net.PacketConn
	pc           net.PacketConn // Primary connection pointer for backwards compatibility
	tcpListeners []net.Listener
	cache        *Cache
	filter       *Filter
	resolver     *Resolver
	events       chan DNSEvent
	sem          chan struct{}
	closeOnce    sync.Once
	stopChan     chan struct{}
	wg           sync.WaitGroup
}

// NewServer creates a new DNS Resolver Server instance.
func NewServer(cfg ServerConfig) (*Server, error) {
	if len(cfg.ListenAddrs) == 0 {
		if cfg.ListenAddr != "" {
			cfg.ListenAddrs = []string{cfg.ListenAddr}
		} else {
			cfg.ListenAddrs = []string{"127.0.0.1:53"}
		}
	}
	if cfg.ListenAddr == "" && len(cfg.ListenAddrs) > 0 {
		cfg.ListenAddr = cfg.ListenAddrs[0]
	}

	if cfg.QueryTimeout <= 0 {
		cfg.QueryTimeout = 2 * time.Second
	}
	if cfg.CacheEntries <= 0 {
		cfg.CacheEntries = 2048
	}
	if cfg.MaxConcurrency <= 0 {
		cfg.MaxConcurrency = defaultMaxConcurrency
	}

	var flt *Filter
	if cfg.BlockAds {
		flt = NewFilter()
		if cfg.BlocklistPath != "" {
			count, err := flt.LoadFile(cfg.BlocklistPath)
			if err != nil {
				log.Printf("Warning: error loading DNS blocklist from %s: %v", cfg.BlocklistPath, err)
			} else {
				log.Printf("SUCCESS: DNS Ad & Malware Blocker ACTIVE (%d rules loaded from %s)", count, cfg.BlocklistPath)
			}
		}
	}

	return &Server{
		cfg:      cfg,
		cache:    NewCache(cfg.CacheEntries),
		filter:   flt,
		resolver: NewResolver(cfg.Upstreams, cfg.QueryTimeout),
		events:   make(chan DNSEvent, 100),
		sem:      make(chan struct{}, cfg.MaxConcurrency),
		stopChan: make(chan struct{}),
	}, nil
}

// Events returns a receive-only channel for DNS telemetry events.
func (s *Server) Events() <-chan DNSEvent {
	return s.events
}

// Cache returns a pointer to the in-memory cache for inspection or testing.
func (s *Server) Cache() *Cache {
	return s.cache
}

// Filter returns a pointer to the ad filter for inspection or testing.
func (s *Server) Filter() *Filter {
	return s.filter
}

// Upstreams returns the normalized DoH/DoT upstream endpoints configured on this server.
func (s *Server) Upstreams() []string {
	out := make([]string, len(s.resolver.upstreams))
	copy(out, s.resolver.upstreams)
	return out
}

// Start opens UDP and TCP listener sockets and processes incoming queries asynchronously.
func (s *Server) Start() error {
	cleanupOpened := func() {
		for _, opened := range s.pcs {
			_ = opened.Close()
		}
		for _, ln := range s.tcpListeners {
			_ = ln.Close()
		}
		s.pcs = nil
		s.tcpListeners = nil
	}

	for _, addr := range s.cfg.ListenAddrs {
		pc, err := net.ListenPacket("udp", addr)
		if err != nil {
			cleanupOpened()
			return fmt.Errorf("failed to bind UDP DNS listener on %s: %w", addr, err)
		}
		s.pcs = append(s.pcs, pc)

		tcpAddr := pc.LocalAddr().String()
		ln, err := net.Listen("tcp", tcpAddr)
		if err != nil {
			cleanupOpened()
			return fmt.Errorf("failed to bind TCP DNS listener on %s: %w", tcpAddr, err)
		}
		s.tcpListeners = append(s.tcpListeners, ln)

		log.Printf("SUCCESS: DNS Resolver ACTIVE on [%s] (UDP+TCP, Cache: %d entries)", tcpAddr, s.cfg.CacheEntries)
	}

	if len(s.pcs) > 0 {
		s.pc = s.pcs[0]
	}

	// Goroutine for periodic cache pruning every 1 minute
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(1 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				s.cache.Prune()
			case <-s.stopChan:
				return
			}
		}
	}()

	for _, pc := range s.pcs {
		s.wg.Add(1)
		go s.serveConn(pc)
	}
	for _, ln := range s.tcpListeners {
		s.wg.Add(1)
		go s.serveTCP(ln)
	}

	return nil
}

func (s *Server) serveConn(pc net.PacketConn) {
	defer s.wg.Done()
	buf := make([]byte, 4096)

	for {
		n, clientAddr, err := pc.ReadFrom(buf)
		if err != nil {
			select {
			case <-s.stopChan:
				return
			default:
				continue
			}
		}

		queryData := make([]byte, n)
		copy(queryData, buf[:n])

		select {
		case s.sem <- struct{}{}:
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				defer func() { <-s.sem }()
				s.handleQuery(pc, clientAddr, queryData)
			}()
		default:
			if len(queryData) >= 12 {
				clientTID := binary.BigEndian.Uint16(queryData[0:2])
				if failResp := BuildServFailResponse(queryData, clientTID); failResp != nil {
					_, _ = pc.WriteTo(failResp, clientAddr)
				}
			}
		}
	}
}

func (s *Server) serveTCP(ln net.Listener) {
	defer s.wg.Done()

	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-s.stopChan:
				return
			default:
				continue
			}
		}

		select {
		case s.sem <- struct{}{}:
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				defer func() { <-s.sem }()
				s.handleTCPConn(conn)
			}()
		default:
			_ = conn.Close()
		}
	}
}

func (s *Server) handleTCPConn(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(s.cfg.QueryTimeout + 2*time.Second))

	var lenBuf [2]byte
	if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
		return
	}
	queryLen := int(binary.BigEndian.Uint16(lenBuf[:]))
	if queryLen < 12 || queryLen > 4096 {
		return
	}

	queryData := make([]byte, queryLen)
	if _, err := io.ReadFull(conn, queryData); err != nil {
		return
	}

	resp := s.resolveQuery(conn.RemoteAddr().String(), queryData)
	if len(resp) == 0 || len(resp) > 65535 {
		return
	}

	binary.BigEndian.PutUint16(lenBuf[:], uint16(len(resp)))
	_, _ = conn.Write(lenBuf[:])
	_, _ = conn.Write(resp)
}

func (s *Server) handleQuery(pc net.PacketConn, clientAddr net.Addr, queryData []byte) {
	resp := s.resolveQuery(clientAddr.String(), queryData)
	if len(resp) > 0 {
		_, _ = pc.WriteTo(resp, clientAddr)
	}
}

func (s *Server) resolveQuery(clientAddr string, queryData []byte) []byte {
	if len(queryData) < 12 {
		return nil
	}

	start := time.Now()
	clientTID := binary.BigEndian.Uint16(queryData[0:2])
	domain, qtype, err := ExtractQuestion(queryData)
	if err != nil {
		domain = "malformed"
	}

	// 1. Check Ad & Malware Filter (Sinkhole 0.0.0.0 / ::)
	if s.filter != nil && s.filter.IsBlocked(domain) {
		sinkhole := BuildSinkholeResponse(queryData, clientTID, qtype)
		if sinkhole != nil {
			s.emitEvent(clientAddr, domain+" (blocked)", time.Since(start), true)
			return sinkhole
		}
	}

	// 2. Check in-memory cache
	cacheKey := CacheKey(domain, qtype)
	if cachedResp, hit := s.cache.Get(cacheKey, clientTID); hit {
		s.emitEvent(clientAddr, domain+" (cache)", time.Since(start), true)
		return cachedResp
	}

	// 3. Query upstream DoH/DoT with fallback
	ctx, cancel := context.WithTimeout(context.Background(), s.cfg.QueryTimeout)
	defer cancel()

	resp, _, err := s.resolver.Query(ctx, queryData)
	if err != nil {
		s.emitEvent(clientAddr, domain, time.Since(start), false)
		return BuildServFailResponse(queryData, clientTID)
	}

	// 4. Store in cache if response is valid (including NXDOMAIN negative caching, RFC 2308)
	ttl := ExtractTTL(resp)
	if len(resp) >= 4 && (resp[3]&0x0F == 3) { // RCODE == 3 (NXDOMAIN)
		if ttl == 0 || ttl > 60*time.Second {
			ttl = 60 * time.Second
		}
	}
	s.cache.Set(cacheKey, resp, ttl)

	s.emitEvent(clientAddr, domain, time.Since(start), true)
	return resp
}

func (s *Server) emitEvent(clientIP, domain string, latency time.Duration, success bool) {
	select {
	case s.events <- DNSEvent{
		ClientIP: clientIP,
		Domain:   domain,
		Latency:  latency,
		Success:  success,
	}:
	default:
	}
}

// Close terminates all UDP and TCP sockets and stops all resolver goroutines.
func (s *Server) Close() error {
	var firstErr error
	s.closeOnce.Do(func() {
		close(s.stopChan)
		for _, pc := range s.pcs {
			if pc != nil {
				if err := pc.Close(); err != nil && firstErr == nil {
					firstErr = err
				}
			}
		}
		for _, ln := range s.tcpListeners {
			if ln != nil {
				if err := ln.Close(); err != nil && firstErr == nil {
					firstErr = err
				}
			}
		}
		s.wg.Wait()
	})
	return firstErr
}

// StartDoHServer is a backward-compatible adapter for the legacy entry point.
func StartDoHServer(listenAddr string, stopChan <-chan struct{}, eventChan chan<- DNSEvent) error {
	srv, err := NewServer(ServerConfig{
		ListenAddr: listenAddr,
	})
	if err != nil {
		return err
	}
	if err := srv.Start(); err != nil {
		return err
	}

	if eventChan != nil {
		go func() {
			for ev := range srv.Events() {
				select {
				case eventChan <- ev:
				default:
				}
			}
		}()
	}

	<-stopChan
	return srv.Close()
}
