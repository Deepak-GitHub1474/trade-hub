# trade-hub

Broker accounts, orders, portfolio and live order updates over NATS.

## Run locally

```sh
cp .env.example .env
openssl rand -base64 32
docker compose up -d nats mongo redis
set -a; . ./.env; set +a; go run ./cmd/trade-hub
```

Put the generated key in `ENCRYPTION_KEY`. Set `BROKERS=angelone,zerodha,groww,paper` to enable Zerodha, Groww and the paper broker.

Tests: `TEST_REDIS_URL=redis://127.0.0.1:6402/15 TEST_MONGO_URI=mongodb://127.0.0.1:27047 go test -race ./...` (Redis and Mongo tests skip without them).

## Subjects

Request/reply. Every reply is `{success, message, data}`; failures carry `data.code`.

| Subject | Body |
| --- | --- |
| `trade.account.link` | `user_id, broker, account_tag, credentials` |
| `trade.account.list` | `user_id` |
| `trade.account.update` | `user_id, account_id, account_tag?, credentials?` |
| `trade.account.login_url` | `user_id, account_id, redirect_url` |
| `trade.account.connect` | `user_id, account_id, params` |
| `trade.account.unlink` | `user_id, account_id` |
| `trade.order.place` | `user_id, account_id, client_order_id, token, side, product, type, quantity, price, trigger_price` |
| `trade.order.modify` | `user_id, account_id, order_id, token, side, product, type, quantity, price, trigger_price` |
| `trade.order.cancel` | `user_id, account_id, order_id, type` |
| `trade.order.margin` | `user_id, account_id, token, side, product, type, quantity, price, trigger_price` |
| `trade.order.list` | `user_id, account_id` |
| `trade.order.history` | `user_id, account_id, before, limit` |
| `trade.portfolio.positions` | `user_id, account_id` |
| `trade.portfolio.holdings` | `user_id, account_id` |
| `trade.portfolio.funds` | `user_id, account_id` |
| `trade.portfolio.trades` | `user_id, account_id` |
| `trade.stream.lease` | `user_id` |
| `trade.health` | `{}` |

An empty `account_id` uses the user's first account. Order updates are published on `trade.update.<user_id>` while a stream lease is active; renew it every two minutes.

Tokens: `NSE:EQ:RELIANCE`, `NFO:FUT:NIFTY:20261027`, `NFO:OPT:NIFTY:20261027:25000:CE`.

## Credentials

| Broker | Fields |
| --- | --- |
| `angelone` | `client_id, api_key` (log in through `login_url` → `connect`); `mpin, totp_secret` optional for automatic login |
| `paper` | `client_id` |

Angel One accepts orders only from the static IP registered on the SmartAPI app.
