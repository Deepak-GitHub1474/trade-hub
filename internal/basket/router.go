package basket

import (
	"context"

	"trade-hub/internal/bus"
	"trade-hub/internal/response"
)

func Register(srv *bus.Server, svc *Service) error {
	return srv.Routes(map[string]bus.Handler{
		"trade.basket.list": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[ListRequest](data)
			if err != nil {
				return response.Fail(err)
			}
			v, err := svc.List(ctx, req)
			return bus.Reply("Baskets fetched.", v, err)
		},
		"trade.basket.save": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[SaveRequest](data)
			if err != nil {
				return response.Fail(err)
			}
			v, err := svc.Save(ctx, req)
			return bus.Reply("Basket saved.", v, err)
		},
		"trade.basket.delete": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[DeleteRequest](data)
			if err != nil {
				return response.Fail(err)
			}
			return bus.Reply("Basket deleted.", nil, svc.Delete(ctx, req))
		},
		"trade.basket.place": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[PlaceRequest](data)
			if err != nil {
				return response.Fail(err)
			}
			v, err := svc.Place(ctx, req)
			return bus.Reply("Basket placed.", v, err)
		},
		"trade.basket.margin": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[MarginRequest](data)
			if err != nil {
				return response.Fail(err)
			}
			v, err := svc.Margin(ctx, req)
			return bus.Reply("Margin calculated.", v, err)
		},
	})
}
