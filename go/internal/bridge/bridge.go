// Package bridge exposes the local ADB port (127.0.0.1:5555) on a tailnet via tsnet.
package bridge

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/GeniusJunP/tailwatch/internal/androidbind"
	"tailscale.com/client/local"
	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tsnet"
	"tailscale.com/types/key"
	"tailscale.com/util/dnsname"
)

const (
	// DefaultHostname is the tailnet hostname used when neither a configured name nor a usable device
	// model is available.
	DefaultHostname = "tailwatch"
	// ADBPort is both the local adbd port and the port exposed on the tailnet.
	ADBPort = 5555

	// PathDirect and PathPeerRelay are Conn.Path values; a DERP path is "DERP <region>".
	PathDirect    = "direct"
	PathPeerRelay = "peer relay"

	defaultStatsInterval = time.Second
	dialTimeout          = 5 * time.Second
	keepAlivePeriod      = 30 * time.Second
	whoIsTimeout         = 2 * time.Second
)

var (
	defaultListenAddr = ":" + strconv.Itoa(ADBPort)
	defaultTargetAddr = net.JoinHostPort("127.0.0.1", strconv.Itoa(ADBPort))
)

// State is the bridge lifecycle state reported to the UI.
type State string

const (
	StateStopped       State = "stopped"
	StateStarting      State = "starting"
	StateNeedsLogin    State = "needs_login"
	StateNeedsApproval State = "needs_approval"
	StateRunning       State = "running"
	// StateTailscaleStopped means tsnet is up but the backend reports ipn.Stopped
	// (WantRunning=false), so the node is offline on the tailnet.
	StateTailscaleStopped State = "tailscale_stopped"
	// StateError means Start failed; LastError holds the cause.
	StateError State = "error"
)

// Config configures a Bridge instance.
type Config struct {
	Hostname   string
	StateDir   string
	AuthKey    string
	ListenAddr string // default ":5555"
	TargetAddr string // default "127.0.0.1:5555"
	Logf       func(format string, args ...any)
	DebugLogf  func(format string, args ...any)
	// OnStatus receives a snapshot on every state change. Calls are serialized and
	// delivered in order. It must not call Start or Stop: Stop waits for the
	// goroutines that invoke OnStatus.
	OnStatus func(Status)
	// StatsInterval is the traffic sampling period while connections are active.
	StatsInterval time.Duration
}

// Conn describes one relayed ADB connection.
type Conn struct {
	Peer string // tailnet node name of the client, empty until WhoIs resolves
	Path string // "direct", "peer relay" or "DERP <region>"
}

// Status is a snapshot of the bridge.
type Status struct {
	State     State
	Hostname  string // short tailnet hostname
	Tailnet   string // MagicDNS suffix, e.g. "example.ts.net"
	IPv4      string
	IPv6      string
	Endpoint  string // "host:port" for adb connect, IPv4 preferred
	HomeDERP  string // home DERP region name
	Iface     string // OS default route interface reported via NetworkChanged
	AuthURL   string // login URL while State is StateNeedsLogin
	Conns     []Conn
	TxBytes   int64 // bytes sent to tailnet clients since Start
	RxBytes   int64 // bytes received from tailnet clients since Start
	TxBitrate int64 // bits per second over the last sampling period
	RxBitrate int64
	LastError string
}

type selfInfo struct {
	hostname string
	tailnet  string
	ipv4     netip.Addr
	ipv6     netip.Addr
	homeDERP string
	authURL  string
}

type relaySession struct {
	id       uint64
	client   net.Conn
	upstream net.Conn
	peer     string
	peerKey  key.NodePublic
	path     string
}

// Bridge relays tailnet TCP connections on ListenAddr to TargetAddr.
type Bridge struct {
	cfg       Config
	logf      func(format string, args ...any)
	debugLogf func(format string, args ...any)
	dialer    func(ctx context.Context, network, addr string) (net.Conn, error)

	mu        sync.Mutex
	state     State
	lastError string
	self      selfInfo
	iface     string
	txRate    int64
	rxRate    int64
	srv       *tsnet.Server
	lc        *local.Client
	cancel    context.CancelFunc
	sessions  map[*relaySession]struct{}
	nextID    uint64

	wg      sync.WaitGroup
	txBytes atomic.Int64
	rxBytes atomic.Int64
	// connsChanged wakes statsLoop when the number of relayed sessions changes.
	connsChanged chan struct{}

	emitMu sync.Mutex

	derpMu      sync.Mutex
	derpRegions map[string]string // region code -> region name
}

