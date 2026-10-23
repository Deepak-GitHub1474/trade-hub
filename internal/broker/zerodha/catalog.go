package zerodha

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"trade-hub/internal/broker"
)

const (
	instrumentsURL = baseURL + "/instruments"
	refreshHour    = 8
	retryEvery     = time.Minute
	loadTimeout    = 3 * time.Minute
)

var indexUnderlyings = map[string]bool{
	"NIFTY": true, "BANKNIFTY": true, "FINNIFTY": true, "MIDCPNIFTY": true, "NIFTYNXT50": true,
	"SENSEX": true, "BANKEX": true, "SENSEX50": true, "FOCIT": true,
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
			log.Warn("zerodha instruments not loaded", "err", err)
			wait = retryEvery
		} else {
			log.Info("zerodha instruments loaded", "count", c.size())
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
	req.Header.Set("X-Kite-Version", apiVersion)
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
	head, err := cr.Read()
	if err != nil {
		return nil, nil, fmt.Errorf("instruments: %w", err)
	}
	col := map[string]int{}
	for i, name := range head {
		col[name] = i
	}
	for _, name := range []string{"instrument_token", "tradingsymbol", "name", "expiry", "strike", "tick_size", "lot_size", "instrument_type", "segment", "exchange"} {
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
		get := func(name string) string { return rec[col[name]] }
		inst, ok := instrument(get)
		if !ok {
			continue
		}
		if _, dup := byToken[inst.Token]; dup {
			continue
		}
		byToken[inst.Token] = inst
		byBroker[inst.Exchange+"|"+inst.BrokerToken] = inst.Token
	}
	if len(byToken) == 0 {
		return nil, nil, errors.New("instruments: none usable")
	}
	return byToken, byBroker, nil
}

func instrument(get func(string) string) (broker.Instrument, bool) {
	exchange, segment, symbol := get("exchange"), get("segment"), get("tradingsymbol")
	lot, _ := strconv.Atoi(get("lot_size"))
	tick, _ := strconv.ParseFloat(get("tick_size"), 64)
	inst := broker.Instrument{
		Exchange: exchange, Symbol: symbol, BrokerToken: get("instrument_token"),
		LotSize: max(lot, 1), TickSize: tick,
	}
	switch {
	case segment == "NSE" && exchange == "NSE" && get("instrument_type") == "EQ" && plainEquity(symbol):
		inst.Kind, inst.Token = broker.KindEquity, "NSE:"+broker.KindEquity+":"+symbol
		return inst, true
	case segment != "NFO-FUT" && segment != "NFO-OPT" && segment != "BFO-FUT" && segment != "BFO-OPT":
		return inst, false
	}
	name := get("name")
	if exchange == "BFO" && !indexUnderlyings[name] {
		return inst, false
	}
	expiry, err := time.Parse(time.DateOnly, get("expiry"))
	if err != nil || name == "" {
		return inst, false
	}
	prefix := exchange + ":%s:" + name + ":" + expiry.Format("20060102")
	switch side := get("instrument_type"); side {
	case "FUT":
		inst.Kind, inst.Token = broker.KindFuture, fmt.Sprintf(prefix, broker.KindFuture)
	case "CE", "PE":
		strike, err := strconv.ParseFloat(get("strike"), 64)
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

func plainEquity(symbol string) bool {
	if strings.HasSuffix(symbol, "INAV") {
		return false
	}
	i := strings.LastIndexByte(symbol, '-')
	return i < 0 || len(symbol)-i-1 != 2
}

func (c *catalog) instrument(token string) (broker.Instrument, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.byToken == nil {
		return broker.Instrument{}, broker.Unavailable("Zerodha instruments are still loading. Try again shortly.")
	}
	inst, ok := c.byToken[token]
	if !ok {
		return broker.Instrument{}, broker.NotFound("Unknown instrument " + token + ".")
	}
	return inst, nil
}

func (c *catalog) canonical(exchange string, brokerToken any) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.byBroker[exchange+"|"+fmt.Sprint(brokerToken)]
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
