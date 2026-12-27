package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/ArnobKumarSaha/halfband/internal/importer"
	"github.com/ArnobKumarSaha/halfband/internal/store"
	"github.com/ArnobKumarSaha/halfband/internal/web"
)

const usage = `Usage:
  halfband serve                          start the web server
  halfband import -user NAME FOLDER       import study notes into an account
  halfband export -user NAME FOLDER       write errors back to writing/error.md and reading/error.md

Environment:
  HALFBAND_ADDR            listen address (default 127.0.0.1:8080)
  HALFBAND_DB              database file (default ~/.local/share/halfband/halfband.db)
  HALFBAND_ALLOW_SIGNUP    allow new accounts (default true)
  HALFBAND_SECURE_COOKIES  send cookies over HTTPS only; set to true in production (default false)
  HALFBAND_TRUST_PROXY     read the client address from X-Forwarded-For (default false)
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "halfband:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) (err error) {
	command := "serve"
	if len(args) > 0 {
		command, args = args[0], args[1:]
	}
	if command != "serve" && command != "import" && command != "export" {
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("unknown command %q", command)
	}
	path, err := databasePath()
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, st.Close()) }()
	if command == "serve" {
		return serve(ctx, st)
	}
	return notes(ctx, st, command, args)
}

func databasePath() (string, error) {
	if p := os.Getenv("HALFBAND_DB"); p != "" {
		return filepath.Abs(p)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "halfband", "halfband.db"), nil
}

func envBool(name string, fallback bool) (bool, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("%s must be true or false, got %q", name, raw)
	}
	return v, nil
}

func notes(ctx context.Context, st *store.Store, command string, args []string) error {
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	name := fs.String("user", "", "account to use")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *name == "" || fs.NArg() != 1 {
		return fmt.Errorf("usage: halfband %s -user NAME FOLDER", command)
	}
	u, err := st.UserByName(ctx, *name)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("no account named %q; create it in the web app first", *name)
	}
	if err != nil {
		return err
	}
	if command == "export" {
		return importer.ExportErrors(ctx, st, u, fs.Arg(0))
	}
	im := &importer.Importer{Store: st, User: u, Out: os.Stdout, Now: u.Today()}
	return im.Run(ctx, fs.Arg(0))
}

func serve(ctx context.Context, st *store.Store) error {
	signup, err1 := envBool("HALFBAND_ALLOW_SIGNUP", true)
	secure, err2 := envBool("HALFBAND_SECURE_COOKIES", false)
	proxy, err3 := envBool("HALFBAND_TRUST_PROXY", false)
	if err := errors.Join(err1, err2, err3); err != nil {
		return err
	}
	app, err := web.New(st, web.Config{AllowSignup: signup, SecureCookies: secure, TrustProxy: proxy})
	if err != nil {
		return err
	}
	handler, err := app.Handler()
	if err != nil {
		return err
	}
	if err := st.Backup(ctx); err != nil {
		return err
	}
	go backupDaily(ctx, st)

	addr := os.Getenv("HALFBAND_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	srv := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 60 * time.Second, IdleTimeout: 2 * time.Minute}
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	slog.Info("listening", "url", "http://"+addr)
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

func backupDaily(ctx context.Context, st *store.Store) {
	tick := time.NewTicker(24 * time.Hour)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := st.Backup(ctx); err != nil {
				slog.Error("daily backup", "err", err)
			}
		}
	}
}
