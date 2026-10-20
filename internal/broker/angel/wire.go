package angel

import (
	"strconv"
	"strings"
	"time"

	"trade-hub/internal/broker"
)

type num float64

func (n *num) UnmarshalJSON(b []byte) error {
	f, err := strconv.ParseFloat(strings.Trim(string(b), `"`), 64)
	if err != nil {
		f = 0
	}
	*n = num(f)
	return nil
}

var products = map[broker.Product]string{
	broker.MIS:  "INTRADAY",
	broker.CNC:  "DELIVERY",
	broker.NRML: "CARRYFORWARD",
}

var orderTypes = map[broker.OrderType]struct{ name, variety string }{
	broker.Market:    {"MARKET", "NORMAL"},
	broker.Limit:     {"LIMIT", "NORMAL"},
	broker.StopLimit: {"STOPLOSS_LIMIT", "STOPLOSS"},
	broker.StopMkt:   {"STOPLOSS_MARKET", "STOPLOSS"},
}

func product(p string) broker.Product {
	switch p {
	case "DELIVERY":
		return broker.CNC
	case "CARRYFORWARD", "MARGIN":
		return broker.NRML
	}
	return broker.MIS
}

func orderType(t string) broker.OrderType {
	for k, v := range orderTypes {
		if v.name == t {
			return k
		}
	}
	return broker.Limit
}

func status(s string) broker.Status {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "complete":
		return broker.Complete
	case "cancelled":
		return broker.Cancelled
	case "rejected":
		return broker.Rejected
	case "trigger pending":
		return broker.TriggerPending
	}
	return broker.Open
}

func parseTime(s string) time.Time {
	t, err := time.ParseInLocation("02-Jan-2006 15:04:05", s, ist)
	if err != nil {
		return time.Now()
	}
	return t
}

func money(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}
