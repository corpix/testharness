//go:build linux

package grpcserver

import (
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netns"
	"golang.org/x/net/dns/dnsmessage"

	atlasnet "git.tatikoma.dev/corpix/atlas/net"
)

// NamespaceServers binds a service, an abstract socket and a DNS server
// inside one Linux namespace. Rotate moves the service to a different
// loopback address, so redialing requires fresh resolver results.
type NamespaceServers struct {
	handle   netns.NsHandle
	listener net.Listener
	server   *Server
	dns      net.PacketConn
	address  atomic.Pointer[[4]byte]
	Target   string
	Abstract string
}

func InNamespace(t testing.TB, entry string) *NamespaceServers {
	t.Helper()
	handle, err := netns.GetFromPath(entry)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	namespaced, err := netlink.NewHandleAt(handle)
	if err != nil {
		t.Fatal(err)
	}
	link, err := namespaced.LinkByName("lo")
	if err == nil {
		err = namespaced.LinkSetUp(link)
	}
	_ = namespaced.Close()
	if err != nil {
		t.Fatal(err)
	}

	s := &NamespaceServers{handle: handle}
	s.address.Store(&[4]byte{127, 0, 0, 1})
	s.listener = s.listen(t, "tcp4", "127.0.0.1:0")
	s.server = New(t, false)
	s.server.Serve(t, s.listener)

	abstract := s.listen(t, "unix", "@grpc-"+strings.ReplaceAll(t.Name(), "/", "-"))
	s.server.Serve(t, abstract)
	s.Abstract = "unix-abstract:" + strings.TrimPrefix(abstract.Addr().String(), "@")
	var packet net.PacketConn
	if err := atlasnet.WithNs(handle, func() error {
		var err error
		packet, err = net.ListenPacket("udp4", "127.0.0.1:0")
		return err
	}); err != nil {
		if packet != nil {
			_ = packet.Close()
		}
		t.Fatal(err)
	}
	s.dns = packet
	done := make(chan struct{})
	go func() { defer close(done); s.serveDNS() }()
	t.Cleanup(func() { _ = packet.Close(); <-done })
	s.Target = fmt.Sprintf("dns://%s/grpc-fixture.test:%d", packet.LocalAddr(), s.listener.Addr().(*net.TCPAddr).Port)
	return s
}

func (s *NamespaceServers) listen(t testing.TB, network, address string) net.Listener {
	t.Helper()
	var listener net.Listener
	if err := atlasnet.WithNs(s.handle, func() error {
		var err error
		listener, err = net.Listen(network, address)
		return err
	}); err != nil {
		if listener != nil {
			_ = listener.Close()
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

// Rotate removes the previous transport and changes the DNS answer.
func (s *NamespaceServers) Rotate(t testing.TB) {
	t.Helper()
	port := s.listener.Addr().(*net.TCPAddr).Port
	next := s.listen(t, "tcp4", fmt.Sprintf("127.0.0.2:%d", port))
	server := New(t, false)
	server.Serve(t, next)
	s.address.Store(&[4]byte{127, 0, 0, 2})
	s.server.GRPC.Stop()
	s.server, s.listener = server, next
}

func (s *NamespaceServers) serveDNS() {
	data := make([]byte, 4096)
	for {
		n, from, err := s.dns.ReadFrom(data)
		if err != nil {
			return
		}
		var query dnsmessage.Message
		if query.Unpack(data[:n]) != nil {
			continue
		}
		reply := dnsmessage.Message{
			Header:    dnsmessage.Header{ID: query.ID, Response: true, Authoritative: true, RecursionAvailable: true},
			Questions: query.Questions,
		}
		for _, q := range query.Questions {
			if q.Type == dnsmessage.TypeA && q.Name.String() == "grpc-fixture.test." {
				reply.Answers = append(reply.Answers, dnsmessage.Resource{
					Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class, Type: dnsmessage.TypeA, TTL: 1},
					Body:   &dnsmessage.AResource{A: *s.address.Load()},
				})
			}
		}
		if packed, err := reply.Pack(); err == nil {
			_, _ = s.dns.WriteTo(packed, from)
		}
	}
}
