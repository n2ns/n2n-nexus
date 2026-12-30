package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"nexus/host/internal/config"
	"nexus/host/internal/host"
	"nexus/host/internal/relay"
	"nexus/host/internal/service"
	"rsc.io/qr"
)

type controlPair struct {
	OK             bool     `json:"ok"`
	Code           string   `json:"code"`
	Short          string   `json:"short"`
	ShortExpiresAt string   `json:"shortExpiresAt"`
	Name           string   `json:"name"`
	Addresses      []string `json:"addresses"`
	Away           bool     `json:"away"`
	Problem        string   `json:"problem"`
}

func requestPairing(root string, zh bool) (controlPair, error) {
	lock, err := host.ReadLock(root)
	if err != nil {
		return controlPair{}, err
	}
	if !lock.Held || lock.Address == "" {
		if zh {
			return controlPair{}, errors.New("请先启动 Host。")
		}
		return controlPair{}, errors.New("Start the Host before pairing.")
	}
	addr := localAddressOf(lock.Address, config.Settings{})
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Post("http://"+addr+"/api/pairing", "application/json", strings.NewReader("{}"))
	if err != nil {
		return controlPair{}, errors.New("Cannot reach the running Host.")
	}
	defer resp.Body.Close()
	var p relay.DevicePairing
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&p) != nil || !p.OK {
		return controlPair{}, errors.New("The running Host could not issue a pairing code.")
	}
	if zh {
		switch p.Problem {
		case relay.LANDisabled:
			p.Problem = "请先运行 n2n-nexus-host control lan on 打开局域网访问，或者用 n2n-nexus-host relay pair 配一个中枢。"
		case relay.NoLANAddress:
			p.Problem = "请先让电脑连上局域网。"
		case relay.NoRelay:
			p.Problem = "连不上中枢，没能在那里登记手机。"
		}
	}
	return controlPair{OK: true, Name: p.Name, Addresses: p.Addresses, Code: p.Code(), Away: p.URL != "", Short: p.Short, ShortExpiresAt: p.ShortExpiresAt, Problem: p.Problem}, nil
}

func pairCmd(args []string, out, errOut io.Writer) int {
	pos, root, err := extractRootFlag(args)
	if err != nil || len(pos) > 0 {
		fmt.Fprintln(errOut, "usage: n2n-nexus-host pair [--root <dir>]")
		return 2
	}
	if root == "" {
		root, err = service.UpdateRoot(executable())
		if err != nil {
			fmt.Fprintln(errOut, err)
			return 1
		}
	}
	zh := controlChinese()
	p, err := requestPairing(root, zh)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	if p.Code == "" {
		fmt.Fprintln(errOut, p.Problem)
		return 1
	}
	code, err := qr.Encode(p.Code, qr.M)
	if err != nil {
		fmt.Fprintln(errOut, "Cannot create the QR code.")
		return 1
	}
	// A terminal cell holds two rows of modules. Leave a four-module quiet zone.
	var image strings.Builder
	for y := -4; y < code.Size+4; y += 2 {
		for x := -4; x < code.Size+4; x++ {
			top, bottom := code.Black(x, y), code.Black(x, y+1)
			switch {
			case top && bottom:
				image.WriteRune(' ')
			case top:
				image.WriteRune('▄')
			case bottom:
				image.WriteRune('▀')
			default:
				image.WriteRune('█')
			}
		}
		image.WriteByte('\n')
	}
	fmt.Fprint(out, image.String())
	if expires, err := time.Parse(time.RFC3339, p.ShortExpiresAt); err == nil && p.Short != "" {
		if zh {
			fmt.Fprintf(out, "短码 %s，%s 过期。\n", p.Short, expires.Local().Format("15:04:05"))
		} else {
			fmt.Fprintf(out, "Short code %s expires at %s.\n", p.Short, expires.Local().Format("15:04:05"))
		}
	}
	fmt.Fprintln(out, p.Code)
	return 0
}
