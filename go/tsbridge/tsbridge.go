// Package tsbridge is the gomobile-bound API of the ADB tailnet bridge.
//
// The Android app calls Start/Stop from a single thread and receives status
// snapshots through StatusListener; no polling is involved.
package tsbridge

import (
	"log"
	"sync"
	"sync/atomic"

	"github.com/GeniusJunP/tailwatch/internal/bridge"
	"tailscale.com/envknob"
)

const (
	DefaultHostname = bridge.DefaultHostname
	ADBPort         = bridge.ADBPort
	PathDirect      = bridge.PathDirect

	StateStopped          = string(bridge.StateStopped)
	StateStarting         = string(bridge.StateStarting)
	StateNeedsLogin       = string(bridge.StateNeedsLogin)
	StateNeedsApproval    = string(bridge.StateNeedsApproval)
	StateRunning          = string(bridge.StateRunning)
	StateTailscaleStopped = string(bridge.StateTailscaleStopped)
	StateError            = string(bridge.StateError)
)

// HostnameFromModel derives the default tailnet hostname from the device model (Build.MODEL).
func HostnameFromModel(model string) string { return bridge.HostnameFromModel(model) }

// StatusListener is implemented on the Java side.
type StatusListener interface {
	OnStatus(s *Status)
}

// Status is an immutable snapshot exposed to Java through getter methods.
type Status struct {
	s bridge.Status
}

func (s *Status) State() string    { return string(s.s.State) }
func (s *Status) Hostname() string { return s.s.Hostname }
func (s *Status) Tailnet() string  { return s.s.Tailnet }

// Ipv4/Ipv6 are not spelled IPv4/IPv6 because gomobile lowercases only the first
// letter, which would yield iPv4() in Java.
func (s *Status) Ipv4() string      { return s.s.IPv4 }
func (s *Status) Ipv6() string      { return s.s.IPv6 }
func (s *Status) Endpoint() string  { return s.s.Endpoint }
func (s *Status) HomeDERP() string  { return s.s.HomeDERP }
func (s *Status) Iface() string     { return s.s.Iface }
func (s *Status) AuthURL() string   { return s.s.AuthURL }
func (s *Status) TxBytes() int64    { return s.s.TxBytes }
func (s *Status) RxBytes() int64    { return s.s.RxBytes }
func (s *Status) TxBitrate() int64  { return s.s.TxBitrate }
func (s *Status) RxBitrate() int64  { return s.s.RxBitrate }
func (s *Status) LastError() string { return s.s.LastError }
func (s *Status) ConnCount() int    { return len(s.s.Conns) }

// ConnPeer returns the tailnet node name of connection i (empty until resolved).
func (s *Status) ConnPeer(i int) string { return s.s.Conns[i].Peer }

// ConnPath returns how connection i reaches this node.
func (s *Status) ConnPath(i int) string { return s.s.Conns[i].Path }

var (
	// lifecycleMu serializes Start and Stop.
	lifecycleMu sync.Mutex
	// current is read without lifecycleMu so that NetworkChanged never waits
	// behind a slow tsnet shutdown.
	current atomic.Pointer[bridge.Bridge]
)

func init() {
	// 仕様補完: report "no logs, no support" to the control plane. Log upload itself
	// is compiled out with the ts_omit_logtail build tag.
	envknob.SetNoLogsNoSupport()
}

// Start stops any running bridge and starts a new one. Progress and failures are
// also delivered to listener; a returned error is already reflected there.
func Start(stateDir, hostname, authKey string, listener StatusListener) error {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	if prev := current.Swap(nil); prev != nil {
		if err := prev.Stop(); err != nil {
			log.Printf("stop previous bridge: %v", err)
		}
	}
	b, err := bridge.New(bridge.Config{
		Hostname: hostname,
		StateDir: stateDir,
		AuthKey:  authKey,
		Logf:     log.Printf,
		DebugLogf: func(format string, args ...any) {
			log.Printf("tsnet: "+format, args...)
		},
		OnStatus: func(st bridge.Status) { listener.OnStatus(&Status{s: st}) },
	})
	if err != nil {
		return err
	}
	if err := b.Start(); err != nil {
		return err
	}
	current.Store(b)
	return nil
}

// Stop stops the running bridge, if any.
func Stop() error {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	b := current.Swap(nil)
	if b == nil {
		return nil
	}
	return b.Stop()
}

// NetworkChanged reports the Android default network (interface name and IPv4
// gateway; empty when unavailable) to the running bridge.
func NetworkChanged(ifName, gateway string) {
	if b := current.Load(); b != nil {
		b.NetworkChanged(ifName, gateway)
	}
}
