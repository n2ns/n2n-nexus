package relay

import (
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

const (
	LANDisabled  = "Enable LAN access with n2n-nexus-host control lan on before pairing."
	NoLANAddress = "Connect the computer to a local network before pairing."
)

// DevicePairing is the running Host's reply to POST /api/pairing.
type DevicePairing struct {
	OK             bool     `json:"ok"`
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Addresses      []string `json:"addresses"`
	URL            string   `json:"url"`
	Token          string   `json:"token"`
	Short          string   `json:"short"`
	ShortExpiresAt string   `json:"shortExpiresAt"`
	Problem        string   `json:"problem"`
}

// Code is the same link for the QR code, clipboard and short-code exchange.
func (p DevicePairing) Code() string {
	if len(p.Addresses) == 0 {
		return ""
	}
	escape := func(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }
	code := "nexus://pair?id=" + escape(p.ID) + "&name=" + escape(p.Name)
	for _, addr := range p.Addresses {
		code += "&address=" + escape(addr)
	}
	return code
}

// LANAddresses lists active IPv4 endpoints for the Host and its control command.
func LANAddresses(port int) []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return []string{}
	}
	var out []string
	seen := map[string]bool{}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipNet.IP.To4()
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() {
				continue
			}
			hp := net.JoinHostPort(ip.String(), strconv.Itoa(port))
			if !seen[hp] {
				seen[hp] = true
				out = append(out, hp)
			}
		}
	}
	sort.Strings(out)
	if out == nil {
		return []string{}
	}
	return out
}
