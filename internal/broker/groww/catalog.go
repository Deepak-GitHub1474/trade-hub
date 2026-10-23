package groww

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"trade-hub/internal/broker"
)

const (
	instrumentsURL = "https://growwapi-assets.groww.in/instruments/instrument.csv"
	refreshHour    = 8
	retryEvery     = time.Minute
	loadTimeout    = 3 * time.Minute
)

var derivativeExchange = map[string]string{"NSE": "NFO", "BSE": "BFO"}

var indexUnderlyings = map[string]bool{
	"NIFTY": true, "BANKNIFTY": true, "FINNIFTY": true, "MIDCPNIFTY": true, "NIFTYNXT50": true,
	"SENSEX": true, "BANKEX": true, "SENSEX50": true,
}

type catalog struct {
	mu       sync.RWMutex
	byToken  map[string]broker.Instrument
	byBroker map[string]string
}

func (c *catalog) run(ctx context.Context, client *http.Client, log *slog.Logger) {
	for {
		wait := untilRefresh(time.Now())
		if err := c.load(ctx, client); err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Warn("groww instruments not loaded", "err", err)
			wait = retryEvery
		} else {
			log.Info("groww instruments loaded", "count", c.size())
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (c *catalog) load(ctx context.Context, client *http.Client) error {
	ctx, cancel := context.WithTimeout(ctx, loadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, instrumentsURL, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("instruments: HTTP %d", res.StatusCode)
	}
	byToken, byBroker, err := parse(res.Body)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.byToken, c.byBroker = byToken, byBroker
	c.mu.Unlock()
	return nil
}

func parse(r io.Reader) (map[string]broker.Instrument, map[string]string, error) {
	cr := csv.NewReader(r)
	cr.ReuseRecord = true
	cr.FieldsPerRecord = -1
	head, err := cr.Read()
	if err != nil {
		return nil, nil, fmt.Errorf("instruments: %w", err)
	}
	col := map[string]int{}
	for i, name := range head {
		col[name] = i
	}
	for _, name := range []string{"exchange", "exchange_token", "trading_symbol", "instrument_type", "segment", "series", "underlying_symbol", "expiry_date", "strike_price", "lot_size", "tick_size"} {
		if _, ok := col[name]; !ok {
			return nil, nil, fmt.Errorf("instruments: column %q missing", name)
		}
	}
	byToken := map[string]broker.Instrument{}
	byBroker := map[string]string{}
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("instruments: %w", err)
		}
		get := func(name string) string {
			if i := col[name]; i < len(rec) {
				return rec[i]
			}
			return ""
		}
		inst, ok := instrument(get)
		if !ok {
			continue
		}
		if _, dup := byToken[inst.Token]; dup {
			continue
		}
		byToken[inst.Token] = inst
		byBroker[inst.Exchange+"|"+inst.Symbol] = inst.Token
	}
	if len(byToken) == 0 {
		return nil, nil, errors.New("instruments: none usable")
	}
	return byToken, byBroker, nil
}

func instrument(get func(string) string) (broker.Instrument, bool) {
	exchange, symbol := get("exchange"), get("trading_symbol")
	lot, _ := strconv.Atoi(get("lot_size"))
	tick, _ := strconv.ParseFloat(get("tick_size"), 64)
	inst := broker.Instrument{
		Exchange: exchange, Symbol: symbol, BrokerToken: get("exchange_token"),
		LotSize: max(lot, 1), TickSize: tick,
	}
	if get("segment") == cash {
		if exchange != "NSE" || get("instrument_type") != "EQ" || get("series") != "EQ" {
			return inst, false
		}
		inst.Kind, inst.Token = broker.KindEquity, "NSE:"+broker.KindEquity+":"+symbol
		return inst, true
	}
	name, venue := get("underlying_symbol"), derivativeExchange[exchange]
	if get("segment") != fno || venue == "" || name == "" || exchange == "BSE" && !indexUnderlyings[name] {
		return inst, false
	}
	expiry, err := time.Parse(time.DateOnly, get("expiry_date"))
	if err != nil {
		return inst, false
	}
	prefix := venue + ":%s:" + name + ":" + expiry.Format("20060102")
	switch side := get("instrument_type"); side {
	case "FUT":
		inst.Kind, inst.Token = broker.KindFuture, fmt.Sprintf(prefix, broker.KindFuture)
	case "CE", "PE":
		strike, err := strconv.ParseFloat(get("strike_price"), 64)
		if err != nil {
			return inst, false
		}
		inst.Kind = broker.KindOption
		inst.Token = fmt.Sprintf(prefix, broker.KindOption) + ":" + strconv.FormatFloat(strike, 'f', -1, 64) + ":" + side
	default:
		return inst, false
	}
	return inst, true
}

func (c *catalog) instrument(token string) (broker.Instrument, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.byToken == nil {
		return broker.Instrument{}, broker.Unavailable("Groww instruments are still loading. Try again shortly.")
	}
	inst, ok := c.byToken[token]
	if !ok {
		return broker.Instrument{}, broker.NotFound("Unknown instrument " + token + ".")
	}
	return inst, nil
}

func (c *catalog) canonical(exchange, symbol string) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if exchange == "" {
		exchange = "NSE"
	}
	return c.byBroker[exchange+"|"+symbol]
}

func (c *catalog) size() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.byToken)
}

func untilRefresh(now time.Time) time.Duration {
	local := now.In(ist)
	next := time.Date(local.Year(), local.Month(), local.Day(), refreshHour, 0, 0, 0, ist)
	if !next.After(local) {
		next = next.AddDate(0, 0, 1)
	}
	return next.Sub(local)
}
