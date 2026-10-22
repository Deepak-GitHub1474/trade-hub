package database

const (
	KeySession   = "session"
	KeyLogin     = "login"
	KeyRate      = "rate"
	KeyBook      = "book"
	KeyPositions = "positions"
	KeyHoldings  = "holdings"
	KeyFunds     = "funds"
	KeyTrades    = "trades"
)

var accountKinds = []string{KeySession, KeyLogin, KeyRate, KeyBook, KeyPositions, KeyHoldings, KeyFunds, KeyTrades}

func AccountKey(kind, accountID string) string { return "th:" + kind + ":" + accountID }

func AccountKeys(accountID string) []string {
	keys := make([]string, len(accountKinds))
	for i, kind := range accountKinds {
		keys[i] = AccountKey(kind, accountID)
	}
	return keys
}
