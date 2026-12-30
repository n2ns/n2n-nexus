package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"nexus/host/internal/host"
	"nexus/host/internal/relay"
	"nexus/host/internal/service"
)

// relayCmd pairs the host with a relay of the user, undoes it or says how it
// stands with each. A running host follows the files it changes. The token is never printed.
func relayCmd(args []string, in *os.File, out, errOut io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(errOut, usage)
		return 2
	}
	action, args := args[0], args[1:]
	fs := flag.NewFlagSet("relay "+action, flag.ContinueOnError)
	fs.SetOutput(errOut)
	root := fs.String("root", "", "host data directory (default: NEXUS_ROOT, installed service root, or platform default)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	// off takes the address of one relay.
	if fs.NArg() > 0 && (action != "off" || fs.NArg() > 1) {
		// Not quoted: it may be a pairing code.
		fmt.Fprintf(errOut, "relay %s: unexpected argument; pair reads the pairing code from standard input\n", action)
		return 2
	}
	run, known := map[string]func(string, string, *os.File, io.Writer, io.Writer) error{"pair": relayPair, "off": relayOff, "status": relayStatus}[action]
	if !known {
		fmt.Fprint(errOut, usage)
		return 2
	}
	var err error
	if *root == "" {
		*root, err = service.UpdateRoot(executable())
	}
	if err == nil {
		err = run(*root, fs.Arg(0), in, out, errOut)
	}
	if err != nil {
		fmt.Fprintf(errOut, "relay %s: %v\n", action, err)
		return 1
	}
	return 0
}

func pairRelay(root string, in *os.File, errOut io.Writer, prompt bool) (relay.Pairing, error) {
	if prompt && errOut != nil {
		if info, err := in.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
			fmt.Fprintln(errOut, "Paste the pairing code (nexus://relay?...) and press Enter:")
		}
	}
	code, err := bufio.NewReader(io.LimitReader(in, 16<<10)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return relay.Pairing{}, err
	}
	pairing, err := relay.ParseCode(code)
	if err != nil {
		return relay.Pairing{}, err
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return relay.Pairing{}, err
	}
	if err := relay.Save(root, pairing); err != nil {
		return relay.Pairing{}, err
	}
	return pairing, nil
}

func relayPair(root, _ string, in *os.File, out, errOut io.Writer) error {
	pairing, err := pairRelay(root, in, errOut, true)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Paired with %s as %q. A running host connects within seconds; see n2n-nexus-host relay status.\n", pairing.URL, pairing.Name)
	return nil
}

func removeRelay(root, address string) (bool, error) {
	return relay.Remove(root, address)
}

func relayOff(root, address string, _ *os.File, out, _ io.Writer) error {
	had, err := removeRelay(root, address)
	if err != nil {
		return err
	}
	switch {
	case had && address == "":
		fmt.Fprintln(out, "The host is not paired with any relay now. A running host disconnects within seconds.")
	case had:
		fmt.Fprintf(out, "The pairing with %s is removed. A running host disconnects within seconds.\n", address)
	case address != "":
		return errors.New("this host is not paired with a relay at that address; see n2n-nexus-host relay status")
	default:
		fmt.Fprintln(out, "This host is not paired with a relay.")
	}
	return nil
}

func relayStatus(root, _ string, _ *os.File, out, _ io.Writer) error {
	all, err := relay.Load(root)
	if err != nil {
		return err
	}
	if len(all) == 0 {
		fmt.Fprintln(out, "This host is not paired with a relay.")
		return nil
	}
	lock, err := host.ReadLock(root)
	if err != nil {
		return err
	}
	for _, p := range all {
		fmt.Fprintf(out, "%s as %q: ", p.URL, p.Name)
		if !lock.Held {
			fmt.Fprintln(out, "the host is not running")
			continue
		}
		state, err := relay.LoadState(root, p)
		switch {
		case err != nil:
			return err
		case state == nil:
			fmt.Fprintln(out, "not connected yet")
		case state.Detail == "":
			fmt.Fprintf(out, "%s since %s\n", state.State, state.Since)
		default:
			fmt.Fprintf(out, "%s since %s: %s\n", state.State, state.Since, state.Detail)
		}
	}
	return nil
}
