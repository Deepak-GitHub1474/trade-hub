package account

import (
	"context"

	"trade-hub/internal/bus"
	"trade-hub/internal/response"
)

func Register(srv *bus.Server, svc *Service) error {
	return srv.Routes(map[string]bus.Handler{
		"trade.account.link": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[LinkRequest](data)
			if err != nil {
				return response.Fail(err)
			}
			view, err := svc.Link(ctx, req)
			return bus.Reply("Broker account linked.", view, err)
		},
		"trade.account.list": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[ListRequest](data)
			if err != nil {
				return response.Fail(err)
			}
			views, err := svc.List(ctx, req.UserID)
			return bus.Reply("Broker accounts fetched.", views, err)
		},
		"trade.account.update": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[UpdateRequest](data)
			if err != nil {
				return response.Fail(err)
			}
			view, err := svc.Update(ctx, req)
			return bus.Reply("Broker account updated.", view, err)
		},
		"trade.account.login_url": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[LoginURLRequest](data)
			if err != nil {
				return response.Fail(err)
			}
			url, err := svc.LoginURL(ctx, req)
			return bus.Reply("Broker login link ready.", LoginURLReply{URL: url}, err)
		},
		"trade.account.connect": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[ConnectRequest](data)
			if err != nil {
				return response.Fail(err)
			}
			view, err := svc.Connect(ctx, req)
			return bus.Reply("Broker logged in.", view, err)
		},
		"trade.account.unlink": func(ctx context.Context, data []byte) response.Envelope {
			req, err := bus.Decode[UnlinkRequest](data)
			if err != nil {
				return response.Fail(err)
			}
			return bus.Reply("Broker account unlinked.", nil, svc.Unlink(ctx, req.UserID, req.AccountID))
		},
	})
}
