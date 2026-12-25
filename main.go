// SubRelay: one list of YouTube subscriptions, the same everywhere.
package main

import (
	"bufio"
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata" // the image has no time zone database

	"github.com/samumatic/subrelay/internal/auth"
	"github.com/samumatic/subrelay/internal/db"
	"github.com/samumatic/subrelay/internal/importold"
	"github.com/samumatic/subrelay/internal/places"
	"github.com/samumatic/subrelay/internal/relay"
	"github.com/samumatic/subrelay/internal/web"
	"github.com/samumatic/subrelay/internal/yt"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `subrelay [command]

  serve                    run the server (default)
  reset-password <email>   set a new password for somebody (read from stdin)
  make-admin <email>       give somebody the admin role
  backup <file>            write a copy of the database, safe while running
  health                   exit 0 if the server answers (for health checks)
  version

Environment, all optional:
  SUBRELAY_DATA             data directory (default ./data)
  SUBRELAY_URL              public address, like https://subs.example.com (APP_URL works too)
  SUBRELAY_SECRET           key that encrypts stored tokens (default: kept in <data>/.secret)
  SUBRELAY_OUTBOUND_STRICT  1: places must not be in a private network
  TRUST_PROXY_HEADERS       1: take visitors' addresses from X-Forwarded-For
  PORT                      port to listen on (default 5173)
`

func main() {
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	if err := run(cmd, args); err != nil {
		fmt.Fprintln(os.Stderr, "subrelay:", err)
		os.Exit(1)
	}
}

func on(key string) bool {
	switch strings.ToLower(os.Getenv(key)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func run(cmd string, args []string) error {
	port := cmp.Or(os.Getenv("PORT"), "5173")
	switch cmd {
	case "version", "--version", "-v":
		fmt.Println(version)
		return nil
	case "help", "--help", "-h":
		fmt.Print(usage)
		return nil
	case "health":
		c := http.Client{Timeout: 3 * time.Second}
		res, err := c.Get("http://" + net.JoinHostPort("127.0.0.1", port) + "/healthz")
		if err != nil {
			return err
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return errors.New(res.Status)
		}
		return nil
	case "serve", "backup", "make-admin", "reset-password":
	default:
		fmt.Print(usage)
		return fmt.Errorf("unknown command %q", cmd)
	}

	dataDir := cmp.Or(os.Getenv("SUBRELAY_DATA"), "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	d, err := db.Open(filepath.Join(dataDir, "relay.db"))
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer d.Close()

	switch cmd {
	case "backup":
		if len(args) != 1 {
			return errors.New("usage: subrelay backup <file>")
		}
		if _, err := os.Stat(args[0]); err == nil {
			return fmt.Errorf("%s exists already", args[0])
		}
		f, err := os.OpenFile(args[0], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // SQLite fills an empty file
		if err != nil {
			return err
		}
		f.Close()
		if _, err := d.Exec(`VACUUM INTO ?`, args[0]); err != nil {
			return fmt.Errorf("backup: %w", err)
		}
		fmt.Println("Backed up to", args[0]+". Keep it together with", filepath.Join(dataDir, ".secret")+", or the places have to be connected again.")
		return nil
	case "make-admin", "reset-password":
		if len(args) != 1 {
			return errors.New("usage: subrelay " + cmd + " <email>")
		}
		return account(d, cmd, args[0])
	}
	return serve(d, dataDir, port)
}

func account(d *sql.DB, cmd, email string) error {
	var id string
	if d.QueryRow(`SELECT id FROM users WHERE email = ?`, email).Scan(&id) != nil {
		return fmt.Errorf("nobody here has the address %s", email)
	}
	if cmd == "make-admin" {
		_, err := d.Exec(`UPDATE users SET is_admin = 1, disabled = 0 WHERE id = ?`, id)
		return err
	}
	fmt.Fprint(os.Stderr, "New password: ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return auth.SetPassword(d, id, strings.TrimRight(line, "\r\n"))
}

// takeOver imports SubRelay 1 on the first start. Its database stays as it is.
func takeOver(d *sql.DB, dataDir string, secret auth.Secret) error {
	path := filepath.Join(dataDir, importold.FileName)
	if _, err := os.Stat(path); err != nil || auth.UserCount(d) > 0 {
		return nil
	}
	res, err := importold.Run(d, path, secret)
	if err != nil {
		// Starting empty instead would let a stranger set up the first account.
		// What was copied so far goes, so that the next start tries again.
		d.Exec(`DELETE FROM users`)
		d.Exec(`DELETE FROM oidc_providers`)
		return fmt.Errorf("taking over %s: %w", path, err)
	}
	slog.Info("took over the data of SubRelay 1", "accounts", res.Users, "channels", res.Channels, "keys", res.Keys, "places", res.Places, "skipped", res.Skipped)
	return nil
}

func serve(d *sql.DB, dataDir, port string) error {
	secret, err := auth.LoadSecret(dataDir)
	if err != nil {
		return fmt.Errorf("load secret: %w", err)
	}
	if err := takeOver(d, dataDir, secret); err != nil {
		return err
	}
	clients := places.Clients{Own: places.OwnClient(on("SUBRELAY_OUTBOUND_STRICT")), Google: &http.Client{Timeout: 30 * time.Second}}
	lib := &relay.Library{DB: d}
	store := &relay.Store{DB: d, Secret: secret}
	syncer := relay.NewSyncer(lib, store, clients.Open)
	srv := &web.Server{DB: d, Lib: lib, Store: store, Sync: syncer, YT: yt.New(), Clients: clients, Secret: secret, DataDir: dataDir, Version: version,
		TrustProxy: on("TRUST_PROXY_HEADERS")}
	handler, err := srv.Handler()
	if err != nil {
		return err
	}
	srv.Prune()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var work sync.WaitGroup
	work.Go(func() { syncer.Run(ctx) })
	work.Go(func() { srv.Caretaker(ctx) })

	httpSrv := &http.Server{Addr: ":" + port, Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute,
		// Long enough for the largest upload on a slow line.
		ReadTimeout: 10 * time.Minute, WriteTimeout: 15 * time.Minute}
	work.Go(func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		httpSrv.Shutdown(shut)
	})
	slog.Info("subrelay is listening", "port", port, "version", version, "data", dataDir)
	err = httpSrv.ListenAndServe()
	stop()
	work.Wait() // requests and syncs finish before the database closes
	d.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	if !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
