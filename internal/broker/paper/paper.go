package paper

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"trade-hub/internal/broker"
)

const capital = 1_000_000

type book struct {
	orders    []broker.OrderStatus
	positions map[string]*broker.Position
	used      float64
	listeners map[chan broker.OrderStatus]struct{}
}

type Paper struct {
	mu    sync.Mutex
	seq   int
	books map[string]*book
}

func New() *Paper {
	return &Paper{books: map[string]*book{}}
}

func (p *Paper) Name() string { return "paper" }

func (p *Paper) Check(creds broker.Credentials) error {
	if strings.TrimSpace(creds["client_id"]) == "" {
		return broker.BadCredentials("Paper accounts need a client_id.")
	}
	return nil
}

func (p *Paper) CanLogin(broker.Credentials) bool { return true }

func (p *Paper) LoginURL(broker.Credentials, string, string) (string, error) {
	return "", broker.Invalid("Paper accounts log in automatically.")
}

func (p *Paper) Connect(ctx context.Context, creds broker.Credentials, _ map[string]string) (broker.Session, error) {
	return p.Login(ctx, creds)
}

func (p *Paper) Login(_ context.Context, creds broker.Credentials) (broker.Session, error) {
	id := strings.TrimSpace(creds["client_id"])
	if id == "" {
		return broker.Session{}, broker.BadCredentials("Paper accounts need a client_id.")
	}
	return broker.Session{Token: "paper:" + id, ExpiresAt: time.Now().Add(24 * time.Hour)}, nil
}

func (p *Paper) Instrument(_ context.Context, token string) (broker.Instrument, error) {
	parts := strings.Split(token, ":")
	if len(parts) < 3 {
		return broker.Instrument{}, broker.NotFound("Unknown instrument " + token + ".")
	}
	return broker.Instrument{
		Token: token, Exchange: parts[0], Kind: parts[1], Symbol: token,
		BrokerToken: token, LotSize: 1, TickSize: 0.05,
	}, nil
}

func (p *Paper) Place(_ context.Context, s broker.Session, o broker.Order) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	b := p.book(s)
	p.seq++
	st := broker.OrderStatus{
		OrderID: fmt.Sprintf("PAPER%06d", p.seq), OrderTag: o.OrderTag, Token: o.Instrument.Token,
		Exchange: o.Instrument.Exchange, Symbol: o.Instrument.Symbol, Side: o.Side,
		Product: o.Product, Type: o.Type, Quantity: o.Quantity, Price: o.Price,
		TriggerPrice: o.TriggerPrice, Status: broker.Open, UpdatedAt: time.Now(),
	}
	switch o.Type {
	case broker.Market:
		fill(b, &st)
	case broker.StopLimit, broker.StopMkt:
		st.Status = broker.TriggerPending
	}
	b.orders = append(b.orders, st)
	b.notify(st)
	return st.OrderID, nil
}

func (p *Paper) Modify(_ context.Context, s broker.Session, m broker.Modify) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	b := p.book(s)
	st, err := b.live(m.OrderID)
	if err != nil {
		return err
	}
	st.Quantity, st.Price, st.TriggerPrice, st.Type = m.Quantity, m.Price, m.TriggerPrice, m.Type
	st.UpdatedAt = time.Now()
	if m.Type == broker.Market {
		fill(b, st)
	}
	b.notify(*st)
	return nil
}

func (p *Paper) Cancel(_ context.Context, s broker.Session, c broker.Cancel) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	b := p.book(s)
	st, err := b.live(c.OrderID)
	if err != nil {
		return err
	}
	st.Status, st.UpdatedAt = broker.Cancelled, time.Now()
	b.notify(*st)
	return nil
}

func (p *Paper) Orders(_ context.Context, s broker.Session) ([]broker.OrderStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]broker.OrderStatus(nil), p.book(s).orders...), nil
}

func (p *Paper) Trades(_ context.Context, s broker.Session) ([]broker.Trade, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []broker.Trade{}
	for _, o := range p.book(s).orders {
		if o.Status != broker.Complete {
			continue
		}
		out = append(out, broker.Trade{
			TradeID: o.OrderID, OrderID: o.OrderID, Token: o.Token, Exchange: o.Exchange, Symbol: o.Symbol,
			Side: o.Side, Product: o.Product, Quantity: o.FilledQuantity, Price: o.AveragePrice,
			Time: o.UpdatedAt.Format("15:04:05"),
		})
	}
	return out, nil
}

func (p *Paper) Positions(_ context.Context, s broker.Session) ([]broker.Position, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	b := p.book(s)
	out := make([]broker.Position, 0, len(b.positions))
	for _, pos := range b.positions {
		out = append(out, *pos)
	}
	return out, nil
}

func (p *Paper) Holdings(context.Context, broker.Session) ([]broker.Holding, error) {
	return []broker.Holding{}, nil
}

