package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"time"
)

func (s *server) startDHCP(dir string) (func(), error) {
	st, e := os.Lstat(dir)
	if e != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return nil, errors.New("expected private fabric")
	}
	path := filepath.Join(dir, "dhcp-"+random(5)+".lan")
	c, e := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if e != nil {
		return nil, e
	}
	go func() {
		buf := make([]byte, 65536)
		for {
			n, addr, e := c.ReadFromUnix(buf)
			if e != nil {
				return
			}
			if addr == nil || n < 2 || int(buf[0])+1 >= n {
				continue
			}
			i := int(buf[0]) + 1
			s.mu.RLock()
			packet := s.dhcp(string(buf[1:i]), buf[i:n])
			s.mu.RUnlock()
			if packet != nil {
				c.SetWriteDeadline(time.Now().Add(time.Second))
				c.WriteToUnix(append(buf[:i], packet...), addr)
			}
		}
	}()
	return func() { c.Close(); os.Remove(path) }, nil
}