func New(cfg Config) (*Bridge, error) {
	if strings.TrimSpace(cfg.Hostname) == "" {
		return nil, errors.New("hostname is required")
	}
	if strings.TrimSpace(cfg.StateDir) == "" {
		return nil, errors.New("stateDir is required")
	}
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = defaultListenAddr
	}
	if cfg.TargetAddr == "" {
		cfg.TargetAddr = defaultTargetAddr
	}
	if cfg.StatsInterval <= 0 {
		cfg.StatsInterval = defaultStatsInterval
	}
	logf := cfg.Logf
	if logf == nil {
		logf = log.Printf
	}
	debugLogf := cfg.DebugLogf
	if debugLogf == nil {
		debugLogf = func(string, ...any) {}
	}
	d := &net.Dialer{Timeout: dialTimeout, KeepAlive: keepAlivePeriod}
	return &Bridge{
		cfg:          cfg,
		logf:         logf,
		debugLogf:    debugLogf,
		dialer:       d.DialContext,
		state:        StateStopped,
		sessions:     make(map[*relaySession]struct{}),
		connsChanged: make(chan struct{}, 1),
		derpRegions:  make(map[string]string),
	}, nil
}

// HostnameFromModel derives a tailnet hostname from a device model name such as "Pixel Watch 5"
// ("pixel-watch-5"), falling back to DefaultHostname when nothing usable remains.
func HostnameFromModel(model string) string {
	if h := dnsname.SanitizeHostname(model); h != "" {
		return h
	}
	return DefaultHostname
}

// Hostname returns the configured tailnet hostname.
func (b *Bridge) Hostname() string { return b.cfg.Hostname }

// Start brings up tsnet and the tailnet listener. Login and connection progress is
// reported asynchronously through Config.OnStatus. On failure the state becomes
// StateError and the same error is returned.
func (b *Bridge) Start() error {
	runCtx, cancel := context.WithCancel(context.Background())
	b.mu.Lock()
	if b.cancel != nil {
		b.mu.Unlock()
		cancel()
		return errors.New("bridge is already started")
	}
	b.cancel = cancel
	b.state = StateStarting
	b.lastError = ""
	b.self = selfInfo{}
	b.txRate, b.rxRate = 0, 0
	b.mu.Unlock()
	b.txBytes.Store(0)
	b.rxBytes.Store(0)
	b.emit()

	srv := &tsnet.Server{
		Hostname: b.cfg.Hostname,
		Dir:      b.cfg.StateDir,
		AuthKey:  b.cfg.AuthKey,
		UserLogf: b.logf,
		Logf:     b.debugLogf,
	}
	if err := srv.Start(); err != nil {
		return b.failStart(runCtx, srv, fmt.Errorf("tsnet start: %w", err))
	}
	lc, err := srv.LocalClient()
	if err != nil {
		return b.failStart(runCtx, srv, fmt.Errorf("tsnet local client: %w", err))
	}
	ln, err := srv.Listen("tcp", b.cfg.ListenAddr)
	if err != nil {
		return b.failStart(runCtx, srv, fmt.Errorf("tsnet listen %s: %w", b.cfg.ListenAddr, err))
	}

	b.mu.Lock()
	if runCtx.Err() != nil {
		// Stop ran while tsnet was starting; it could not see srv yet.
		b.mu.Unlock()
		_ = ln.Close()
		_ = srv.Close()
		return context.Canceled
	}
	b.srv = srv
	b.lc = lc
	b.launchLocked(runCtx, ln, lc)
	b.mu.Unlock()
	return nil
}

