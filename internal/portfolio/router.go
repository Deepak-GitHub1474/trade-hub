package portfolio

import (
	"context"

	"trade-hub/internal/bus"
	"trade-hub/internal/response"
)

func Register(srv *bus.Server, svc *Service) error {
	return srv.Routes(map[string]bus.Handler{
		"trade.portfolio.positions": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[Request](data)
			if err != nil {
				return response.Fail(err)
			}
			v, err := svc.Positions(ctx, req)
			return bus.Reply("Positions fetched.", v, err)
		},
		"trade.portfolio.holdings": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[Request](data)
			if err != nil {
				return response.Fail(err)
			}
			v, err := svc.Holdings(ctx, req)
			return bus.Reply("Holdings fetched.", v, err)
		},
		"trade.portfolio.trades": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[Request](data)
			if err != nil {
				return response.Fail(err)
			}
			v, err := svc.Trades(ctx, req)
			return bus.Reply("Trades fetched.", v, err)
		},
		"trade.portfolio.funds": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[Request](data)
			if err != nil {
				return response.Fail(err)
			}
			v, err := svc.Funds(ctx, req)
			return bus.Reply("Funds fetched.", v, err)
		},
	})
}
