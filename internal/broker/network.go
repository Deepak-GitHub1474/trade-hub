package broker

import (
	"context"
	"net"
	"net/http"
	"time"
)

const (
	IPv4 = "ipv4"
	IPv6 = "ipv6"
)

type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

type Network struct {
	v4, v6 *http.Client
	dial4  dialFunc
	dial6  dialFunc
}

func NewNetwork(timeout time.Duration) *Network {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	pin := func(family string) dialFunc {
		return func(ctx context.Context, _, addr string) (net.Conn, error) {
			return dialer.DialContext(ctx, family, addr)
		}
	}
	client := func(dial dialFunc) *http.Client {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.DialContext = dial
		t.MaxIdleConnsPerHost = 32
		return &http.Client{Transport: t, Timeout: timeout}
	}
	n := &Network{dial4: pin("tcp4"), dial6: pin("tcp6")}
	n.v4, n.v6 = client(n.dial4), client(n.dial6)
	return n
}

func (n *Network) Client(ip string) *http.Client {
	if ip == IPv6 {
		return n.v6
	}
	return n.v4
}

func (n *Network) Dial(ip string) dialFunc {
	if ip == IPv6 {
		return n.dial6
	}
	return n.dial4
}