func (p *Paper) Funds(_ context.Context, s broker.Session) (broker.Funds, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	used := p.book(s).used
	return broker.Funds{OpeningBalance: capital, Used: used, Available: capital - used}, nil
}

func (p *Paper) Margin(_ context.Context, _ broker.Session, orders []broker.Order) (float64, error) {
	total := 0.0
	for _, o := range orders {
		total += float64(o.Quantity) * o.Price
	}
	return total, nil
}

func (p *Paper) Convert(_ context.Context, s broker.Session, c broker.Convert) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	b := p.book(s)
	from, ok := b.positions[c.Instrument.Token+"|"+string(c.From)]
	if !ok || from.Quantity == 0 || (from.Quantity > 0) != (c.Side == broker.Buy) || c.Quantity > abs(from.Quantity) {
		return broker.Refused("No matching open position to convert.")
	}
	key := c.Instrument.Token + "|" + string(c.To)
	to, ok := b.positions[key]
	if !ok {
		to = &broker.Position{Token: from.Token, Exchange: from.Exchange, Symbol: from.Symbol, Product: c.To}
		b.positions[key] = to
	}
	value := float64(c.Quantity) * from.AveragePrice
	if c.Side == broker.Buy {
		from.SellQuantity, from.SellValue = from.SellQuantity+c.Quantity, from.SellValue+value
		to.BuyPrice = weighted(to.BuyPrice, to.BuyQuantity, from.AveragePrice, c.Quantity)
		to.BuyQuantity, to.BuyValue = to.BuyQuantity+c.Quantity, to.BuyValue+value
	} else {
		from.BuyQuantity, from.BuyValue = from.BuyQuantity+c.Quantity, from.BuyValue+value
		to.SellPrice = weighted(to.SellPrice, to.SellQuantity, from.AveragePrice, c.Quantity)
		to.SellQuantity, to.SellValue = to.SellQuantity+c.Quantity, to.SellValue+value
	}
	for _, pos := range []*broker.Position{from, to} {
		pos.Quantity = pos.BuyQuantity - pos.SellQuantity
		if pos.Quantity != 0 {
			pos.AveragePrice = (pos.BuyValue - pos.SellValue) / float64(pos.Quantity)
		}
	}
	return nil
}

func (p *Paper) Stream(ctx context.Context, s broker.Session, onUpdate func(broker.OrderStatus)) error {
	ch := make(chan broker.OrderStatus, 64)
	p.mu.Lock()
	b := p.book(s)
	b.listeners[ch] = struct{}{}
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(b.listeners, ch)
		p.mu.Unlock()
	}()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case st := <-ch:
			onUpdate(st)
		}
	}
}

func (p *Paper) book(s broker.Session) *book {
	b, ok := p.books[s.Token]
	if !ok {
		b = &book{positions: map[string]*broker.Position{}, listeners: map[chan broker.OrderStatus]struct{}{}}
		p.books[s.Token] = b
	}
	return b
}

func (b *book) live(orderID string) (*broker.OrderStatus, error) {
	for i := range b.orders {
		st := &b.orders[i]
		if st.OrderID != orderID {
			continue
		}
		if st.Status != broker.Open && st.Status != broker.TriggerPending {
			return nil, broker.Refused("Order " + orderID + " is no longer open.")
		}
		return st, nil
	}
	return nil, broker.Refused("Order " + orderID + " not found.")
}

func (b *book) notify(st broker.OrderStatus) {
	for ch := range b.listeners {
		select {
		case ch <- st:
		default:
		}
	}
}

func fill(b *book, st *broker.OrderStatus) {
	st.Status, st.FilledQuantity, st.AveragePrice = broker.Complete, st.Quantity, st.Price
	key := st.Token + "|" + string(st.Product)
	pos, ok := b.positions[key]
	if !ok {
		pos = &broker.Position{Token: st.Token, Exchange: st.Exchange, Symbol: st.Symbol, Product: st.Product}
		b.positions[key] = pos
	}
	value := float64(st.Quantity) * st.Price
	if st.Side == broker.Buy {
		pos.BuyPrice = weighted(pos.BuyPrice, pos.BuyQuantity, st.Price, st.Quantity)
		pos.BuyQuantity += st.Quantity
		pos.BuyValue += value
		b.used += value
	} else {
		pos.SellPrice = weighted(pos.SellPrice, pos.SellQuantity, st.Price, st.Quantity)
		pos.SellQuantity += st.Quantity
		pos.SellValue += value
		b.used -= value
	}
	pos.Quantity = pos.BuyQuantity - pos.SellQuantity
	if pos.Quantity != 0 {
		pos.AveragePrice = (pos.BuyValue - pos.SellValue) / float64(pos.Quantity)
	}
}

func weighted(avg float64, qty int, price float64, add int) float64 {
	if qty+add == 0 {
		return 0
	}
	return (avg*float64(qty) + price*float64(add)) / float64(qty+add)
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
