package bus

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/nats-io/nats.go"

	"trade-hub/internal/response"
)

const (
	queue       = "trade-hub"
	maxInFlight = 256
	timeout     = 30 * time.Second
)

type Handler func(ctx context.Context, data []byte) response.Envelope

type Server struct {
	nc   *nats.Conn
	log  *slog.Logger
	slot chan struct{}
	ctx  context.Context
	wg   sync.WaitGroup
}

func Connect(url string, log *slog.Logger) (*nats.Conn, error) {
	return nats.Connect(url,
		nats.Name("trade-hub"),
		nats.MaxReconnects(-1),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			log.Warn("nats disconnected", "err", err)
		}),
		nats.ReconnectHandler(func(c *nats.Conn) {
			log.Info("nats reconnected", "url", c.ConnectedUrlRedacted())
		}),
	)
}

func NewServer(ctx context.Context, nc *nats.Conn, log *slog.Logger) *Server {
	return &Server{nc: nc, log: log.With("module", "bus"), slot: make(chan struct{}, maxInFlight), ctx: ctx}
}

func (s *Server) Handle(subject string, h Handler) error {
	_, err := s.nc.QueueSubscribe(subject, queue, func(msg *nats.Msg) {
		select {
		case s.slot <- struct{}{}:
		case <-s.ctx.Done():
			return
		}
		s.wg.Add(1)
		go func() {
			defer func() { <-s.slot; s.wg.Done() }()
			s.reply(msg, s.run(subject, h, msg.Data))
		}()
	})
	return err
}

func (s *Server) Wait() {
	s.wg.Wait()
}

func (s *Server) Routes(routes map[string]Handler) error {
	for subject, h := range routes {
		if err := s.Handle(subject, h); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) Publish(subject string, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		s.log.Error("publish encode", "subject", subject, "err", err)
		return
	}
	if err := s.nc.Publish(subject, data); err != nil {
		s.log.Warn("publish", "subject", subject, "err", err)
	}
}

func (s *Server) run(subject string, h Handler, data []byte) (env response.Envelope) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("handler panic", "subject", subject, "panic", r)
			env = response.Fail(nil)
		}
	}()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), timeout)
	defer cancel()
	return h(ctx, data)
}

func (s *Server) reply(msg *nats.Msg, env response.Envelope) {
	if msg.Reply == "" {
		return
	}
	data, err := json.Marshal(env)
	if err != nil {
		s.log.Error("reply encode", "subject", msg.Subject, "err", err)
		return
	}
	if err := msg.Respond(data); err != nil {
		s.log.Warn("reply", "subject", msg.Subject, "err", err)
	}
}

func Decode[T any](data []byte) (T, error) {
	var v T
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return v, response.New(response.CodeBadRequest, "Invalid request: "+err.Error())
	}
	return v, nil
}

func Reply(message string, data any, err error) response.Envelope {
	if err != nil {
		return response.Fail(err)
	}
	return response.Ok(message, data)
}
