package order

import (
	"fmt"
	"math"
	"regexp"

	"trade-hub/internal/broker"
	"trade-hub/internal/response"
)

const maxQuantity = 1_000_000

var clientOrderIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

func invalid(format string, args ...any) error {
	return response.New(response.CodeInvalidOrder, fmt.Sprintf(format, args...))
}

func CheckTicket(t Ticket) error {
	switch {
	case t.Token == "" || len(t.Token) > 80:
		return invalid("token is missing or invalid.")
	case t.Side != broker.Buy && t.Side != broker.Sell:
		return invalid("side must be BUY or SELL.")
	case t.Product != broker.MIS && t.Product != broker.CNC && t.Product != broker.NRML:
		return invalid("product must be MIS, CNC or NRML.")
	case t.Quantity <= 0 || t.Quantity > maxQuantity:
		return invalid("quantity must be between 1 and %d.", maxQuantity)
	case t.Price < 0 || t.TriggerPrice < 0:
		return invalid("price and trigger_price cannot be negative.")
	}
	switch t.Type {
	case broker.Market:
		if t.TriggerPrice != 0 {
			return invalid("MARKET orders take no trigger_price.")
		}
	case broker.Limit:
		if t.Price <= 0 || t.TriggerPrice != 0 {
			return invalid("LIMIT orders need a price and no trigger_price.")
		}
	case broker.StopLimit:
		if t.Price <= 0 || t.TriggerPrice <= 0 {
			return invalid("SL orders need a price and a trigger_price.")
		}
	case broker.StopMkt:
		if t.TriggerPrice <= 0 {
			return invalid("SL-M orders need a trigger_price.")
		}
	default:
		return invalid("type must be MARKET, LIMIT, SL or SL-M.")
	}
	return nil
}

func checkInstrument(t Ticket, inst broker.Instrument) error {
	if inst.LotSize > 1 && t.Quantity%inst.LotSize != 0 {
		return invalid("quantity must be a multiple of the lot size %d.", inst.LotSize)
	}
	if t.Product == broker.CNC && inst.Kind != broker.KindEquity {
		return invalid("CNC is only for equity; use NRML for futures and options.")
	}
	if t.Product == broker.NRML && inst.Kind == broker.KindEquity {
		return invalid("NRML is only for futures and options; use CNC for equity delivery.")
	}
	if t.Type != broker.Market && !onTick(t.Price, inst.TickSize) {
		return invalid("price must be a multiple of the tick size %g.", inst.TickSize)
	}
	if !onTick(t.TriggerPrice, inst.TickSize) {
		return invalid("trigger_price must be a multiple of the tick size %g.", inst.TickSize)
	}
	return nil
}

func onTick(price, tick float64) bool {
	if price == 0 || tick <= 0 {
		return true
	}
	steps := price / tick
	return math.Abs(steps-math.Round(steps)) < 1e-6
}

func checkConvert(c ConvertRequest) error {
	valid := func(p broker.Product) bool { return p == broker.MIS || p == broker.CNC || p == broker.NRML }
	switch {
	case c.Token == "" || len(c.Token) > 80:
		return invalid("token is missing or invalid.")
	case c.Side != broker.Buy && c.Side != broker.Sell:
		return invalid("side must be BUY or SELL.")
	case c.Quantity <= 0 || c.Quantity > maxQuantity:
		return invalid("quantity must be between 1 and %d.", maxQuantity)
	case !valid(c.From) || !valid(c.To) || c.From == c.To:
		return invalid("from and to must be two different products: MIS, CNC or NRML.")
	}
	return nil
}

func checkConvertInstrument(c ConvertRequest, inst broker.Instrument) error {
	if inst.LotSize > 1 && c.Quantity%inst.LotSize != 0 {
		return invalid("quantity must be a multiple of the lot size %d.", inst.LotSize)
	}
	carry := broker.NRML
	if inst.Kind == broker.KindEquity {
		carry = broker.CNC
	}
	if c.From != broker.MIS && c.From != carry || c.To != broker.MIS && c.To != carry {
		return invalid("This instrument converts only between MIS and %s.", carry)
	}
	return nil
}
