package kiteconnect

import (
	"testing"
)

// Candle rows with fewer than six fields must return an error, not panic.
func TestFormatHistoricalDataShortCandle(t *testing.T) {
	c := &Client{}
	for _, row := range [][]interface{}{{}, {"2020-01-01T00:00:00+0530", 1.0}} {
		_, err := c.formatHistoricalData(historicalDataReceived{Candles: [][]interface{}{row}})
		if err == nil {
			t.Fatalf("expected an error for a %d field candle", len(row))
		}
	}
}