// launchLocked starts the serving goroutines. b.mu must be held so that wg.Add
// happens before a concurrent Stop reaches wg.Wait.
func (b *Bridge) launchLocked(ctx context.Context, ln net.Listener, lc *local.Client) {
	closeLn := context.AfterFunc(ctx, func() { _ = ln.Close() })
	b.wg.Add(2)
	go func() {
		defer b.wg.Done()
		defer closeLn()
		b.serveListener(ctx, ln)
	}()
	go func() {
		defer b.wg.Done()
		b.statsLoop(ctx)
	}()
	if lc != nil {
		b.wg.Add(1)
		go func() {
			defer b.wg.Done()
			b.watchIPN(ctx, lc)
		}()
	}
}

func (b *Bridge) failStart(runCtx context.Context, srv *tsnet.Server, err error) error {
	_ = srv.Close()
	b.mu.Lock()
	if runCtx.Err() != nil {
		b.mu.Unlock()
		return err
	}
	b.cancel()
	b.cancel = nil
	b.state = StateError
	b.lastError = err.Error()
	b.mu.Unlock()
	b.logf("bridge start failed: %v", err)
	b.emit()
	return err
}

// NetworkChanged reports an Android default network transition to netmon so that
// tsnet rebinds immediately instead of waiting for its polling interval.
// Empty ifName means no network is available.
func (b *Bridge) NetworkChanged(ifName, gateway string) {
	androidbind.UpdateDefaultRoute(ifName, gateway)
	b.mu.Lock()
	b.iface = ifName
	srv := b.srv
	b.mu.Unlock()
	if srv != nil {
		if nm, ok := srv.Sys().NetMon.GetOK(); ok && nm != nil {
			nm.InjectEvent()
		}
	}
	b.emit()
}

// Stop closes the listener, all relayed connections, and the tsnet server.
func (b *Bridge) Stop() error {
	b.mu.Lock()
	cancel, srv := b.cancel, b.srv
	b.cancel, b.srv, b.lc = nil, nil, nil
	b.mu.Unlock()
	if cancel == nil {
		return nil
	}

	cancel()
	b.closeAllSessions()
	b.wg.Wait()

	var closeErr error
	if srv != nil {
		closeErr = srv.Close()
	}
	b.mu.Lock()
	b.state = StateStopped
	b.lastError = ""
	b.self = selfInfo{}
	b.txRate, b.rxRate = 0, 0
	b.mu.Unlock()
	b.emit()
	return closeErr
}

// Status returns a snapshot of the bridge state.
func (b *Bridge) Status() Status {
	b.mu.Lock()
	defer b.mu.Unlock()
	port := ADBPort
	if _, p, err := net.SplitHostPort(b.cfg.ListenAddr); err == nil {
		port, _ = strconv.Atoi(p)
	}
	st := Status{
		State:     b.state,
		Hostname:  cmp.Or(b.self.hostname, b.cfg.Hostname),
		Tailnet:   b.self.tailnet,
		HomeDERP:  b.self.homeDERP,
		Iface:     b.iface,
		TxBytes:   b.txBytes.Load(),
		RxBytes:   b.rxBytes.Load(),
		TxBitrate: b.txRate,
		RxBitrate: b.rxRate,
		LastError: b.lastError,
	}
	if b.state == StateNeedsLogin {
		st.AuthURL = b.self.authURL
	}
	if b.self.ipv4.IsValid() {
		st.IPv4 = b.self.ipv4.String()
	}
	if b.self.ipv6.IsValid() {
		st.IPv6 = b.self.ipv6.String()
	}
	if ip := cmp.Or(st.IPv4, st.IPv6); ip != "" {
		st.Endpoint = net.JoinHostPort(ip, strconv.Itoa(port))
	}
	sessions := make([]*relaySession, 0, len(b.sessions))
	for s := range b.sessions {
		sessions = append(sessions, s)
	}
	slices.SortFunc(sessions, func(x, y *relaySession) int { return cmp.Compare(x.id, y.id) })
	for _, s := range sessions {
		st.Conns = append(st.Conns, Conn{Peer: s.peer, Path: s.path})
	}
	return st
}

func (b *Bridge) emit() {
	if b.cfg.OnStatus == nil {
		return
	}
	// Taking the snapshot under emitMu keeps delivered snapshots in causal order
	// even when IPN, stats, and connection goroutines emit concurrently.
	b.emitMu.Lock()
	defer b.emitMu.Unlock()
	b.cfg.OnStatus(b.Status())
}

