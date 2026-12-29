package main

import (
	"context"
	"strings"
	"time"

	"candle/exness"
	"candle/market"
	"candle/trading"
)

// Exness's market data reads the Exness trading account kept with the other
// exchange accounts (the 交易所 API dialog): its credentials never go into
// settings.json, so no export, share link or sync folder carries them.

// exnessProfile is the Exness account the charts read: the default
// exchange account when it is Exness's, else the first Exness one.
func (a *application) exnessProfile() (trading.Config, bool) {
	profiles := a.realAccountProfiles()
	if cfg, ok := trading.DefaultConfig(profiles); ok && cfg.Exchange == trading.Exness {
		return cfg, true
	}
	for _, p := range profiles {
		if p.Exchange == trading.Exness {
			return p, true
		}
	}
	return trading.Config{}, false
}

// exnessFeed is the feed of the EXNESS: markets; with no account its every
// call says how to set one up.
func (a *application) exnessFeed() market.Exness {
	cfg, ok := a.exnessProfile()
	if !ok {
		return market.Exness{}
	}
	return a.exnessFeedOf(cfg)
}

func (a *application) exnessFeedOf(cfg trading.Config) market.Exness {
	return market.Exness{API: &exness.Client{HTTP: a.bin.HTTP, Creds: trading.ExnessCredentials(cfg)}}
}

// chartsRead is whether the EXNESS: charts read cfg's account.
func (a *application) chartsRead(cfg trading.Config) bool {
	now, ok := a.exnessProfile()
	return ok && now.AccountID == cfg.AccountID && now.Gateway == cfg.Gateway
}

// resetExness drops the instruments read with the account before, for an
// account added, changed or deleted, and reads the new one's. What streams
// with an account no longer read from connects again.
func (a *application) resetExness() {
	was := a.exnessCreds
	a.exnessGen++
	a.exnessList, a.exnessByID, a.exnessLoading = nil, nil, false
	a.searchGen++
	a.loadExness()
	if a.exnessCreds != was {
		a.reconnectExness()
	}
}

// reconnectExness reads the EXNESS: markets shown anew, nothing of the
// account before left among their bars and prices.
func (a *application) reconnectExness() {
	for sym := range a.infos {
		if market.IsExness(sym) {
			delete(a.infos, sym)
		}
	}
	for sym := range a.quotes {
		if market.IsExness(sym) {
			delete(a.quotes, sym)
		}
	}
	for sym := range a.dayOpens {
		if market.IsExness(sym) {
			delete(a.dayOpens, sym)
		}
	}
	for key, f := range a.secFeeds {
		if market.IsExness(key) && !strings.Contains(key, runAccountMark) {
			f.stop()
			delete(a.secFeeds, key)
			a.secRev++
		}
	}
	var open []*cell
	for _, c := range a.allCells() {
		charted := c.share != nil && market.IsExness(c.symbol)
		if charted {
			open = append(open, c)
		}
		a.on(c, func() {
			for _, cs := range c.compares {
				if !market.IsExness(cs.Symbol) {
					continue
				}
				if cs.stop != nil {
					cs.stop()
					cs.stop = nil
				}
				cs.Bars, cs.AtStart, cs.Older, cs.Err = nil, false, false, ""
				if c.share != nil && !charted {
					a.fetchCompare(cs)
				}
			}
			if charted { // all first: a feed goes with the last chart on it
				a.park()
			}
		})
	}
	for _, c := range open {
		a.on(c, func() { a.open(c.symbol, c.interval) })
	}
	a.watchQuotes()
}

// loadExness reads the instruments the Exness account may trade, for the
// search, once there is an account.
func (a *application) loadExness() {
	cfg, _ := a.exnessProfile()
	a.exnessCreds = trading.ExnessCredentials(cfg)
	if a.exnessList != nil || a.exnessLoading {
		return
	}
	feed := a.exnessFeed()
	if feed.API == nil {
		return
	}
	a.exnessLoading = true
	gen := a.exnessGen
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		list, err := market.ExnessList(ctx, feed)
		cancel()
		a.post(func() {
			if gen != a.exnessGen {
				return
			}
			a.exnessLoading = false
			if err != nil {
				return
			}
			byID := make(map[string]int, len(list))
			for i, in := range list {
				byID[in.ID] = i
			}
			a.exnessList, a.exnessByID = list, byID
			a.searchGen++
			a.publishUI()
		})
	})
}
