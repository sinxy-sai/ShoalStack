package main

import (
	"context"
	"crypto/tls"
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

// All replicas use the same local state directory and address. Only the
// lock owner loads state or binds a listener. Waiters hold no cached tokens.
func acquire(ctx context.Context, f *os.File, standby bool) error {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}
		if !standby {
			return errors.New("state already in use")
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(250 * time.Millisecond):
		}
	}
}
func run() error {
	s := server{agents: map[string]agent{}, sockets: map[string]string{}}
	standby := flag.Bool("standby", false, "wait for exclusive control directory ownership")
	flag.Func("floating-ips", "comma-separated list of operator-owned IPv4 addresses", s.addIPs)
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
		s.sockets[n] = abs
		paths[abs] = true
		return nil
	})
	remote := flag.String("nodes", "", "JSON registry of remote management endpoints")
	fabric := flag.String("dhcp-fabric", "", "private ReefVirt LAN directory")
	fence := flag.Bool("fence", false, "send etcd ownership revision to enrolled hosts")
	endpoint := flag.String("etcd", "", "comma-separated v3 gateways for one etcd cluster")
	namespace := flag.String("cluster", "default", "isolated registry name")
	services := flag.String("services", "", "operator load balancer policy JSON")
	webhook := flag.String("alert-webhook", "", "HTTPS endpoint for alert transitions")
	placementFile := flag.String("placement", "", "placement and immutable image policy JSON")
	external := flag.String("federation", "", "OAuth introspection and project grants JSON")
	cert := flag.String("tls-cert", "", "HTTPS certificate chain")
	key := flag.String("tls-key", "", "HTTPS private key")
	exportPath := flag.String("registry-export", "", "export registry to new file and exit")
	importPath := flag.String("registry-import", "", "import export into empty registry and exit")
	edge := flag.String("edge", "", "serve static TCP/HTTP routes without the controller")
	flag.Parse()
	if *edge != "" {
		if *services != "" || *endpoint != "" || *exportPath != "" || *importPath != "" || *remote != "" || len(s.agents) > 0 {
			return errors.New("use a separate process for edge forwarding")
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return runEdge(ctx, *edge)
	}
	copying := *exportPath != "" || *importPath != ""
	if *placementFile != "" {
		if e := s.readPolicy(*placementFile); e != nil {
			return e
		}
	}
	if (*cert == "") != (*key == "") {
		return errors.New("require TLS certificate and key together")
	}
	if *external != "" {
		var err error
		if s.federation, err = loadFederation(*external); err != nil {
			return err
		}
	}
	if *remote != "" {
		if err := s.register(*remote); err != nil {
			return err
		}
	}
	if !copying && len(s.agents) == 0 {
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
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err = acquire(ctx, lf, *standby); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return nil
	}
	if *endpoint != "" {
		s.store, err = openStore(*endpoint, *namespace)
		if err != nil {
			return err
		}
		if err = s.store.acquire(ctx, *standby); err != nil {
			return err
		}
		defer s.store.close()
		go s.store.maintain(ctx, cancel)
	}
	if copying {
		return s.registryCopy(*importPath, *exportPath)
	}
	if *fence {
		if err = s.fenceAgents(); err != nil {
			return err
		}
	}
	if err = s.load(); err != nil {
		return err
	}
	if err = s.recoverTasks(); err != nil {
		return err
	}
	if *fabric != "" {
		closeDHCP, err := s.startDHCP(*fabric)
		if err != nil {
			return err
		}
		defer closeDHCP()
	}
	if *services != "" {
		if err := s.startServices(ctx, *services); err != nil {
			return err
		}
	}
	if *webhook != "" {
		if err = s.webhook(ctx, *webhook); err != nil {
			return err
		}
	}
	go s.heartbeat(ctx)
	httpd := http.Server{Addr: *addr, Handler: s.gate(s.handler()), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Minute, WriteTimeout: 31 * time.Minute, IdleTimeout: 60 * time.Second}
	done := make(chan struct{})
	go func() {
		<-ctx.Done()
		shutdown, release := context.WithTimeout(context.Background(), 10*time.Second)
		defer release()
		httpd.Shutdown(shutdown)
		close(done)
	}()
	log.Printf("ShoalStack on %s | administrator key file: %s", *addr, filepath.Join(s.dir, "admin.token"))
	if *cert != "" {
		httpd.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		err = httpd.ListenAndServeTLS(*cert, *key)
	} else {
		err = httpd.ListenAndServe()
	}
	if err != http.ErrServerClosed {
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