func (b *Bridge) watchIPN(ctx context.Context, lc *local.Client) {
	for ctx.Err() == nil {
		watcher, err := lc.WatchIPNBus(ctx, ipn.NotifyInitialState|ipn.NotifyInitialStatus)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			b.logf("watch IPN bus: %v", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
				continue
			}
		}
		for {
			n, err := watcher.Next()
			if err != nil {
				_ = watcher.Close()
				if ctx.Err() == nil {
					b.logf("IPN bus: %v", err)
				}
				break
			}
			b.applyIPNNotify(ctx, lc, n)
		}
	}
}

func (b *Bridge) applyIPNNotify(ctx context.Context, lc *local.Client, n ipn.Notify) {
	changed := false
	b.mu.Lock()
	if n.State != nil {
		b.state = stateFromIPN(*n.State)
		if b.state == StateRunning {
			b.lastError = ""
		}
		changed = true
	}
	if n.ErrMessage != nil && *n.ErrMessage != "" {
		b.lastError = *n.ErrMessage
		changed = true
	}
	b.mu.Unlock()

	if n.State != nil || n.SelfChange != nil || n.InitialStatus != nil || n.BrowseToURL != nil {
		b.refreshSelf(ctx, lc)
		changed = true
	}
	if changed {
		b.emit()
	}
}

func stateFromIPN(s ipn.State) State {
	switch s {
	case ipn.Running:
		return StateRunning
	case ipn.NeedsLogin:
		return StateNeedsLogin
	case ipn.NeedsMachineAuth:
		return StateNeedsApproval
	case ipn.Stopped:
		return StateTailscaleStopped
	case ipn.NoState, ipn.Starting:
		return StateStarting
	default:
		return State(strings.ToLower(s.String()))
	}
}

func (b *Bridge) refreshSelf(ctx context.Context, lc *local.Client) {
	st, err := lc.StatusWithoutPeers(ctx)
	if err != nil {
		if ctx.Err() == nil {
			b.logf("tailscale status: %v", err)
		}
		return
	}
	info := selfInfo{authURL: st.AuthURL}
	if st.CurrentTailnet != nil {
		info.tailnet = st.CurrentTailnet.MagicDNSSuffix
	}
	if st.Self != nil {
		host, suffix := splitDNSName(st.Self.DNSName)
		info.hostname = host
		info.tailnet = cmp.Or(info.tailnet, suffix)
		info.homeDERP = b.derpRegionName(ctx, lc, st.Self.Relay)
	}
	info.ipv4, info.ipv6 = pickIPs(st.TailscaleIPs)
	b.mu.Lock()
	b.self = info
	b.mu.Unlock()
}

// splitDNSName splits "host.example.ts.net." into "host" and "example.ts.net".
func splitDNSName(fqdn string) (host, suffix string) {
	fqdn = strings.TrimSuffix(fqdn, ".")
	host, suffix, _ = strings.Cut(fqdn, ".")
	return host, suffix
}

func pickIPs(ips []netip.Addr) (v4, v6 netip.Addr) {
	for _, ip := range ips {
		switch {
		case ip.Is4() && !v4.IsValid():
			v4 = ip
		case ip.Is6() && !v6.IsValid():
			v6 = ip
		}
	}
	return v4, v6
}

// derpRegionName resolves a DERP region code to its display name, falling back to
// the code itself when the DERP map is unavailable.
func (b *Bridge) derpRegionName(ctx context.Context, lc *local.Client, code string) string {
	if code == "" {
		return ""
	}
	b.derpMu.Lock()
	defer b.derpMu.Unlock()
	if name, ok := b.derpRegions[code]; ok {
		return name
	}
	dm, err := lc.CurrentDERPMap(ctx)
	if err != nil || dm == nil {
		if err != nil && ctx.Err() == nil {
			b.logf("DERP map: %v", err)
		}
		return code
	}
	for _, r := range dm.Regions {
		if r != nil {
			b.derpRegions[r.RegionCode] = cmp.Or(r.RegionName, r.RegionCode)
		}
	}
	return cmp.Or(b.derpRegions[code], code)
}

