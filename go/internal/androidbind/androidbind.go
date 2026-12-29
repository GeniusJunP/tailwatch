//go:build android

package androidbind

/*
#include <ifaddrs.h>
#include <net/if.h>
#include <netinet/in.h>
#include <sys/socket.h>
*/
import "C"

import (
	"fmt"
	"net"
	"net/netip"
	"unsafe"

	"tailscale.com/net/netmon"
)

func init() {
	// Why: Android 11+ (API 30+) の untrusted_app では SELinux が NETLINK_ROUTE の RTM_GETLINK を拒否するため、
	// Go 標準の net.Interfaces() が "netlinkrib: permission denied" で失敗する (tailscale/tailscale#17311)。
	// Android bionic の getifaddrs(3) は RTM_GETADDR を使用し、RTM_GETLINK 拒否時は ioctl で flags を補完する。
	// その制約により返却値の MTU は 0 となり、アドレス未割り当ての I/F は列挙されない。
	netmon.RegisterInterfaceGetter(getifaddrsInterfaces)
}

// UpdateDefaultRoute updates netmon's cached default route interface and IPv4 gateway,
// which Android apps cannot read from netlink or /proc/net/route.
func UpdateDefaultRoute(ifName, gateway string) {
	netmon.UpdateLastKnownDefaultGateway(gateway)
	netmon.UpdateLastKnownDefaultRouteInterface(ifName)
}

type ifaceInfo struct {
	name  string
	index int
	flags net.Flags
	addrs []net.Addr
}

func getifaddrsInterfaces() ([]netmon.Interface, error) {
	var head *C.struct_ifaddrs
	if rc, err := C.getifaddrs(&head); rc != 0 {
		return nil, fmt.Errorf("getifaddrs: %w", err)
	}
	defer C.freeifaddrs(head)

	byName := map[string]*ifaceInfo{}
	order := make([]string, 0, 8)
	for ifa := head; ifa != nil; ifa = ifa.ifa_next {
		if ifa.ifa_name == nil {
			continue
		}
		name := C.GoString(ifa.ifa_name)
		info := byName[name]
		if info == nil {
			info = &ifaceInfo{
				name:  name,
				index: int(C.if_nametoindex(ifa.ifa_name)),
				flags: translateFlags(uint32(ifa.ifa_flags)),
			}
			byName[name] = info
			order = append(order, name)
		}
		if addr := sockaddrToAddr(ifa.ifa_addr, ifa.ifa_netmask); addr != nil {
			info.addrs = append(info.addrs, addr)
		}
	}

	out := make([]netmon.Interface, 0, len(order))
	for _, name := range order {
		info := byName[name]
		out = append(out, netmon.Interface{
			Interface: &net.Interface{
				Index: info.index,
				Name:  info.name,
				Flags: info.flags,
			},
			AltAddrs: info.addrs,
		})
	}
	return out, nil
}

func translateFlags(f uint32) net.Flags {
	var out net.Flags
	if f&C.IFF_UP != 0 {
		out |= net.FlagUp
	}
	if f&C.IFF_BROADCAST != 0 {
		out |= net.FlagBroadcast
	}
	if f&C.IFF_LOOPBACK != 0 {
		out |= net.FlagLoopback
	}
	if f&C.IFF_POINTOPOINT != 0 {
		out |= net.FlagPointToPoint
	}
	if f&C.IFF_MULTICAST != 0 {
		out |= net.FlagMulticast
	}
	if f&C.IFF_RUNNING != 0 {
		out |= net.FlagRunning
	}
	return out
}

func sockaddrToAddr(sa, nm *C.struct_sockaddr) net.Addr {
	if sa == nil {
		return nil
	}
	switch sa.sa_family {
	case C.AF_INET:
		sin := (*C.struct_sockaddr_in)(unsafe.Pointer(sa))
		addr := *(*[4]byte)(unsafe.Pointer(&sin.sin_addr))
		ip := netip.AddrFrom4(addr)
		prefix := 32
		if nm != nil && nm.sa_family == C.AF_INET {
			mask := (*C.struct_sockaddr_in)(unsafe.Pointer(nm))
			maskBytes := (*[4]byte)(unsafe.Pointer(&mask.sin_addr))[:]
			prefix = countLeadingOnes(maskBytes)
		}
		return &net.IPNet{IP: ip.AsSlice(), Mask: net.CIDRMask(prefix, 32)}
	case C.AF_INET6:
		sin := (*C.struct_sockaddr_in6)(unsafe.Pointer(sa))
		addr := *(*[16]byte)(unsafe.Pointer(&sin.sin6_addr))
		ip := netip.AddrFrom16(addr)
		prefix := 128
		if nm != nil && nm.sa_family == C.AF_INET6 {
			mask := (*C.struct_sockaddr_in6)(unsafe.Pointer(nm))
			maskBytes := (*[16]byte)(unsafe.Pointer(&mask.sin6_addr))[:]
			prefix = countLeadingOnes(maskBytes)
		}
		return &net.IPNet{IP: ip.AsSlice(), Mask: net.CIDRMask(prefix, 128)}
	}
	return nil
}

func countLeadingOnes(mask []byte) int {
	ones := 0
	for _, b := range mask {
		if b == 0xff {
			ones += 8
			continue
		}
		for b&0x80 != 0 {
			ones++
			b <<= 1
		}
		break
	}
	return ones
}
