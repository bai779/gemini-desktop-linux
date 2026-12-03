package connector

import (
	"context"
	"fmt"
	"log"
	"net"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	defaultMonitorInterval        = 5 * time.Second
	defaultSleepWakeSkewThreshold = 15 * time.Second
)

// NetInterface describes a network interface snapshot for fingerprinting.
type NetInterface struct {
	Name  string
	Flags net.Flags
	Addrs []string
}

// MonitorConfig configures an EnvironmentMonitor.
type MonitorConfig struct {
	Interval       time.Duration
	SleepThreshold time.Duration
	WallNow        func() time.Time
	MonoNow        func() time.Duration
	ListInterfaces func() ([]NetInterface, error)
	OnEnvChange    func(reason string)
	Logger         *log.Logger
}

// EnvironmentMonitor periodically watches for system sleep/wake clock jumps
// and active non-loopback network interface changes.
type EnvironmentMonitor struct {
	interval       time.Duration
	sleepThreshold time.Duration
	wallNow        func() time.Time
	monoNow        func() time.Duration
	listInterfaces func() ([]NetInterface, error)
	onEnvChange    func(reason string)
	log            *log.Logger

	mu              sync.Mutex
	initialized     bool
	lastWall        time.Time
	lastMono        time.Duration
	lastFingerprint string
}

// NewEnvironmentMonitor constructs an EnvironmentMonitor with sensible defaults.
func NewEnvironmentMonitor(cfg MonitorConfig) *EnvironmentMonitor {
	interval := cfg.Interval
	if interval <= 0 {
		interval = defaultMonitorInterval
	}
	threshold := cfg.SleepThreshold
	if threshold <= 0 {
		threshold = defaultSleepWakeSkewThreshold
	}
	wallNow := cfg.WallNow
	if wallNow == nil {
		wallNow = time.Now
	}
	monoNow := cfg.MonoNow
	if monoNow == nil {
		start := time.Now()
		monoNow = func() time.Duration {
			return time.Since(start)
		}
	}
	listIfaces := cfg.ListInterfaces
	if listIfaces == nil {
		listIfaces = defaultListInterfaces
	}
	logger := cfg.Logger
	if logger == nil {
		logger = log.Default()
	}

	return &EnvironmentMonitor{
		interval:       interval,
		sleepThreshold: threshold,
		wallNow:        wallNow,
		monoNow:        monoNow,
		listInterfaces: listIfaces,
		onEnvChange:    cfg.OnEnvChange,
		log:            logger,
	}
}

// Run captures the baseline environment state and polls until ctx is canceled.
func (m *EnvironmentMonitor) Run(ctx context.Context) {
	m.Step()

	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.Step()
		}
	}
}

// Step performs one environment check cycle. The first call initializes the baseline
// without firing OnEnvChange.
func (m *EnvironmentMonitor) Step() (bool, string) {
	curWall := m.wallNow()
	curMono := m.monoNow()
	fp, fpErr := m.currentFingerprint()
	if fpErr != nil {
		m.log.Printf("[connector] Environment monitor failed to inspect network interfaces: %v", fpErr)
	}

	m.mu.Lock()
	if !m.initialized {
		m.initialized = true
		m.lastWall = curWall
		m.lastMono = curMono
		if fpErr == nil {
			m.lastFingerprint = fp
		}
		m.mu.Unlock()
		return false, ""
	}

	prevWall := m.lastWall
	prevMono := m.lastMono
	prevFP := m.lastFingerprint

	m.lastWall = curWall
	m.lastMono = curMono
	if fpErr == nil {
		m.lastFingerprint = fp
	}
	m.mu.Unlock()

	var reasons []string
	if slept, sleepReason := detectSleepWake(prevWall, curWall, prevMono, curMono, m.interval, m.sleepThreshold); slept {
		reasons = append(reasons, sleepReason)
	}
	if fpErr == nil && fp != prevFP {
		reasons = append(reasons, "network_change")
	}
	if len(reasons) == 0 {
		return false, ""
	}

	combined := strings.Join(reasons, "+")
	m.log.Printf("[connector] Environment change detected (%s); refreshing connections.", combined)
	if m.onEnvChange != nil {
		m.onEnvChange(combined)
	}
	return true, combined
}

func (m *EnvironmentMonitor) currentFingerprint() (string, error) {
	ifaces, err := m.listInterfaces()
	if err != nil {
		return "", err
	}
	return networkInterfacesFingerprint(ifaces), nil
}

// detectSleepWake detects system suspend/resume or severe tick stalls by comparing
// wall-clock elapsed time against monotonic elapsed time, and checking whether
// monotonic tick duration exceeded interval + threshold.
func detectSleepWake(prevWall, curWall time.Time, prevMono, curMono time.Duration, interval, threshold time.Duration) (bool, string) {
	wallDelta := curWall.Round(0).Sub(prevWall.Round(0))
	monoDelta := curMono - prevMono

	skew := wallDelta - monoDelta
	if skew < 0 {
		skew = -skew
	}
	if skew > threshold {
		return true, fmt.Sprintf("clock_skew(%s)", skew.Round(time.Millisecond))
	}
	if monoDelta > interval+threshold {
		return true, fmt.Sprintf("tick_stall(%s)", monoDelta.Round(time.Millisecond))
	}
	return false, ""
}

// networkInterfacesFingerprint builds a deterministic sorted fingerprint of active
// non-loopback network interfaces and their non-loopback, non-link-local addresses,
// ignoring ephemeral container/VM virtual interfaces.
func networkInterfacesFingerprint(ifaces []NetInterface) string {
	entries := make([]string, 0, len(ifaces))
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || isIgnoredVirtualInterface(iface.Name) {
			continue
		}
		validAddrs := make([]string, 0, len(iface.Addrs))
		seenAddr := make(map[string]bool, len(iface.Addrs))
		for _, raw := range iface.Addrs {
			norm, ok := normalizeNonLoopbackAddr(raw)
			if !ok || seenAddr[norm] {
				continue
			}
			seenAddr[norm] = true
			validAddrs = append(validAddrs, norm)
		}
		if len(validAddrs) == 0 {
			continue
		}
		slices.Sort(validAddrs)
		entries = append(entries, iface.Name+"="+strings.Join(validAddrs, ","))
	}
	slices.Sort(entries)
	return strings.Join(entries, "|")
}

func isIgnoredVirtualInterface(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	for _, prefix := range []string{
		"veth",
		"docker",
		"br-",
		"virbr",
		"vmnet",
		"podman",
		"cni",
		"flannel",
		"cali",
		"kube",
		"lxc",
		"lxd",
		"vboxnet",
		"vnic",
	} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func normalizeNonLoopbackAddr(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	if ip, ipNet, err := net.ParseCIDR(s); err == nil {
		if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
			return "", false
		}
		ipNet.IP = ip
		return ipNet.String(), true
	}
	if ip := net.ParseIP(s); ip != nil {
		if ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
			return "", false
		}
		return ip.String(), true
	}
	return "", false
}

func defaultListInterfaces() ([]NetInterface, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	out := make([]NetInterface, 0, len(ifaces))
	for _, iface := range ifaces {
		addrs, aerr := iface.Addrs()
		if aerr != nil {
			continue
		}
		strAddrs := make([]string, 0, len(addrs))
		for _, a := range addrs {
			if a != nil {
				strAddrs = append(strAddrs, a.String())
			}
		}
		out = append(out, NetInterface{
			Name:  iface.Name,
			Flags: iface.Flags,
			Addrs: strAddrs,
		})
	}
	return out, nil
}