func describePath(ps *ipnstate.PeerStatus, regionName func(code string) string) string {
	switch {
	case ps == nil:
		return ""
	case ps.CurAddr != "":
		return PathDirect
	case ps.PeerRelay != "":
		return PathPeerRelay
	case ps.Relay != "":
		return "DERP " + regionName(ps.Relay)
	default:
		return ""
	}
}

func (b *Bridge) serveListener(ctx context.Context, ln net.Listener) {
	backoff := 50 * time.Millisecond
	for {
		client, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			b.logf("accept: %v", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, 2*time.Second)
			continue
		}
		backoff = 50 * time.Millisecond
		// This goroutine is itself counted in wg, so the counter is non-zero here.
		b.wg.Add(1)
		go func() {
			defer b.wg.Done()
			b.handleConn(ctx, client)
		}()
	}
}

func (b *Bridge) handleConn(ctx context.Context, client net.Conn) {
	defer client.Close()

	dialCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	upstream, err := b.dialer(dialCtx, "tcp", b.cfg.TargetAddr)
	cancel()
	if err != nil {
		b.logf("dial local ADB %s: %v", b.cfg.TargetAddr, err)
		return
	}
	defer upstream.Close()

	s := &relaySession{client: client, upstream: upstream}
	if !b.addSession(ctx, s) {
		return
	}
	defer b.removeSession(s)

	b.mu.Lock()
	lc := b.lc
	b.mu.Unlock()
	if lc != nil {
		b.wg.Add(1)
		go func() {
			defer b.wg.Done()
			b.identifyPeer(ctx, lc, s)
		}()
	}

	relay(client, upstream, &b.txBytes, &b.rxBytes)
}

// addSession registers s unless Stop has begun. Checking ctx under b.mu pairs with
// closeAllSessions, which runs after cancel and takes b.mu.
func (b *Bridge) addSession(ctx context.Context, s *relaySession) bool {
	b.mu.Lock()
	if ctx.Err() != nil {
		b.mu.Unlock()
		return false
	}
	b.nextID++
	s.id = b.nextID
	b.sessions[s] = struct{}{}
	b.mu.Unlock()
	b.signalConnsChanged()
	return true
}

func (b *Bridge) removeSession(s *relaySession) {
	b.mu.Lock()
	delete(b.sessions, s)
	b.mu.Unlock()
	b.signalConnsChanged()
}

func (b *Bridge) signalConnsChanged() {
	select {
	case b.connsChanged <- struct{}{}:
	default:
	}
}

func (b *Bridge) closeAllSessions() {
	b.mu.Lock()
	conns := make([]net.Conn, 0, 2*len(b.sessions))
	for s := range b.sessions {
		conns = append(conns, s.client, s.upstream)
	}
	b.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

// identifyPeer resolves the client node via WhoIs. It runs apart from the relay so
// WhoIs latency never delays the ADB handshake.
func (b *Bridge) identifyPeer(ctx context.Context, lc *local.Client, s *relaySession) {
	remote := s.client.RemoteAddr().String()
	whoCtx, cancel := context.WithTimeout(ctx, whoIsTimeout)
	defer cancel()
	who, err := lc.WhoIs(whoCtx, remote)
	if err != nil {
		b.logf("ADB connection from %s (whois: %v)", remote, err)
		return
	}
	peer := peerDisplayName(who, remote)
	b.logf("ADB connection from %s peer=%s", remote, peer)
	b.mu.Lock()
	s.peer = peer
	if who.Node != nil {
		s.peerKey = who.Node.Key
	}
	b.mu.Unlock()
	if who.Node != nil {
		b.refreshPaths(ctx, lc)
	}
	b.emit()
}

// peerDisplayName names the client of an ADB connection for the UI.
//
// Node.Name is the MagicDNS FQDN, whose first label is the device name, both for devices of this
// tailnet and for nodes shared into it. A device of a user this node is shared with has no MagicDNS
// name here, and the control server replaces its hostname (and so ComputedName) with a placeholder
// ("device-of-shared-to-user"), so its user's login is the only meaningful name. Hostinfo is used
// only when there is neither, and the IP address when WhoIs gave nothing usable.
func peerDisplayName(who *apitype.WhoIsResponse, remoteAddr string) string {
	if who.Node != nil {
		if host, _ := splitDNSName(who.Node.Name); host != "" {
			return host
		}
	}
	if who.UserProfile != nil {
		if p := cmp.Or(who.UserProfile.LoginName, who.UserProfile.DisplayName); p != "" {
			return p
		}
	}
	if who.Node != nil && who.Node.Hostinfo.Valid() {
		if h := who.Node.Hostinfo.Hostname(); h != "" {
			return h
		}
	}
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		return host
	}
	return remoteAddr
}

