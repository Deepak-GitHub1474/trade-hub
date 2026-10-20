package angel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"trade-hub/internal/broker"
)

const (
	scripURL    = "https://margincalculator.angelone.in/OpenAPI_File/files/OpenAPIScripMaster.json"
	refreshHour = 8
	retryEvery  = time.Minute
	loadTimeout = 3 * time.Minute
)

type scrip struct {
	Token          string `json:"token"`
	Symbol         string `json:"symbol"`
	Name           string `json:"name"`
	Expiry         string `json:"expiry"`
	Strike         num    `json:"strike"`
	LotSize        num    `json:"lotsize"`
	InstrumentType string `json:"instrumenttype"`
	Exchange       string `json:"exch_seg"`
	TickSize       num    `json:"tick_size"`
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
			log.Warn("angel instruments not loaded", "err", err)
			wait = retryEvery
		} else {
			log.Info("angel instruments loaded", "count", c.size())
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, scripURL, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("scrip master: HTTP %d", res.StatusCode)
	}
	dec := json.NewDecoder(res.Body)
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return errors.New("scrip master: not a list")
	}
	byToken := map[string]broker.Instrument{}
	byBroker := map[string]string{}
	for dec.More() {
		var s scrip
		if err := dec.Decode(&s); err != nil {
			return fmt.Errorf("scrip master: %w", err)
		}
		inst, ok := instrument(s)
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
		return errors.New("scrip master: no instruments")
	}
	c.mu.Lock()
	c.byToken, c.byBroker = byToken, byBroker
	c.mu.Unlock()
	return nil
}

func (c *catalog) instrument(token string) (broker.Instrument, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.byToken == nil {
		return broker.Instrument{}, broker.Unavailable("Angel One instruments are still loading. Try again shortly.")
	}
	inst, ok := c.byToken[token]
	if !ok {
		return broker.Instrument{}, broker.NotFound("Unknown instrument " + token + ".")
	}
	return inst, nil
}

func (c *catalog) canonical(exchange, brokerToken string) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.byBroker[exchange+"|"+brokerToken]
}

func (c *catalog) size() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.byToken)
}

func instrument(s scrip) (broker.Instrument, bool) {
	inst := broker.Instrument{
		Exchange: s.Exchange, Symbol: s.Symbol, BrokerToken: s.Token,
		LotSize: max(int(s.LotSize), 1), TickSize: float64(s.TickSize) / 100,
	}
	if s.Exchange == "NSE" && s.InstrumentType == "" && strings.HasSuffix(s.Symbol, "-EQ") {
		inst.Kind, inst.Token = broker.KindEquity, "NSE:"+broker.KindEquity+":"+s.Name
		return inst, true
	}
	if s.Exchange != "NFO" && !(s.Exchange == "BFO" && strings.HasSuffix(s.InstrumentType, "IDX")) {
		return inst, false
	}
	expiry, err := time.Parse("02Jan2006", s.Expiry)
	if err != nil {
		return inst, false
	}
	prefix := s.Exchange + ":%s:" + s.Name + ":" + expiry.Format("20060102")
	switch s.InstrumentType {
	case "FUTIDX", "FUTSTK":
		inst.Kind, inst.Token = broker.KindFuture, fmt.Sprintf(prefix, broker.KindFuture)
	case "OPTIDX", "OPTSTK":
		side := s.Symbol[max(len(s.Symbol)-2, 0):]
		if side != "CE" && side != "PE" {
			return inst, false
		}
		strike := strconv.FormatFloat(float64(s.Strike)/100, 'f', -1, 64)
		inst.Kind, inst.Token = broker.KindOption, fmt.Sprintf(prefix, broker.KindOption)+":"+strike+":"+side
	default:
		return inst, false
	}
	return inst, true
}

func untilRefresh(now time.Time) time.Duration {
	local := now.In(ist)
	next := time.Date(local.Year(), local.Month(), local.Day(), refreshHour, 0, 0, 0, ist)
	if !next.After(local) {
		next = next.AddDate(0, 0, 1)
	}
	return next.Sub(local)
}
