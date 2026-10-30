package groww

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nkeys"

	"trade-hub/internal/broker"
)

const (
	socketURL      = "wss://socket-api.groww.in"
	socketTokenURL = "/v1/api/apex/v1/socket/token/create/"
	equityTopic    = "stocks/order/updates.apex."
	fnoTopic       = "stocks_fo/order/updates.apex."
	connectWait    = 10 * time.Second
	detailWait     = 10 * time.Second
	updateBuffer   = 64
)

var segmentNames = map[uint64]string{0: cash, 1: fno}

var socketHeaders = http.Header{
	"X-Client-Id":               {"growwapi"},
	"X-Client-Platform":         {"growwapi-python-client"},
	"X-Client-Platform-Version": {"0.0.6"},
}

type socketGrant struct {
	Token          string `json:"token"`
	SubscriptionID string `json:"subscriptionId"`
}

type pinnedDialer struct {
	dial func(context.Context, string, string) (net.Conn, error)
}

func (d pinnedDialer) Dial(network, address string) (net.Conn, error) {
	return d.dial(context.Background(), network, address)
}

func (g *Groww) grant(ctx context.Context, s broker.Session, public string) (socketGrant, error) {
	var grant socketGrant
	body := map[string]string{"socketKey": public}
	if err := g.call(ctx, s.Token, s.IP, http.MethodPost, socketTokenURL, body, &grant, true, socketHeaders); err != nil {
		return socketGrant{}, err
	}
	if grant.Token == "" || grant.SubscriptionID == "" {
		return socketGrant{}, broker.Unavailable("Groww did not grant an order stream.")
	}
	return grant, nil
}

func (g *Groww) Stream(ctx context.Context, s broker.Session, onUpdate func(broker.OrderStatus)) error {
	user, err := nkeys.CreateUser()
	if err != nil {
		return err
	}
	public, _ := user.PublicKey()
	seed, _ := user.Seed()
	grant, err := g.grant(ctx, s, public)
	if err != nil {
		return err
	}

	closed := make(chan struct{})
	nc, err := nats.Connect(g.socket,
		nats.UserJWTAndSeed(grant.Token, string(seed)),
		nats.Name("trade-hub-groww"),
		nats.SetCustomDialer(pinnedDialer{dial: g.net.Dial(s.IP)}),
		nats.WebSocketConnectionHeaders(http.Header{"Sec-WebSocket-Protocol": {"nats"}}),
		nats.Timeout(connectWait),
		nats.NoReconnect(),
		nats.PingInterval(time.Minute),
		nats.ClosedHandler(func(*nats.Conn) { close(closed) }),
	)
	if err != nil {
		if errors.Is(err, nats.ErrAuthorization) || errors.Is(err, nats.ErrAuthExpired) {
			return broker.SessionExpired("Groww order stream refused the session.")
		}
		return broker.Unavailable("Groww order stream is not reachable.")
	}
	defer nc.Close()

	updates := make(chan update, updateBuffer)
	handle := func(m *nats.Msg) {
		u, ok := parseUpdate(m.Data)
		if !ok {
			return
		}
		select {
		case updates <- u:
		default:
			g.log.Warn("groww order update dropped", "order_id", u.orderID)
		}
	}
	for _, topic := range []string{equityTopic, fnoTopic} {
		if _, err := nc.Subscribe(topic+grant.SubscriptionID, handle); err != nil {
			return broker.Unavailable("Groww order stream refused the subscription.")
		}
	}
	if err := nc.FlushTimeout(connectWait); err != nil {
		return broker.Unavailable("Groww order stream did not answer.")
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-closed:
			return broker.Unavailable("Groww order stream dropped.")
		case u := <-updates:
			callCtx, cancel := context.WithTimeout(ctx, detailWait)
			st, err := g.detail(callCtx, s, u.orderID, u.segment)
			cancel()
			if err != nil {
				if broker.Is(err, broker.CodeSessionExpired) {
					return err
				}
				g.log.Warn("groww order detail not read", "order_id", u.orderID, "err", err)
				continue
			}
			onUpdate(st)
		}
	}
}

type update struct {
	orderID string
	segment string
}

func parseUpdate(data []byte) (update, bool) {
	inner, ok := field(data, 2)
	if !ok {
		return update{}, false
	}
	id, ok := field(inner, 7)
	if !ok || len(id) == 0 {
		return update{}, false
	}
	u := update{orderID: string(id), segment: cash}
	if seg, ok := varintField(inner, 12); ok {
		if name, known := segmentNames[seg]; known {
			u.segment = name
		}
	}
	return u, true
}

func field(data []byte, want uint64) ([]byte, bool) {
	var found []byte
	ok := walk(data, func(num, wire uint64, value []byte, _ uint64) {
		if num == want && wire == 2 {
			found = value
		}
	})
	return found, ok && found != nil
}

func varintField(data []byte, want uint64) (uint64, bool) {
	var found uint64
	seen := false
	walk(data, func(num, wire uint64, _ []byte, v uint64) {
		if num == want && wire == 0 {
			found, seen = v, true
		}
	})
	return found, seen
}

func walk(data []byte, visit func(num, wire uint64, value []byte, v uint64)) bool {
	for len(data) > 0 {
		key, n := varint(data)
		if n == 0 {
			return false
		}
		data = data[n:]
		num, wire := key>>3, key&7
		switch wire {
		case 0:
			v, n := varint(data)
			if n == 0 {
				return false
			}
			visit(num, wire, nil, v)
			data = data[n:]
		case 1:
			if len(data) < 8 {
				return false
			}
			data = data[8:]
		case 2:
			size, n := varint(data)
			if n == 0 || uint64(len(data)-n) < size {
				return false
			}
			visit(num, wire, data[n:n+int(size)], 0)
			data = data[n+int(size):]
		case 5:
			if len(data) < 4 {
				return false
			}
			data = data[4:]
		default:
			return false
		}
	}
	return true
}

func varint(data []byte) (uint64, int) {
	var v uint64
	for i := 0; i < len(data) && i < 10; i++ {
		v |= uint64(data[i]&0x7f) << (7 * i)
		if data[i] < 0x80 {
			return v, i + 1
		}
	}
	return 0, 0
}
