package zerodha

import (
	"strconv"
	"strings"
	"time"

	"trade-hub/internal/broker"
)

func product(p string) broker.Product {
	switch p {
	case "CNC":
		return broker.CNC
	case "NRML":
		return broker.NRML
	}
	return broker.MIS
}

func orderType(t string) broker.OrderType {
	switch t {
	case "MARKET":
		return broker.Market
	case "SL":
		return broker.StopLimit
	case "SL-M":
		return broker.StopMkt
	}
	return broker.Limit
}

func status(s string) broker.Status {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "COMPLETE":
		return broker.Complete
	case "CANCELLED", "CANCELLED AMO", "LAPSED":
		return broker.Cancelled
	case "REJECTED":
		return broker.Rejected
	case "TRIGGER PENDING":
		return broker.TriggerPending
	}
	return broker.Open
}

func parseTime(s string) time.Time {
	t, err := time.ParseInLocation(time.DateTime, s, ist)
	if err != nil {
		return time.Now()
	}
	return t
}

func tradeTime(s string) string {
	t, err := time.ParseInLocation(time.DateTime, s, ist)
	if err != nil {
		return s
	}
	return t.Format(time.TimeOnly)
}

func money(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}
