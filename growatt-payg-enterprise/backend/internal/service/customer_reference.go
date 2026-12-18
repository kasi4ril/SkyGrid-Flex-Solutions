package service

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// Nigerian state codes (ISO 3166-2:NG) used to build the customer reference.
var nigeriaStateCodes = map[string]string{
	"ABIA": "AB", "ADAMAWA": "AD", "AKWA IBOM": "AK", "ANAMBRA": "AN", "BAUCHI": "BA",
	"BAYELSA": "BY", "BENUE": "BE", "BORNO": "BO", "CROSS RIVER": "CR", "DELTA": "DE",
	"EBONYI": "EB", "EDO": "ED", "EKITI": "EK", "ENUGU": "EN", "FCT": "FC",
	"FCT ABUJA": "FC", "ABUJA": "FC", "ABUJA FCT": "FC", "FEDERAL CAPITAL TERRITORY": "FC",
	"GOMBE": "GO", "IMO": "IM", "JIGAWA": "JI", "KADUNA": "KD", "KANO": "KN",
	"KATSINA": "KT", "KEBBI": "KE", "KOGI": "KO", "KWARA": "KW", "LAGOS": "LA",
	"NASARAWA": "NA", "NIGER": "NI", "OGUN": "OG", "ONDO": "ON", "OSUN": "OS",
	"OYO": "OY", "PLATEAU": "PL", "RIVERS": "RI", "SOKOTO": "SO", "TARABA": "TA",
	"YOBE": "YO", "ZAMFARA": "ZA",
}

// StateCode returns the 2-letter code for a Nigerian state name (or "NG" if unknown).
func StateCode(stateName string) string {
	clean := strings.ToUpper(strings.TrimSpace(stateName))
	if clean == "" {
		return "NG"
	}
	if code, ok := nigeriaStateCodes[clean]; ok {
		return code
	}
	// Try a prefix match for names like "LAGOS STATE".
	for name, code := range nigeriaStateCodes {
		if strings.HasPrefix(clean, name) {
			return code
		}
	}
	return "NG"
}

// ReferenceGenerator issues sequential customer references per state per year:
// e.g. KN-SKG-2026-000001, PL-SKG-2026-000001.
type ReferenceGenerator struct {
	mu       sync.Mutex
	counters map[string]int // key: STATE-YEAR
	now      func() time.Time
}

// NewReferenceGenerator constructs a reference generator.
func NewReferenceGenerator() *ReferenceGenerator {
	return &ReferenceGenerator{
		counters: make(map[string]int),
		now:      func() time.Time { return time.Now().UTC() },
	}
}

// Next returns the next unique customer reference for the given state.
func (g *ReferenceGenerator) Next(stateName string) string {
	code := StateCode(stateName)
	year := g.now().Year()
	key := fmt.Sprintf("%s-%d", code, year)
	g.mu.Lock()
	g.counters[key]++
	seq := g.counters[key]
	g.mu.Unlock()
	return fmt.Sprintf("%s-SKG-%d-%06d", code, year, seq)
}
