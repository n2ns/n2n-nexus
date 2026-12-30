package relay

import (
	"strings"
	"testing"
	"time"
)

func TestShortCodeLifetime(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.FixedZone("local", 7*3600))
	var codes shortCodes
	p := DevicePairing{ID: "id", Name: "家 + office", Addresses: []string{"192.0.2.2:5799", "192.0.2.3:5799"}}
	if err := codes.issue(&p, now); err != nil {
		t.Fatal(err)
	}
	first := p.Short
	if len(first) != 6 || strings.Trim(first, "0123456789") != "" || p.ShortExpiresAt != "2026-01-02T12:10:00+07:00" {
		t.Fatal("expected six digits and ten minutes")
	}
	if err := codes.issue(&p, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if first != p.Short || p.ShortExpiresAt != "2026-01-02T12:10:00+07:00" {
		t.Fatal("a refresh changed the active code")
	}
	if status, _ := codes.redeem(first, now.Add(10*time.Minute)); status != 404 {
		t.Fatal("expired code accepted")
	}
	now = now.Add(11 * time.Minute)
	if err := codes.issue(&p, now); err != nil {
		t.Fatal(err)
	}
	wrong := "000000"
	if wrong == p.Short {
		wrong = "000001"
	}
	for i := 1; i <= 5; i++ {
		if err := codes.issue(&p, now); err != nil {
			t.Fatal(err)
		}
		want := 404
		if i == 5 {
			want = 429
		}
		if status, _ := codes.redeem(wrong, now); status != want {
			t.Fatalf("attempt %d: %d", i, status)
		}
	}
	if status, _ := codes.redeem(p.Short, now); status != 404 {
		t.Fatal("accepted after five failures")
	}
	if err := codes.issue(&p, now); err != nil {
		t.Fatal(err)
	}
	status, reply := codes.redeem(p.Short, now)
	if status != 200 || reply.(map[string]string)["link"] != "nexus://pair?id=id&name=%E5%AE%B6%20%2B%20office&address=192.0.2.2%3A5799&address=192.0.2.3%3A5799" {
		t.Fatal("wrong pairing link")
	}
	if status, _ := codes.redeem(p.Short, now); status != 404 {
		t.Fatal("accepted a second time")
	}
}
