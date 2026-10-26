package broker

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func listen(t *testing.T, addr string) string {
	t.Helper()
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skipf("no %s loopback: %v", addr, err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	srv.Listener = l
	srv.Start()
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestNetworkPinsFamily(t *testing.T) {
	v4, v6 := listen(t, "127.0.0.1:0"), listen(t, "[::1]:0")
	n := NewNetwork(2 * time.Second)
	get := func(ip, url string) error {
		res, err := n.Client(ip).Get(url)
		if err == nil {
			res.Body.Close()
		}
		return err
	}
	if err := get(IPv4, v4); err != nil {
		t.Fatalf("ipv4 client to ipv4 server: %v", err)
	}
	if err := get(IPv6, v6); err != nil {
		t.Fatalf("ipv6 client to ipv6 server: %v", err)
	}
	if get(IPv4, v6) == nil {
		t.Fatal("ipv4 client must not reach an ipv6 address")
	}
	if get(IPv6, v4) == nil {
		t.Fatal("ipv6 client must not reach an ipv4 address")
	}
	if get("", v4) != nil || get("", v6) == nil {
		t.Fatal("empty ip must behave as ipv4")
	}
	if conn, err := n.Dial(IPv4)(context.Background(), "tcp", v6[len("http://"):]); err == nil {
		conn.Close()
		t.Fatal("ipv4 dialer must not reach an ipv6 address")
	}
}
