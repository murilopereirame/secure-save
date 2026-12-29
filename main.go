// Secure Save keeps versions of game saves from any console, encrypted, on a cloud provider.
package main

import (
	"cmp"
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/murilopereirame/secure-save/internal/api"
	"github.com/murilopereirame/secure-save/internal/auth"
	"github.com/murilopereirame/secure-save/internal/backup"
	"github.com/murilopereirame/secure-save/internal/ps5"
	"github.com/murilopereirame/secure-save/internal/rclone"
	"github.com/murilopereirame/secure-save/internal/store"
)

//go:embed all:web/dist
var web embed.FS

func main() {
	check := flag.Bool("healthcheck", false, "ask the running server whether it is well")
	flag.Parse()
	var err error
	if *check {
		err = healthcheck()
	} else {
		err = run()
	}
	if err != nil {
		slog.Error("stopped", "error", err)
		os.Exit(1)
	}
}

func env(name, fallback string) string { return cmp.Or(os.Getenv(name), fallback) }

func healthcheck() error {
	c := http.Client{Timeout: 3 * time.Second}
	res, err := c.Get("http://127.0.0.1" + env("LISTEN", ":8080") + "/healthz")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.New(res.Status)
	}
	return nil
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	data := env("DATA_DIR", "/data")
	st, err := store.Open(data, os.Getenv("APP_SECRET"))
	if err != nil {
		return err
	}
	rcURL := env("RCLONE_RC_URL", "http://rclone:5572")
	u, err := url.Parse(rcURL)
	if err != nil || u.Hostname() == "" {
		return errors.New("RCLONE_RC_URL is not an address")
	}
	maxMB, err := strconv.ParseInt(env("MAX_UPLOAD_MB", "1024"), 10, 32)
	if err != nil || maxMB < 1 {
		return errors.New("MAX_UPLOAD_MB is not a number")
	}
	rc := &rclone.Client{
		URL: rcURL, User: os.Getenv("RCLONE_RC_USER"), Pass: os.Getenv("RCLONE_RC_PASS"),
		HTTP: &http.Client{Timeout: 2 * time.Minute},
	}

	var sources []backup.Source
	var console *ps5.Source
	if addr := os.Getenv("PS5UPLOAD_URL"); addr != "" {
		console = &ps5.Source{
			Client: &ps5.Client{URL: addr, HTTP: &http.Client{Timeout: 10 * time.Minute}}, Store: st,
			SavesDir: env("PS5UPLOAD_SAVES_DIR", "/ps5upload/saves"), RestoreDir: env("PS5UPLOAD_RESTORE_DIR", "/ps5upload/restore"),
		}
		sources = append(sources, console)
	}

	svc, err := backup.New(backup.Config{
		Store: st, Rclone: rc, ServeHost: u.Hostname(), ResticBin: env("RESTIC_BIN", "restic"), DataDir: data, Sources: sources,
	})
	if err != nil {
		return err
	}
	a := auth.New(st)
	if a.NeedsSetup() {
		fmt.Printf("\n  Open the web page and create your account with this setup code: %s\n\n", a.SetupCode())
	}
	page, err := fs.Sub(web, "web/dist")
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr: env("LISTEN", ":8080"),
		Handler: (&api.Server{
			Store: st, Auth: a, Backup: svc, Rclone: rc, PS5: console, Web: page,
			MaxUpload: maxMB << 20, SecureCookie: os.Getenv("COOKIE_SECURE") == "true",
		}).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Hour, // consoles can be slow
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    32 << 10,
	}
	worker := make(chan struct{})
	go func() { defer close(worker); svc.Run(ctx) }()
	go func() {
		<-ctx.Done()
		quit, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_ = srv.Shutdown(quit)
	}()
	slog.Info("listening", "address", srv.Addr, "ps5upload", console != nil)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-worker
	return nil
}
