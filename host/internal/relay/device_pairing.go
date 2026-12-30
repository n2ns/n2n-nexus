package relay

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	LANDisabled  = "Enable LAN access with n2n-nexus-host control lan on, or pair a relay with n2n-nexus-host relay pair, before pairing."
	NoLANAddress = "Connect the computer to a local network before pairing."
	// NoRelay: the code, if there is one, works only in the local network.
	NoRelay = "The relay cannot be reached, so this phone could not be registered there."

	registerTime = 5 * time.Second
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
	if len(p.Addresses) == 0 && p.URL == "" {
		return ""
	}
	escape := func(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }
	code := "nexus://pair?id=" + escape(p.ID) + "&name=" + escape(p.Name)
	for _, addr := range p.Addresses {
		code += "&address=" + escape(addr)
	}
	if p.URL != "" {
		code += "&url=" + escape(p.URL) + "&token=" + escape(p.Token)
	}
	return code
}

// shortCodes holds at most one code, shared by all local pairing windows.
type shortCodes struct {
	mu         sync.Mutex
	code, link string
	expires    time.Time
	misses     int
}

func (c *shortCodes) issue(p *DevicePairing, now time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	link := p.Code()
	if c.link != link || !now.Before(c.expires) {
		n, err := rand.Int(rand.Reader, big.NewInt(1000000))
		if err != nil {
			return err
		}
		c.code = fmt.Sprintf("%06d", n.Int64())
		c.link = link
		c.expires = now.Add(10 * time.Minute)
		c.misses = 0
	}
	p.Short = c.code
	p.ShortExpiresAt = c.expires.Format(time.RFC3339)
	return nil
}

// drop ends the present code.
func (c *shortCodes) drop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.code, c.link = "", ""
}

func (c *shortCodes) redeem(code string, now time.Time) (int, any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.link != "" && now.Before(c.expires) {
		if code == c.code {
			link := c.link
			c.code, c.link = "", ""
			return http.StatusOK, map[string]string{"link": link}
		}
		c.misses++
		if c.misses >= 5 {
			c.code, c.link = "", ""
			return http.StatusTooManyRequests, map[string]any{"ok": false, "error": "Too many attempts"}
		}
	}
	return http.StatusNotFound, map[string]any{"ok": false, "error": "Unknown or expired code"}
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