// refreshPaths updates how each identified peer is reached (direct, peer relay, DERP).
func (b *Bridge) refreshPaths(ctx context.Context, lc *local.Client) {
	b.mu.Lock()
	keys := make(map[*relaySession]key.NodePublic, len(b.sessions))
	for s := range b.sessions {
		if !s.peerKey.IsZero() {
			keys[s] = s.peerKey
		}
	}
	b.mu.Unlock()
	if len(keys) == 0 {
		return
	}
	st, err := lc.Status(ctx)
	if err != nil {
		if ctx.Err() == nil {
			b.logf("tailscale status: %v", err)
		}
		return
	}
	regionName := func(code string) string { return b.derpRegionName(ctx, lc, code) }
	paths := make(map[*relaySession]string, len(keys))
	for s, k := range keys {
		paths[s] = describePath(st.Peer[k], regionName)
	}
	b.mu.Lock()
	for s, p := range paths {
		s.path = p
	}
	b.mu.Unlock()
}

// statsLoop samples traffic counters while at least one session is active and
// emits status on every sample and on session count changes.
func (b *Bridge) statsLoop(ctx context.Context) {
	var (
		ticker         *time.Ticker
		tickC          <-chan time.Time
		lastTx, lastRx int64
		lastAt         time.Time
	)
	stopTicker := func() {
		if ticker != nil {
			ticker.Stop()
			ticker, tickC = nil, nil
		}
	}
	defer stopTicker()
	for {
		select {
		case <-ctx.Done():
			return
		case <-b.connsChanged:
			b.mu.Lock()
			active := len(b.sessions)
			b.mu.Unlock()
			switch {
			case active > 0 && ticker == nil:
				ticker = time.NewTicker(b.cfg.StatsInterval)
				tickC = ticker.C
				lastTx, lastRx, lastAt = b.txBytes.Load(), b.rxBytes.Load(), time.Now()
			case active == 0 && ticker != nil:
				stopTicker()
				b.mu.Lock()
				b.txRate, b.rxRate = 0, 0
				b.mu.Unlock()
			}
			b.emit()
		case now := <-tickC:
			tx, rx := b.txBytes.Load(), b.rxBytes.Load()
			secs := now.Sub(lastAt).Seconds()
			if secs <= 0 {
				continue
			}
			txRate := int64(float64(tx-lastTx) * 8 / secs)
			rxRate := int64(float64(rx-lastRx) * 8 / secs)
			lastTx, lastRx, lastAt = tx, rx, now
			b.mu.Lock()
			b.txRate, b.rxRate = txRate, rxRate
			lc := b.lc
			b.mu.Unlock()
			if lc != nil {
				b.refreshPaths(ctx, lc)
			}
			b.emit()
		}
	}
}

type closeWriter interface {
	CloseWrite() error
}

type countingWriter struct {
	w io.Writer
	n *atomic.Int64
}

func (c countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n.Add(int64(n))
	return n, err
}

// relay copies in both directions until both halves finish. tx counts bytes
// written to client, rx counts bytes written to upstream.
func relay(client, upstream net.Conn, tx, rx *atomic.Int64) {
	var wg sync.WaitGroup
	copyHalf := func(dst net.Conn, src net.Conn, n *atomic.Int64) {
		defer wg.Done()
		_, _ = io.Copy(countingWriter{w: dst, n: n}, src)
		if cw, ok := dst.(closeWriter); ok {
			_ = cw.CloseWrite()
		}
	}
	wg.Add(2)
	go copyHalf(client, upstream, tx)
	go copyHalf(upstream, client, rx)
	wg.Wait()
}
