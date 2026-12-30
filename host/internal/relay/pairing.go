// Package relay connects the host to the user's relays, through which devices
// reach it from outside the local network (Sixer's docs/design.md, section 10). The
// messages and their transport are in link/; what the host does with the frames
// of a device is in internal/api, the same as for a link of its own.
package relay

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Pairing is how the host reaches a relay. Token is a secret.
type Pairing struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	Name  string `json:"name"`
	// At is when it was stored: storing the same one again makes the host try again at once.
	At string `json:"at,omitempty"`
}

const (
	pairingFile = "relay.json"
	stateFile   = "relay-state.json"
)

// The errors of a pairing never quote it: it holds the token.
var (
	ErrCode    = errors.New("this is not the pairing code of a relay: expected nexus://relay?url=...&token=...&name=...")
	ErrAddress = errors.New("the relay's address must begin with wss:// (or ws://127.0.0.1 for a test on this computer)")
)

// ParseCode reads the pairing code of a relay, nexus://relay?url=<address>&token=<token>&name=<name>.
func ParseCode(code string) (Pairing, error) {
	u, err := url.Parse(strings.TrimSpace(code))
	if err != nil || u.Scheme != "nexus" || u.Host != "relay" {
		return Pairing{}, ErrCode
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return Pairing{}, ErrCode
	}
	p := Pairing{URL: q.Get("url"), Token: q.Get("token"), Name: q.Get("name")}
	return p, p.validate()
}

func (p Pairing) validate() error {
	if p.Token == "" || strings.ContainsFunc(p.Token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return ErrCode
	}
	_, err := p.hostURL()
	return err
}

// hostURL is where the host connects: /api/host at the relay's address.
func (p Pairing) hostURL() (string, error) {
	u, err := url.Parse(p.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "wss" && (u.Scheme != "ws" || u.Hostname() != "127.0.0.1")) {
		return "", ErrAddress
	}
	return u.JoinPath("api", "host").String(), nil
}

// pairings is the content of the file.
type pairings struct {
	Relays []Pairing `json:"relays"`
}

// Save stores the pairing in the data directory, readable by this user only, in the
// place of the one with the same relay. A running host takes it up within seconds.
func Save(dataDir string, p Pairing) error {
	if err := p.validate(); err != nil {
		return err
	}
	all, err := Load(dataDir)
	if err != nil {
		return err
	}
	p.At = time.Now().Format(time.RFC3339Nano)
	if i := slices.IndexFunc(all, func(other Pairing) bool { return SameRelay(other.URL, p.URL) }); i >= 0 {
		all[i] = p
	} else {
		all = append(all, p)
	}
	return writePrivate(filepath.Join(dataDir, pairingFile), pairings{all})
}

// SameRelay: a slash at the end does not count.
func SameRelay(a, b string) bool {
	return strings.EqualFold(strings.TrimRight(a, "/"), strings.TrimRight(b, "/"))
}

// Load returns the pairings in the order in which they were made. The first is
// the main relay.
func Load(dataDir string) ([]Pairing, error) {
	var file struct {
		pairings
		Pairing // of a host that knew only one relay
	}
	if found, err := readJSON(filepath.Join(dataDir, pairingFile), &file); !found || err != nil {
		return nil, err
	}
	all := file.Relays
	if file.URL != "" {
		all = []Pairing{file.Pairing}
	}
	for _, p := range all {
		if err := p.validate(); err != nil {
			return nil, err
		}
	}
	return all, nil
}

// Addresses are those of the relays, the main one first; none when they cannot be read.
func Addresses(dataDir string) []string {
	all, _ := Load(dataDir) // follow logs the error
	var addresses []string
	for _, p := range all {
		addresses = append(addresses, p.URL)
	}
	return addresses
}

// Remove deletes the pairing with the relay at this address, or all when it is
// empty, and says whether there was one. A running host disconnects within seconds.
func Remove(dataDir, address string) (bool, error) {
	path := filepath.Join(dataDir, pairingFile)
	if address != "" {
		all, err := Load(dataDir)
		if err != nil {
			return false, err
		}
		left := slices.DeleteFunc(slices.Clone(all), func(p Pairing) bool { return SameRelay(p.URL, address) })
		if len(left) == len(all) {
			return false, nil
		}
		if len(left) > 0 {
			return true, writePrivate(path, pairings{left})
		}
	}
	err := os.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, forgetStates(dataDir)
}

// State is how the running host stands with a relay, for `relay status`.
type State struct {
	State string `json:"state"`
	// Detail says why, when the host is not connected.
	Detail string `json:"detail,omitempty"`
	Since  string `json:"since"`
	// Pairing is the At of the pairing: the state of an earlier one does not count.
	Pairing string `json:"pairing,omitempty"`
}

func forgetStates(dataDir string) error {
	err := os.Remove(filepath.Join(dataDir, stateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// LoadState returns what the host last wrote about this pairing, nil when it has not yet.
func LoadState(dataDir string, p Pairing) (*State, error) {
	var states map[string]State
	if found, err := readJSON(filepath.Join(dataDir, stateFile), &states); !found || err != nil {
		return nil, err
	}
	if s, known := states[p.URL]; known && s.Pairing == p.At {
		return &s, nil
	}
	return nil, nil
}

func readJSON(path string, into any) (found bool, err error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if json.Unmarshal(raw, into) != nil {
		return false, errors.New(path + " is damaged")
	}
	return true, nil
}

// writePrivate replaces path with v as JSON; from the first byte only this user can read it.
func writePrivate(path string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := createPrivate(tmp)
	if err != nil {
		return err
	}
	_, err = f.Write(append(raw, '\n'))
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}
