package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

//go:embed web/index.html web/style.css web/dist/*.js assets/*.svg
var ui embed.FS

func (s *server) handler() http.Handler {
	m := http.NewServeMux()
	m.Handle("/api/", s.routes())
	m.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		data, _ := ui.ReadFile("web/index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(data)
	})
	m.Handle("GET /web/", http.FileServerFS(ui))
	m.Handle("GET /assets/", http.FileServerFS(ui))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		m.ServeHTTP(w, r)
	})
}
func run() error {
	s := server{agents: map[string]agent{}}
	addr := flag.String("listen", "127.0.0.1:3000", "HTTP address")
	flag.StringVar(&s.dir, "state", "state", "private directory for project configuration and tokens")
	paths := map[string]bool{}
	flag.Func("host", "NAME=/absolute/path/reef.sock (repeatable)", func(v string) error {
		n, path, ok := strings.Cut(v, "=")
		if !ok || !slug.MatchString(n) || path == "" {
			return errors.New("expected NAME=socket")
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		if _, ok = s.agents[n]; ok || paths[abs] {
			return errors.New("duplicate host or socket")
		}
		s.agents[n] = connect(n, abs)
		paths[abs] = true
		return nil
	})
	flag.Parse()
	if len(s.agents) == 0 {
		return errors.New("configure at least one -host")
	}
	syscall.Umask(0077)
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	lf, err := os.OpenFile(filepath.Join(s.dir, ".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lf.Close()
	if err = syscall.Flock(int(lf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("state already in use")
	}
	if err = s.load(); err != nil {
		return err
	}
	httpd := http.Server{Addr: *addr, Handler: s.handler(), ReadTimeout: 10 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	done := make(chan struct{})
	go func() {
		<-ctx.Done()
		shutdown, release := context.WithTimeout(context.Background(), 10*time.Second)
		defer release()
		httpd.Shutdown(shutdown)
		close(done)
	}()
	log.Printf("ShoalStack on %s | administrator key file: %s", *addr, filepath.Join(s.dir, "admin.token"))
	if err = httpd.ListenAndServe(); err != http.ErrServerClosed {
		return err
	}
	<-done
	return nil
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
