package order

import (
	"context"

	"trade-hub/internal/bus"
	"trade-hub/internal/response"
)

func Register(srv *bus.Server, svc *Service) error {
	return srv.Routes(map[string]bus.Handler{
		"trade.order.place": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[PlaceRequest](data)
			if err != nil {
				return response.Fail(err)
			}
			rec, err := svc.Place(ctx, req)
			if err != nil && !rec.ID.IsZero() {
				return response.FailWith(err, map[string]any{"order": rec})
			}
			return bus.Reply("Order placed.", rec, err)
		},
		"trade.order.modify": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[ModifyRequest](data)
			if err != nil {
				return response.Fail(err)
			}
			return bus.Reply("Order modified.", nil, svc.Modify(ctx, req))
		},
		"trade.order.cancel": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[CancelRequest](data)
			if err != nil {
				return response.Fail(err)
			}
			return bus.Reply("Order cancelled.", nil, svc.Cancel(ctx, req))
		},
		"trade.order.convert": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[ConvertRequest](data)
			if err != nil {
				return response.Fail(err)
			}
			return bus.Reply("Position converted.", nil, svc.Convert(ctx, req))
		},
		"trade.order.margin": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[MarginRequest](data)
			if err != nil {
				return response.Fail(err)
			}
			margin, err := svc.Margin(ctx, req.UserID, req.AccountID, []Ticket{req.Ticket})
			return bus.Reply("Margin calculated.", margin, err)
		},
		"trade.order.list": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[ListRequest](data)
			if err != nil {
				return response.Fail(err)
			}
			book, err := svc.List(ctx, req)
			return bus.Reply("Orders fetched.", book, err)
		},
		"trade.order.history": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[HistoryRequest](data)
			if err != nil {
				return response.Fail(err)
			}
			recs, err := svc.History(ctx, req)
			return bus.Reply("Order history fetched.", recs, err)
		},
	})
}
