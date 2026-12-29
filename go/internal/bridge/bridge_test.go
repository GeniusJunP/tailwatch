package bridge

import (
	"context"
	"io"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
)

// startWithListener runs the relay on a plain TCP listener without tsnet.
func startWithListener(t *testing.T, b *Bridge, ln net.Listener) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	b.mu.Lock()
	b.cancel = cancel
	b.state = StateRunning
	b.launchLocked(ctx, ln, nil)
	b.mu.Unlock()
}

func newTestBridge(t *testing.T, target string, onStatus func(Status)) *Bridge {
	t.Helper()
	b, err := New(Config{
		Hostname:      "test-watch",
		StateDir:      t.TempDir(),
		TargetAddr:    target,
		Logf:          func(string, ...any) {},
		OnStatus:      onStatus,
		StatsInterval: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return b
}

func listenLocal(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	return ln
}

func TestRelaysAndStopsCleanly(t *testing.T) {
	echoLn := startEchoServer(t, "adb:")
	defer echoLn.Close()

	b := newTestBridge(t, echoLn.Addr().String(), nil)
	ln := listenLocal(t)
	startWithListener(t, b, ln)

	if got := roundTrip(t, ln.Addr().String(), "hello"); got != "adb:hello" {
		t.Fatalf("roundTrip = %q, want %q", got, "adb:hello")
	}
	if err := b.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if st := b.Status(); st.State != StateStopped || len(st.Conns) != 0 {
		t.Fatalf("post-Stop status = %+v", st)
	}
}

func TestConcurrentStopClosesActiveConnection(t *testing.T) {
	blockLn := startSinkServer(t)
	defer blockLn.Close()

	b := newTestBridge(t, blockLn.Addr().String(), nil)
	ln := listenLocal(t)
	startWithListener(t, b, ln)

	c, err := net.DialTimeout("tcp", ln.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	waitFor(t, func() bool { return len(b.Status().Conns) == 1 })

	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = b.Stop()
		}()
	}
	wg.Wait()

	if st := b.Status(); st.State != StateStopped || len(st.Conns) != 0 {
		t.Fatalf("post-Stop status = %+v", st)
	}
}

func TestReportsTrafficWhileConnectionIsActive(t *testing.T) {
	echoLn := startEchoServer(t, "")
	defer echoLn.Close()

	var mu sync.Mutex
	var snaps []Status
	b := newTestBridge(t, echoLn.Addr().String(), func(st Status) {
		mu.Lock()
		snaps = append(snaps, st)
		mu.Unlock()
	})
	ln := listenLocal(t)
	startWithListener(t, b, ln)
	defer b.Stop()

	c, err := net.DialTimeout("tcp", ln.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	// Write only after statsLoop has taken its baseline sample for the session.
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(snaps) > 0 && len(snaps[len(snaps)-1].Conns) == 1
	})
	payload := make([]byte, 64<<10)
	if _, err := c.Write(payload); err != nil {
		t.Fatalf("write: %v", err)
	}
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, st := range snaps {
			if len(st.Conns) == 1 && st.RxBitrate > 0 && st.RxBytes == int64(len(payload)) {
				return true
			}
		}
		return false
	})

	_ = c.(*net.TCPConn).CloseWrite()
	if _, err := io.ReadAll(c); err != nil {
		t.Fatalf("read: %v", err)
	}
	c.Close()
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		last := snaps[len(snaps)-1]
		return len(last.Conns) == 0 && last.TxBitrate == 0 && last.RxBitrate == 0 &&
			last.TxBytes == int64(len(payload)) && last.RxBytes == int64(len(payload))
	})
}

