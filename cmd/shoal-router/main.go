// Linux gateway for a single tenant LAN in a dedicated network namespace.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/sinxy-sai/ShoalStack/internal/router"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func run() error {
	file := flag.String("config", "", "operator router JSON")
	dir := flag.String("fabric", "", "private ReefVirt fabric")
	apply := flag.Bool("apply", false, "configure pre-created TAP and forward frames")
	flag.Parse()
	var cfg router.Config
	b, e := os.ReadFile(*file)
	if e != nil {
		return e
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if e = dec.Decode(&cfg); e != nil {
		return e
	}
	rules, gw, e := cfg.Compile()
	if e != nil {
		return e
	}
	if !*apply {
		fmt.Print(rules)
		return nil
	}
	st, e := os.Lstat(*dir)
	if e != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return errors.New("private fabric required")
	}
	fwd, e := os.ReadFile("/proc/sys/net/ipv4/ip_forward")
	if e != nil || strings.TrimSpace(string(fwd)) != "1" {
		return errors.New("enable IPv4 forwarding in the gateway namespace")
	}
	link, e := net.InterfaceByName(cfg.Tap)
	if e != nil || link.Flags&net.FlagUp != 0 {
		return errors.New("require dedicated, down TAP")
	}
	f, e := os.OpenFile("/dev/net/tun", os.O_RDWR, 0)
	if e != nil {
		return e
	}
	defer f.Close()
	var req struct {
		Name  [16]byte
		Flags uint16
		Pad   [22]byte
	}
	copy(req.Name[:], cfg.Tap)
	req.Flags = 0x1002
	if _, _, err := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), syscall.TUNSETIFF, uintptr(unsafe.Pointer(&req))); err != 0 {
		return err
	}
	cmd := exec.Command("nft", "-f", "-")
	cmd.Stdin = strings.NewReader(rules)
	cmd.Stderr = os.Stderr
	if e = cmd.Run(); e != nil {
		return e
	}
	if e = exec.Command("ip", "addr", "replace", gw, "dev", cfg.Tap).Run(); e != nil {
		return e
	}
	if e = exec.Command("ip", "link", "set", cfg.Tap, "up").Run(); e != nil {
		return e
	}
	defer exec.Command("ip", "link", "set", cfg.Tap, "down").Run()
	path := filepath.Join(*dir, "router-"+cfg.Tap+".lan")
	c, e := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if e != nil {
		return e
	}
	defer c.Close()
	defer os.Remove(path)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(stop)
	go func() { <-stop; c.Close() }()
	segment := cfg.Project + "/" + cfg.Network
	tag := append([]byte{byte(len(segment))}, segment...)
	errs := make(chan error, 1)
	go func() {
		buf := make([]byte, 65536)
		for {
			n, e := f.Read(buf)
			if e != nil {
				errs <- e
				c.Close()
				return
			}
			peers, _ := filepath.Glob(filepath.Join(*dir, "*.lan"))
			for _, peer := range peers {
				if peer != path {
					c.SetWriteDeadline(time.Now().Add(10 * time.Millisecond))
					c.WriteToUnix(append(tag, buf[:n]...), &net.UnixAddr{Name: peer, Net: "unixgram"})
				}
			}
		}
	}()
	buf := make([]byte, 65536)
	for {
		n, _, e := c.ReadFromUnix(buf)
		if e != nil {
			select {
			case reason := <-errs:
				return reason
			default:
				return e
			}
		}
		if n >= len(tag)+14 && string(buf[:len(tag)]) == string(tag) {
			if _, e = f.Write(buf[len(tag):n]); e != nil {
				return e
			}
		}
	}
}
func main() {
	if e := run(); e != nil {
		log.Fatal(e)
	}
}
