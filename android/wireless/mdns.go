package wireless

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"strings"
	"time"
)

// Services Wireless debugging advertises over mDNS.
const (
	// PairingService is advertised while the pairing code dialog is open.
	PairingService = "_adb-tls-pairing._tcp.local."
	// ConnectService is advertised while Wireless debugging is on.
	ConnectService = "_adb-tls-connect._tcp.local."
)

// A Service is an instance of a service found with Browse.
type Service struct {
	Instance string // such as "adb-1323945515003058-XJmMWv"
	Port     int
	IPs      []net.IP
}

var mdnsGroup = &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}

// Browse asks the local network for instances of service and returns
// those that answer within ctx's deadline, or within a second without
// one. It asks twice: from an ordinary port, which responders such as
// adbd's answer directly (mDNS's legacy unicast), and from mDNS's own
// port, whose answers come by multicast, as Android's own responder
// sends them. On a phone, apps should prefer Android's NsdManager, which
// may see what this doesn't.
func Browse(ctx context.Context, service string) ([]Service, error) {
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(time.Second)
	}
	var conns []*net.UDPConn
	if c, err := net.ListenUDP("udp4", &net.UDPAddr{}); err == nil {
		conns = append(conns, c)
	}
	// Taken by another responder on some systems; legacy unicast then
	// has to do.
	if c, err := net.ListenMulticastUDP("udp4", nil, mdnsGroup); err == nil {
		conns = append(conns, c)
	}
	if len(conns) == 0 {
		return nil, errors.New("wireless: can't open a UDP socket for mDNS")
	}
	packets := make(chan []byte, 64)
	done := make(chan struct{})
	query := mdnsQuery(service)
	for _, c := range conns {
		defer c.Close()
		c.SetDeadline(deadline)
		go func() {
			defer func() { done <- struct{}{} }()
			buf := make([]byte, 9000)
			for {
				n, _, err := c.ReadFromUDP(buf)
				if err != nil {
					return
				}
				packets <- append([]byte(nil), buf[:n]...)
			}
		}()
		// Ask again after a little while: mDNS answers can be lost.
		for _, wait := range []time.Duration{0, 250 * time.Millisecond, 500 * time.Millisecond} {
			time.AfterFunc(wait, func() { c.WriteToUDP(query, mdnsGroup) })
		}
	}
	go func() {
		<-ctx.Done()
		for _, c := range conns {
			c.SetDeadline(time.Now())
		}
	}()
	found := map[string]*Service{}
	var order []string
	for running := len(conns); running > 0; {
		var msg []byte
		select {
		case <-done:
			running--
			continue
		case msg = <-packets:
		}
		for _, s := range parseServices(msg, service) {
			if f, ok := found[s.Instance]; ok {
				if s.Port != 0 {
					f.Port = s.Port
				}
				f.IPs = appendNew(f.IPs, s.IPs)
				continue
			}
			s := s
			found[s.Instance] = &s
			order = append(order, s.Instance)
		}
	}
	var out []Service
	for _, name := range order {
		if s := found[name]; s.Port != 0 {
			out = append(out, *s)
		}
	}
	return out, nil
}

func appendNew(ips, more []net.IP) []net.IP {
next:
	for _, ip := range more {
		for _, have := range ips {
			if have.Equal(ip) {
				continue next
			}
		}
		ips = append(ips, ip)
	}
	return ips
}

const (
	typeA   = 1
	typePTR = 12
	typeSRV = 33
)

func mdnsQuery(name string) []byte {
	b := make([]byte, 12)
	binary.BigEndian.PutUint16(b[4:], 1) // one question
	b = appendName(b, name)
	b = binary.BigEndian.AppendUint16(b, typePTR)
	return binary.BigEndian.AppendUint16(b, 1) // IN
}

func appendName(b []byte, name string) []byte {
	for _, label := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		b = append(b, byte(len(label)))
		b = append(b, label...)
	}
	return append(b, 0)
}

// parseServices returns the instances of service a DNS message names,
// with the ports and addresses it gives for them.
func parseServices(msg []byte, service string) []Service {
	if len(msg) < 12 {
		return nil
	}
	qd := int(binary.BigEndian.Uint16(msg[4:]))
	rrs := int(binary.BigEndian.Uint16(msg[6:])) + int(binary.BigEndian.Uint16(msg[8:])) + int(binary.BigEndian.Uint16(msg[10:]))
	off := 12
	for i := 0; i < qd; i++ {
		var ok bool
		if _, off, ok = readName(msg, off); !ok || off+4 > len(msg) {
			return nil
		}
		off += 4
	}
	type srv struct {
		port   int
		target string
	}
	var instances []string
	srvs := map[string]srv{}
	addrs := map[string][]net.IP{}
	for i := 0; i < rrs; i++ {
		name, next, ok := readName(msg, off)
		if !ok || next+10 > len(msg) {
			break
		}
		typ := binary.BigEndian.Uint16(msg[next:])
		size := int(binary.BigEndian.Uint16(msg[next+8:]))
		data := next + 10
		if data+size > len(msg) {
			break
		}
		switch typ {
		case typePTR:
			if strings.EqualFold(name, service) {
				if target, _, ok := readName(msg, data); ok {
					instances = append(instances, target)
				}
			}
		case typeSRV:
			if size >= 7 {
				target, _, _ := readName(msg, data+6)
				srvs[strings.ToLower(name)] = srv{int(binary.BigEndian.Uint16(msg[data+4:])), strings.ToLower(target)}
			}
		case typeA:
			if size == 4 {
				addrs[strings.ToLower(name)] = append(addrs[strings.ToLower(name)], net.IP(append([]byte(nil), msg[data:data+4]...)))
			}
		}
		off = data + size
	}
	var out []Service
	for _, inst := range instances {
		s := Service{Instance: strings.TrimSuffix(strings.TrimSuffix(inst, "."+service), "."+strings.TrimSuffix(service, "."))}
		if r, ok := srvs[strings.ToLower(inst)]; ok {
			s.Port = r.port
			s.IPs = addrs[r.target]
		}
		out = append(out, s)
	}
	return out
}

// readName reads a possibly compressed name at off, returning it with a
// trailing dot and the offset after it.
func readName(msg []byte, off int) (string, int, bool) {
	var labels []string
	end := -1
	for jumps := 0; jumps < 20; {
		if off >= len(msg) {
			return "", 0, false
		}
		l := int(msg[off])
		switch {
		case l == 0:
			if end < 0 {
				end = off + 1
			}
			return strings.Join(labels, ".") + ".", end, true
		case l&0xc0 == 0xc0:
			if off+1 >= len(msg) {
				return "", 0, false
			}
			if end < 0 {
				end = off + 2
			}
			off = int(binary.BigEndian.Uint16(msg[off:]) & 0x3fff)
			jumps++
		default:
			if off+1+l > len(msg) {
				return "", 0, false
			}
			labels = append(labels, string(msg[off+1:off+1+l]))
			off += 1 + l
		}
	}
	return "", 0, false
}
