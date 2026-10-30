package groww

import (
	"strconv"
	"strings"
	"time"

	"trade-hub/internal/broker"
)

const (
	cash = "CASH"
	fno  = "FNO"
)

var segments = []string{cash, fno}

var errDuplicate = broker.Refused("Groww already has an order with this reference.")

func segmentOf(kind string) string {
	if kind == broker.KindEquity {
		return cash
	}
	return fno
}

func orderType(t broker.OrderType) string {
	if t == broker.StopMkt {
		return "SL_M"
	}
	return string(t)
}

func parseOrderType(t string) broker.OrderType {
	switch strings.ToUpper(t) {
	case "MARKET", "MKT":
		return broker.Market
	case "SL":
		return broker.StopLimit
	case "SL_M":
		return broker.StopMkt
	}
	return broker.Limit
}

func product(p string) broker.Product {
	switch strings.ToUpper(p) {
	case "CNC":
		return broker.CNC
	case "NRML":
		return broker.NRML
	}
	return broker.MIS
}

func status(s string) broker.Status {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "TRIGGER_PENDING":
		return broker.TriggerPending
	case "EXECUTED", "DELIVERY_AWAITED", "COMPLETED":
		return broker.Complete
	case "CANCELLED":
		return broker.Cancelled
	case "REJECTED", "FAILED":
		return broker.Rejected
	}
	return broker.Open
}

func parseTime(s string) time.Time {
	for _, layout := range []string{"2006-01-02T15:04:05", time.DateTime, time.RFC3339} {
		if t, err := time.ParseInLocation(layout, s, ist); err == nil {
			return t
		}
	}
	return time.Now()
}

func money(v float64) float64 {
	f, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', 2, 64), 64)
	return f
}