func TestStateFromIPNKeepsStoppedDistinct(t *testing.T) {
	cases := map[ipn.State]State{
		ipn.NoState:          StateStarting,
		ipn.Starting:         StateStarting,
		ipn.NeedsLogin:       StateNeedsLogin,
		ipn.NeedsMachineAuth: StateNeedsApproval,
		ipn.Running:          StateRunning,
		ipn.Stopped:          StateTailscaleStopped,
	}
	for in, want := range cases {
		if got := stateFromIPN(in); got != want {
			t.Errorf("stateFromIPN(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestDescribePath(t *testing.T) {
	names := func(code string) string { return map[string]string{"tok": "Tokyo"}[code] }
	cases := []struct {
		ps   *ipnstate.PeerStatus
		want string
	}{
		{nil, ""},
		{&ipnstate.PeerStatus{CurAddr: "192.0.2.1:41641", Relay: "tok"}, "direct"},
		{&ipnstate.PeerStatus{PeerRelay: "192.0.2.9:7777:1", Relay: "tok"}, "peer relay"},
		{&ipnstate.PeerStatus{Relay: "tok"}, "DERP Tokyo"},
		{&ipnstate.PeerStatus{}, ""},
	}
	for _, c := range cases {
		if got := describePath(c.ps, names); got != c.want {
			t.Errorf("describePath(%+v) = %q, want %q", c.ps, got, c.want)
		}
	}
}

func TestStatusPrefersIPv4Endpoint(t *testing.T) {
	b := newTestBridge(t, "127.0.0.1:1", nil)
	v4, v6 := pickIPs([]netip.Addr{
		netip.MustParseAddr("fd7a:115c:a1e0::1"),
		netip.MustParseAddr("100.64.0.1"),
	})
	host, tailnet := splitDNSName("pixel-watch-5.example.ts.net.")
	b.self = selfInfo{hostname: host, tailnet: tailnet, ipv4: v4, ipv6: v6}

	st := b.Status()
	if st.Endpoint != "100.64.0.1:5555" || st.IPv6 != "fd7a:115c:a1e0::1" {
		t.Fatalf("endpoint = %q, ipv6 = %q", st.Endpoint, st.IPv6)
	}
	if st.Hostname != "pixel-watch-5" || st.Tailnet != "example.ts.net" {
		t.Fatalf("hostname = %q, tailnet = %q", st.Hostname, st.Tailnet)
	}

	b.self = selfInfo{ipv6: v6}
	if st := b.Status(); st.Endpoint != "[fd7a:115c:a1e0::1]:5555" || st.Hostname != "test-watch" {
		t.Fatalf("IPv6-only status = %+v", st)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met before deadline")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func startEchoServer(t *testing.T, prefix string) net.Listener {
	t.Helper()
	ln := listenLocal(t)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				data, err := io.ReadAll(conn)
				if err != nil {
					return
				}
				_, _ = conn.Write([]byte(prefix + string(data)))
			}(c)
		}
	}()
	return ln
}

// startSinkServer accepts connections and holds them open until the peer closes.
func startSinkServer(t *testing.T) net.Listener {
	t.Helper()
	ln := listenLocal(t)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(io.Discard, conn)
			}(c)
		}
	}()
	return ln
}

func roundTrip(t *testing.T, addr, payload string) string {
	t.Helper()
	c, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	defer c.Close()
	if _, err := c.Write([]byte(payload)); err != nil {
		t.Fatalf("write: %v", err)
	}
	if cw, ok := c.(closeWriter); ok {
		_ = cw.CloseWrite()
	}
	resp, err := io.ReadAll(c)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return string(resp)
}

func TestHostnameFromModel(t *testing.T) {
	for _, tc := range []struct{ model, want string }{
		{"Pixel Watch 5", "pixel-watch-5"},
		{"SM-R960", "sm-r960"},
		{"Galaxy Watch8 Classic", "galaxy-watch8-classic"},
		{"", DefaultHostname},
		{"   ", DefaultHostname},
	} {
		if got := HostnameFromModel(tc.model); got != tc.want {
			t.Errorf("HostnameFromModel(%q) = %q, want %q", tc.model, got, tc.want)
		}
	}
}

func TestPeerDisplayName(t *testing.T) {
	placeholder := (&tailcfg.Hostinfo{Hostname: "device-of-shared-to-user"}).View()
	cases := []struct {
		name   string
		who    *apitype.WhoIsResponse
		remote string
		want   string
	}{
		{
			name:   "device of this tailnet uses its MagicDNS name",
			who:    &apitype.WhoIsResponse{Node: &tailcfg.Node{Name: "laptop.example.ts.net."}},
			remote: "100.64.0.2:1234",
			want:   "laptop",
		},
		{
			name:   "node shared into this tailnet uses the owner tailnet's MagicDNS name",
			who:    &apitype.WhoIsResponse{Node: &tailcfg.Node{Name: "macbook-pro.other.ts.net."}},
			remote: "100.64.0.3:1234",
			want:   "macbook-pro",
		},
		{
			name: "device of a user this node is shared with uses the user's login, not the placeholder hostname",
			who: &apitype.WhoIsResponse{
				Node:        &tailcfg.Node{ComputedName: "device-of-shared-to-user", Hostinfo: placeholder},
				UserProfile: &tailcfg.UserProfile{LoginName: "alice@example.com", DisplayName: "Alice"},
			},
			remote: "100.64.0.4:1234",
			want:   "alice@example.com",
		},
		{
			name: "user without a login name uses the display name",
			who: &apitype.WhoIsResponse{
				Node:        &tailcfg.Node{Hostinfo: placeholder},
				UserProfile: &tailcfg.UserProfile{DisplayName: "Alice"},
			},
			remote: "100.64.0.5:1234",
			want:   "Alice",
		},
		{
			name:   "node without a MagicDNS name or user uses its hostname",
			who:    &apitype.WhoIsResponse{Node: &tailcfg.Node{Hostinfo: (&tailcfg.Hostinfo{Hostname: "macbook-pro"}).View()}},
			remote: "100.64.0.6:1234",
			want:   "macbook-pro",
		},
		{
			name:   "empty response uses the remote IP",
			who:    &apitype.WhoIsResponse{},
			remote: "100.64.0.7:9999",
			want:   "100.64.0.7",
		},
	}
	for _, tc := range cases {
		if got := peerDisplayName(tc.who, tc.remote); got != tc.want {
			t.Errorf("%s: peerDisplayName() = %q, want %q", tc.name, got, tc.want)
		}
	}
}
