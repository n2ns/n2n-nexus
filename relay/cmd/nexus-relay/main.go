// Command nexus-relay connects the user's phone with the host on his computer when he
// is away from home (Sixer's docs/design.md, section 10).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"text/tabwriter"
	"time"

	"nexus/relay/internal/admin"
	"nexus/relay/internal/pair"
	"nexus/relay/internal/relay"
	"nexus/relay/internal/store"
)

// version is set at build time: -ldflags "-X main.version=...".
var version = "dev"

const usage = `Usage:
  nexus-relay serve [--listen <address>]
  nexus-relay device add <name> --kind phone|host --url wss://<address of the relay>
  nexus-relay device list
  nexus-relay device revoke <id>
  nexus-relay admin password
  nexus-relay admin off
  nexus-relay version

Every command takes --db <file>, by default .nexus-relay/relay.db in the home directory.
"device add" prints the pairing code and "admin password" a new password for the page
/admin. Each is shown only this once: the database has only its digest.
`

var errUsage = errors.New("wrong usage")

func main() {
	err := run(os.Args[1:], os.Stdout)
	switch {
	case errors.Is(err, flag.ErrHelp):
		fmt.Print(usage)
	case errors.Is(err, errUsage):
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	case err != nil:
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	home, _ := os.UserHomeDir()
	flags := flag.NewFlagSet("nexus-relay", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	db := flags.String("db", filepath.Join(home, ".nexus-relay", "relay.db"), "")
	listen := flags.String("listen", "127.0.0.1:27608", "")
	kind := flags.String("kind", "", "")
	address := flags.String("url", "", "")
	// The flags may stand before, between and after the words.
	var words []string
	for {
		if err := flags.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return err
			}
			return fmt.Errorf("%w (see nexus-relay --help)", err)
		}
		if flags.NArg() == 0 {
			break
		}
		words, args = append(words, flags.Arg(0)), flags.Args()[1:]
	}
	word := func(i int) string {
		if i < len(words) {
			return words[i]
		}
		return ""
	}

	command, count := word(0), 1
	if command == "device" || command == "admin" {
		command, count = command+" "+word(1), 2
	}
	if command == "device add" || command == "device revoke" {
		count = 3
	}
	if len(words) != count {
		return errUsage
	}
	// What is wrong is said before anything is registered.
	var do func(*store.Store) error
	switch command {
	case "version":
		fmt.Fprintln(out, version)
		return nil
	case "serve":
		do = func(s *store.Store) error { return serve(s, *listen) }
	case "device add":
		url, err := pair.Address(*address)
		if err != nil {
			return fmt.Errorf("--url: %w", err)
		}
		if *kind != store.Phone && *kind != store.Host {
			return errors.New("--kind must be phone or host")
		}
		do = func(s *store.Store) error {
			device, token, err := s.AddDevice(word(2), *kind)
			if err == nil {
				fmt.Fprintln(out, pair.Code(url, token, device.Name))
			}
			return err
		}
	case "device list":
		do = func(s *store.Store) error { return list(s, out) }
	case "device revoke":
		id, err := strconv.ParseInt(word(2), 10, 64)
		if err != nil {
			return errors.New("the id must be a number of \"device list\"")
		}
		do = func(s *store.Store) error { return s.Revoke(id) }
	case "admin password":
		do = func(s *store.Store) error {
			password, err := s.NewPassword()
			if err == nil {
				fmt.Fprintln(out, password)
			}
			return err
		}
	case "admin off":
		do = (*store.Store).CloseAdmin
	default:
		return errUsage
	}
	s, err := store.Open(*db)
	if err != nil {
		return fmt.Errorf("cannot open the database %s: %w", *db, err)
	}
	defer s.Close()
	return do(s)
}

func list(s *store.Store, out io.Writer) error {
	devices, err := s.Devices()
	if err != nil {
		return err
	}
	when := func(at *int64) string {
		if at == nil {
			return "-"
		}
		return time.Unix(*at, 0).Format(time.DateTime)
	}
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "ID\tKIND\tADDED\tLAST SEEN\tREVOKED\tNAME")
	for _, d := range devices {
		fmt.Fprintf(table, "%d\t%s\t%s\t%s\t%s\t%s\n", d.ID, d.Kind, when(&d.CreatedAt), when(d.LastSeenAt), when(d.RevokedAt), d.Name)
	}
	return table.Flush()
}

func serve(s *store.Store, listen string) error {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	r := relay.New(s, log)
	defer r.Close()
	mux := http.NewServeMux()
	r.Register(mux)
	page := admin.New(s, r, log, version)
	mux.Handle("/admin", page)
	mux.Handle("/admin/", page)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		if err := s.Check(); err != nil {
			log.Error("the database cannot be read", "error", err)
			http.Error(w, "database error", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintln(w, "ok", version)
	})
	// The limits do not hold for the connections of the devices: those have beats.
	server := &http.Server{Handler: mux, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute}
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	log.Info("listening", "address", listener.Addr().String(), "version", version)
	select {
	case err = <-failed:
		return err
	case <-ctx.Done():
	}
	log.Info("stopping")
	timeout, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	return server.Shutdown(timeout)
}
