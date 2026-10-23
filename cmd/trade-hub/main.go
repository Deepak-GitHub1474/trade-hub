package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"trade-hub/internal/account"
	"trade-hub/internal/basket"
	"trade-hub/internal/broker"
	"trade-hub/internal/broker/angel"
	"trade-hub/internal/broker/groww"
	"trade-hub/internal/broker/paper"
	"trade-hub/internal/broker/zerodha"
	"trade-hub/internal/bus"
	"trade-hub/internal/config"
	"trade-hub/internal/database"
	"trade-hub/internal/order"
	"trade-hub/internal/portfolio"
	"trade-hub/internal/response"
	"trade-hub/internal/stream"
)

func main() {
	cfg, err := config.Load()
	log := newLogger(cfg.LogLevel)
	if err != nil {
		log.Error("config", "err", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg, log); err != nil {
		log.Error("stopped", "err", err)
		os.Exit(1)
	}
	log.Info("shut down")
}

func run(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	brokers, err := newBrokers(ctx, cfg.Brokers, log)
	if err != nil {
		return err
	}
	vault, err := account.NewVault(cfg.EncryptionKey)
	if err != nil {
		return err
	}
	mongoClient, db, err := database.ConnectMongo(ctx, cfg.MongoURI, cfg.MongoDB)
	if err != nil {
		return err
	}
	defer mongoClient.Disconnect(context.Background())
	rdb, err := database.ConnectRedis(ctx, cfg.RedisURL)
	if err != nil {
		return err
	}
	defer rdb.Close()
	accountRepo, err := account.NewRepository(ctx, db)
	if err != nil {
		return err
	}
	orderRepo, err := order.NewRepository(ctx, db)
	if err != nil {
		return err
	}
	basketRepo, err := basket.NewRepository(ctx, db)
	if err != nil {
		return err
	}
	nc, err := bus.Connect(cfg.NatsURL, log)
	if err != nil {
		return err
	}
	srv := bus.NewServer(ctx, nc, log)

	accounts := account.NewService(accountRepo, vault, brokers, rdb, log)
	orders := order.NewService(orderRepo, accounts, order.NewGuard(rdb, cfg.OrdersPerSecond), rdb, log)
	streams := stream.NewManager(ctx, accounts, orders, srv, log)
	accounts.OnChange(streams.Drop)

	for _, register := range []func() error{
		func() error { return account.Register(srv, accounts) },
		func() error { return order.Register(srv, orders) },
		func() error { return portfolio.Register(srv, portfolio.NewService(accounts, rdb)) },
		func() error { return basket.Register(srv, basket.NewService(basketRepo, orders, log)) },
		streams.Register,
		func() error { return srv.Routes(map[string]bus.Handler{"trade.health": health(cfg.Brokers)}) },
	} {
		if err := register(); err != nil {
			nc.Close()
			return err
		}
	}
	go orders.Reconcile(ctx)
	go streams.Sweep(ctx)
	log.Info("ready", "brokers", cfg.Brokers)

	<-ctx.Done()
	if err := nc.Drain(); err != nil {
		log.Warn("nats drain", "err", err)
	}
	srv.Wait()
	return nil
}

func newBrokers(ctx context.Context, names []string, log *slog.Logger) (broker.Registry, error) {
	reg := broker.Registry{}
	for _, name := range names {
		switch name {
		case "angelone":
			reg[name] = angel.New(ctx, log)
		case "paper":
			reg[name] = paper.New()
		case "zerodha":
			reg[name] = zerodha.New(ctx, log)
		case "groww":
			reg[name] = groww.New(ctx, log)
		default:
			return nil, fmt.Errorf("unknown broker %q in BROKERS", name)
		}
	}
	return reg, nil
}

func health(brokers []string) bus.Handler {
	return func(context.Context, []byte) response.Envelope {
		return response.Ok("trade-hub is up.", map[string]any{"brokers": brokers})
	}
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	if err := l.UnmarshalText([]byte(level)); err != nil {
		l = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: l}))
}
