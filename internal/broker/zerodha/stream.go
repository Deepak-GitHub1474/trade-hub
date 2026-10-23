package zerodha

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/gorilla/websocket"

	"trade-hub/internal/broker"
)

const (
	streamURL     = "wss://ws.kite.trade"
	pingEvery     = 2500 * time.Millisecond
	idleTimeout   = 10 * time.Second
	writeTimeout  = 5 * time.Second
	maxFrame      = 1 << 20
	handshakeWait = 10 * time.Second
)

type message struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

func (z *Zerodha) Stream(ctx context.Context, s broker.Session, onUpdate func(broker.OrderStatus)) error {
	q := url.Values{"api_key": {s.Key}, "access_token": {s.Token}}
	dialer := websocket.Dialer{HandshakeTimeout: handshakeWait, Proxy: http.ProxyFromEnvironment}
	conn, res, err := dialer.DialContext(ctx, z.stream+"?"+q.Encode(), nil)
	if err != nil {
		if res != nil && (res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden) {
			return broker.SessionExpired("Zerodha order stream refused the session.")
		}
		return broker.Unavailable("Zerodha order stream is not reachable.")
	}
	defer conn.Close()
	conn.SetReadLimit(maxFrame)

	done := make(chan struct{})
	defer close(done)
	go keepAlive(ctx, conn, done)

	for {
		conn.SetReadDeadline(time.Now().Add(idleTimeout))
		kind, data, err := conn.ReadMessage()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return broker.Unavailable("Zerodha order stream dropped.")
		}
		if kind != websocket.TextMessage {
			continue
		}
		st, ok, err := z.update(data)
		if err != nil {
			return err
		}
		if ok {
			onUpdate(st)
		}
	}
}

func keepAlive(ctx context.Context, conn *websocket.Conn, done <-chan struct{}) {
	t := time.NewTicker(pingEvery)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			conn.Close()
			return
		case <-t.C:
			conn.SetWriteDeadline(time.Now().Add(writeTimeout))
			if conn.WriteMessage(websocket.TextMessage, []byte("ping")) != nil {
				conn.Close()
				return
			}
		}
	}
}

func (z *Zerodha) update(data []byte) (broker.OrderStatus, bool, error) {
	var m message
	if json.Unmarshal(data, &m) != nil {
		return broker.OrderStatus{}, false, nil
	}
	switch m.Type {
	case "error":
		var text string
		json.Unmarshal(m.Data, &text)
		if text == "TokenException" {
			return broker.OrderStatus{}, false, broker.SessionExpired("Zerodha order stream: session expired.")
		}
		return broker.OrderStatus{}, false, broker.Unavailable("Zerodha order stream: " + text)
	case "order":
		var r orderRow
		if json.Unmarshal(m.Data, &r) != nil || r.OrderID == "" {
			return broker.OrderStatus{}, false, nil
		}
		return z.orderStatus(r), true, nil
	}
	return broker.OrderStatus{}, false, nil
}
