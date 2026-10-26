package angel

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"trade-hub/internal/broker"
)

const (
	streamURL     = "wss://tns.angelone.in/smart-order-update"
	pingEvery     = 10 * time.Second
	idleTimeout   = 35 * time.Second
	writeTimeout  = 5 * time.Second
	maxFrame      = 1 << 20
	handshakeWait = 10 * time.Second
)

type frame struct {
	StatusCode num      `json:"status-code"`
	Error      string   `json:"error-message"`
	Order      *bookRow `json:"orderData"`
}

func (a *Angel) Stream(ctx context.Context, s broker.Session, onUpdate func(broker.OrderStatus)) error {
	dialer := websocket.Dialer{HandshakeTimeout: handshakeWait, Proxy: http.ProxyFromEnvironment, NetDialContext: a.net.Dial(s.IP)}
	conn, res, err := dialer.DialContext(ctx, streamURL, http.Header{"Authorization": {"Bearer " + s.Token}})
	if err != nil {
		if res != nil && (res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden) {
			return broker.SessionExpired("Angel One order stream refused the session.")
		}
		return broker.Unavailable("Angel One order stream is not reachable.")
	}
	defer conn.Close()
	conn.SetReadLimit(maxFrame)

	done := make(chan struct{})
	defer close(done)
	go keepAlive(ctx, conn, done)

	for {
		conn.SetReadDeadline(time.Now().Add(idleTimeout))
		_, data, err := conn.ReadMessage()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return broker.Unavailable("Angel One order stream dropped.")
		}
		st, ok, err := a.update(data)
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

func (a *Angel) update(data []byte) (broker.OrderStatus, bool, error) {
	if strings.EqualFold(strings.TrimSpace(string(data)), "pong") {
		return broker.OrderStatus{}, false, nil
	}
	var f frame
	if json.Unmarshal(data, &f) != nil {
		return broker.OrderStatus{}, false, nil
	}
	switch code := int(f.StatusCode); {
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return broker.OrderStatus{}, false, broker.SessionExpired("Angel One order stream: " + f.Error)
	case code != 0 && code != http.StatusOK:
		return broker.OrderStatus{}, false, broker.Unavailable("Angel One order stream: " + f.Error)
	case f.Order == nil || f.Order.OrderID == "":
		return broker.OrderStatus{}, false, nil
	}
	return a.orderStatus(*f.Order), true, nil
}
