package store

import (
	_ "embed"
	"encoding/json"
	"sync"
)

//go:embed model_prices.json
var modelPriceCatalog []byte

// Prices is the price catalog that ships in the binary (NOTICE): every
// command prices with the catalog of the binary that runs it. The slice is
// shared: callers must not modify it.
func Prices() []ModelPrice { return catalog() }

var catalog = sync.OnceValue(func() []ModelPrice {
	var prices []ModelPrice
	if err := json.Unmarshal(modelPriceCatalog, &prices); err != nil {
		panic("store: decoding the embedded price catalog: " + err.Error())
	}
	return prices
})
