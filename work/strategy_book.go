package main

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"candle/lang"
	"candle/market"
	"candle/pine"
	"candle/trading"
)

// A liveBook is what a strategy did on a real account: the positions it
// opened there and every deal that closed one, at the prices and with the
// profits the exchange tells. It outlives the run and the program.
type liveBook struct {
	Profile, Symbol, Interval, Strategy string // whose it is; Symbol is the chart's

	Since  int64   // when it began, Unix ms
	Start  float64 // the account's equity then
	Units  float64 // of the strategy's quantity in a lot
	Read   int64   // the deals up to then are in it, and it lacks none
	Held   []liveHeld
	Trades []liveTrade
}

// liveHeld is a position the strategy opened, kept until the deals that
// closed it are read.
type liveHeld struct {
	ID, Lot, Signal, Comment, Why string
	Side                          int
	Volume, Left                  float64 // in lots; Left is what is still open
	Entry, SL, Fee                float64
	Time                          int64
	Sure                          bool `json:",omitempty"` // Entry, Fee and Time are the deal's
}

// liveTrade is one deal that closed a position or a part of it.
type liveTrade struct {
	Deal, Lot, Signal, Comment, Why string
	Side                            int
	Lots, Entry, Exit, Fee, PnL     float64
	In, Out                         int64
}

func (b *liveBook) empty() bool { return len(b.Held)+len(b.Trades) == 0 }

// follow brings the positions up to those f holds, and tells whether that
// changed any.
func (b *liveBook) follow(f *followState, positions []trading.Position, orders []trading.Order, sim *pine.StrategyResult, now int64) bool {
	changed := false
	for _, h := range f.Held {
		if slices.ContainsFunc(b.Held, func(l liveHeld) bool { return l.ID == h.ID }) {
			continue
		}
		l := liveHeld{ID: h.ID, Lot: h.Lot, Side: h.Side, Volume: realValue(h.Volume), Time: now}
		for _, lot := range sim.Open {
			if followLotKey(lot) == h.Lot {
				l.Signal, l.Comment = lot.ID, lot.Comment
			}
		}
		if len(b.Held) == 0 && b.Read < now-exnessClockSlack {
			b.Read = now - exnessClockSlack
		}
		b.Held, changed = append(b.Held, l), true
	}
	// The strategy forgets a trade once it begins anew from the account's money.
	why := func(lot string, to *string) {
		for _, done := range slices.Backward(sim.Trades) {
			if followKey(done.EntryTime, done.EntryID, done.Side) == lot {
				*to = done.ExitID
				return
			}
		}
	}
	for i := range b.Held {
		h := &b.Held[i]
		was := *h
		h.Left = 0
		for _, p := range positions {
			if p.ID != h.ID {
				continue
			}
			if h.Left = realValue(p.Amount); !h.Sure {
				h.Entry = realValue(p.EntryPrice)
			}
		}
		for _, o := range orders {
			if o.PositionID == h.ID && o.StopLoss != "" {
				h.SL = realValue(o.StopLoss)
			}
		}
		why(h.Lot, &h.Why)
		changed = changed || *h != was
	}
	for i := range b.Trades {
		if tr := &b.Trades[i]; tr.Why == "" {
			why(tr.Lot, &tr.Why)
			changed = changed || tr.Why != ""
		}
	}
	return changed
}

// exnessClockSlack is how far this machine's clock may be from the server's.
const exnessClockSlack = int64(10 * time.Minute / time.Millisecond)

// closed is how many lots of the position id the book has the deals of.
func (b *liveBook) closed(id string) float64 {
	sum := 0.0
	for _, tr := range b.Trades {
		if held, _, _ := strings.Cut(tr.Deal, "/"); held == id {
			sum += tr.Lots
		}
	}
	return sum
}

// A trade's Deal is its position's ID and its own.
func dealKey(d trading.Deal) string { return d.PositionID + "/" + d.ID }

// lacking is whether the exchange has deals to tell that are not in the book.
func (b *liveBook) lacking() bool {
	return slices.ContainsFunc(b.Held, func(h liveHeld) bool {
		return !h.Sure || h.Volume-h.Left-b.closed(h.ID) > 1e-6
	})
}

// take enters deals, read at the time now.
func (b *liveBook) take(deals []trading.Deal, now int64) {
	for _, d := range deals {
		i := slices.IndexFunc(b.Held, func(h liveHeld) bool { return h.ID == d.PositionID })
		if i < 0 {
			continue
		}
		h := &b.Held[i]
		at, _ := time.Parse(time.RFC3339, d.Time)
		fee, lots, price := math.Abs(realValue(d.Commission)), realValue(d.Volume), realValue(d.Price)
		switch d.Type {
		case "open":
			if h.Sure {
				continue
			}
			h.Sure, h.Fee = true, fee
			if h.Entry = cmp.Or(price, h.Entry); !at.IsZero() {
				h.Time = at.UnixMilli()
			}
		case "close":
			if slices.ContainsFunc(b.Trades, func(tr liveTrade) bool { return tr.Deal == dealKey(d) }) {
				continue
			}
			if h.Volume > 0 { // its part of what opening cost
				fee += h.Fee * lots / h.Volume
			}
			out := at.UnixMilli()
			if at.IsZero() {
				out = now
			}
			b.Trades = append(b.Trades, liveTrade{Deal: dealKey(d), Lot: h.Lot, Signal: h.Signal, Comment: h.Comment, Why: h.Why, Side: h.Side,
				Lots: lots, Entry: h.Entry, Exit: price, Fee: fee, PnL: realValue(d.Profit.Amount) - fee, In: h.Time, Out: out})
		}
	}
	b.Held = slices.DeleteFunc(b.Held, func(h liveHeld) bool { return h.Left <= 0 && h.Volume-b.closed(h.ID) <= 1e-6 })
	slices.SortStableFunc(b.Trades, func(x, y liveTrade) int { return cmp.Compare(x.Out, y.Out) })
}

// result is the book as a strategy's result on bars, newest is the price now.
func (b *liveBook) result(bars []market.Bar, intervalMs int64) *pine.StrategyResult {
	bar := func(t int64) int { return firstBarAt(bars, t+1) - 1 } // -1 before the first
	trades := make([]pine.StrategyTrade, 0, len(b.Trades))
	var signals []pine.StrategySignal
	entered := map[string]bool{}
	enter := func(lot, id, note string, side int, t int64, price, qty float64) {
		if !entered[lot] {
			entered[lot] = true
			signals = append(signals, pine.StrategySignal{Bar: bar(t), Time: t, Kind: "entry", ID: id, Side: side, Price: price, Qty: qty, Comment: note})
		}
	}
	for _, tr := range b.Trades {
		qty := tr.Lots * b.Units
		trades = append(trades, pine.StrategyTrade{EntryID: tr.Signal, EntryNote: tr.Comment, ExitID: tr.Why, Side: tr.Side, Qty: qty,
			EntryBar: bar(tr.In), ExitBar: bar(tr.Out), EntryTime: tr.In, ExitTime: tr.Out, Entry: tr.Entry, Exit: tr.Exit, Fee: tr.Fee, PnL: tr.PnL})
		position, _, _ := strings.Cut(tr.Deal, "/")
		enter(position, tr.Signal, tr.Comment, tr.Side, tr.In, tr.Entry, qty)
		signals = append(signals, pine.StrategySignal{Bar: bar(tr.Out), Time: tr.Out, Kind: "exit", ID: tr.Why, Side: tr.Side, Price: tr.Exit, Qty: qty})
	}
	var open []pine.StrategyLot
	var fees []float64 // what opening each of them cost
	for _, h := range b.Held {
		enter(h.ID, h.Signal, h.Comment, h.Side, h.Time, h.Entry, h.Volume*b.Units)
		if h.Left > 0 {
			sl := h.SL
			if sl <= 0 {
				sl = math.NaN()
			}
			fees = append(fees, h.Fee*h.Left/h.Volume)
			open = append(open, pine.StrategyLot{ID: h.Signal, Comment: h.Comment, Side: h.Side, Time: h.Time, Price: h.Entry,
				Qty: h.Left * b.Units, Full: h.Volume * b.Units, SL: sl, TP: math.NaN()})
		}
	}
	slices.SortStableFunc(signals, func(x, y pine.StrategySignal) int { return cmp.Compare(x.Bar, y.Bar) })

	first := min(max(bar(b.Since), 0), len(bars))
	curve := make([]float64, 0, len(bars)-first)
	for i := first; i < len(bars); i++ {
		eq := b.Start
		for _, tr := range trades {
			switch {
			case tr.ExitBar <= i:
				eq += tr.PnL
			case tr.EntryBar <= i:
				eq += (bars[i].C - tr.Entry) * tr.Qty * float64(tr.Side)
			}
		}
		for j, l := range open {
			if bar(l.Time) <= i {
				eq += (bars[i].C-l.Price)*l.Qty*float64(l.Side) - fees[j]
			}
		}
		curve = append(curve, eq)
	}
	res := pine.Summary(b.Start, trades, curve, bars, first, intervalMs)
	res.Signals, res.Open = signals, open
	cost := 0.0
	for _, l := range open {
		res.PosSide = l.Side
		res.PosSize += l.Qty * float64(l.Side)
		cost += l.Price * l.Qty * float64(l.Side)
		if res.PosEntryTime == 0 || l.Time < res.PosEntryTime {
			res.PosEntryTime, res.PosEntryBar, res.PosEntryID = l.Time, bar(l.Time), l.ID
		}
	}
	if res.PosSize != 0 {
		digits := 1e3 // as many as a price of that size is quoted with
		if cost/res.PosSize < 100 {
			digits = 1e5
		}
		res.PosAvgPrice = math.Round(cost/res.PosSize*digits) / digits
	}
	return res
}

// bookFor is the book of run on the account id names, new without one.
func (a *application) bookFor(run *autoTradeRuntime, id realIdentity) *liveBook {
	profile := trading.ProfileID(id.Config)
	for _, b := range a.set.AutoTrade.Books {
		if b.Profile == profile && b.Symbol == run.Symbol && b.Interval == run.Interval && b.Strategy == run.Strategy {
			return b
		}
	}
	b := &liveBook{Profile: profile, Symbol: run.Symbol, Interval: run.Interval, Strategy: run.Strategy}
	a.set.AutoTrade.Books = append(a.set.AutoTrade.Books, b)
	return b
}

// lotUnits is how much of symbol, as a strategy counts it, a lot on the
// account is; 0 when nothing told yet.
func (a *application) lotUnits(symbol string) float64 {
	for _, b := range a.set.AutoTrade.Books {
		if b.Symbol == symbol && b.Units > 0 {
			return b.Units
		}
	}
	if tradesInLots(symbol) {
		return goldLot
	}
	return 0
}

// keepBook enters what changed on the account since the last poll, and asks
// the exchange for the deals behind it.
func (a *application) keepBook(run *autoTradeRuntime, id realIdentity, f *followState, st *autoAccountState, positions []trading.Position, sim *pine.StrategyResult, units float64, now time.Time) {
	rt := run.follow
	b := a.bookFor(run, id)
	if !rt.booked {
		if rt.booked = true; b.empty() {
			b.Since, b.Start = now.UnixMilli(), realValue(st.Balances[0].Total)
			a.save()
		}
	}
	b.Units = units
	if b.follow(f, positions, st.Orders, sim, now.UnixMilli()) {
		rt.dealsWait, rt.dealsAt = 0, time.Time{}
		a.save()
	}
	if !b.lacking() {
		b.Read = now.UnixMilli() - exnessClockSlack
		return
	}
	if rt.dealing || now.Before(rt.dealsAt) {
		return
	}
	client, err := a.tradingClient(id.Config)
	if err != nil {
		return
	}
	api, ok := client.(interface {
		ExnessDeals(context.Context, string, time.Time, time.Time) ([]trading.Deal, error)
	})
	if !ok {
		return
	}
	// A deal can take a moment to be told; a request that fails or misses it
	// is made again, ever more rarely.
	rt.dealing = true
	rt.dealsWait = min(max(2*rt.dealsWait, followRetry), 30*time.Minute)
	rt.dealsAt = now.Add(rt.dealsWait)
	from := time.UnixMilli(b.Read)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	a.spawn(func() {
		defer cancel()
		deals, err := api.ExnessDeals(ctx, id.Symbol, from, now)
		a.post(func() {
			rt.dealing = false
			if rt.dealsErr = realError(err); err != nil {
				return
			}
			b.take(deals, now.UnixMilli())
			a.save()
			a.publishUI()
			a.repaintData()
		})
	})
}

// liveRunOf is the auto run of the strategy ind on the chart, one that is on
// before one that is not, nil when there is none.
func (a *application) liveRunOf(ind *indicator) *autoTradeRuntime {
	var out *autoTradeRuntime
	for _, run := range a.allAutoRuns() {
		if run.IndID == ind.ID && run.Symbol == a.symbol && run.Interval == a.interval && (out == nil || run.On && !out.On) {
			out = run
		}
	}
	return out
}

// liveBookOf is what the strategy ind did for real on the chart's market and
// interval, on the account of its run while that is on, else on the one it
// would start on; nil when it never did anything there.
func (a *application) liveBookOf(ind *indicator) *liveBook {
	kind, ok := kindOf(ind.Kind)
	if !ok {
		return nil
	}
	profile := ""
	if run := a.liveRunOf(ind); run != nil && run.On {
		profile = trading.ProfileID(run.Cfg.Account)
	} else if account, err := a.autoStartAccount(); err == nil {
		profile = trading.ProfileID(account)
	}
	var out *liveBook
	for _, b := range a.set.AutoTrade.Books {
		if b.Symbol != a.symbol || b.Interval != a.interval || b.Strategy != kind.name && b.Strategy != lang.T(kind.name) {
			continue
		}
		if profile != "" && b.Profile != profile {
			continue
		}
		if out == nil || b.Since > out.Since {
			out = b
		}
	}
	return out
}

// liveAccount is the account behind the strategy ind's live side as last
// read: that of its run, else the one live trading shows. ok is false while
// there is nothing of it.
func (a *application) liveAccount(ind *indicator) (label string, equity, balance float64, ok bool) {
	rows, cfg := []trading.Balance(nil), trading.Config{}
	if run := a.liveRunOf(ind); run != nil && run.On {
		cfg = run.Cfg.Account
		rows = a.autoAccountStateFor(cfg).Balances
	} else if a.realTrade.On {
		cfg, rows = a.realTrade.Config, a.realTrade.Balances
	}
	if len(rows) == 0 {
		return "", 0, 0, false
	}
	equity, balance = realValue(rows[0].Total), realValue(rows[0].Total)
	if cfg.Exchange == trading.Exness && len(rows) > 1 {
		balance = realValue(rows[1].Total)
	}
	return tradingProfileLabel(cfg), equity, balance, true
}

// liveCacheKey is what liveResult was worked out from.
type liveCacheKey struct {
	ind              int64
	symbol, interval string
	book             *liveBook
	since            int64
	start            float64
	bars             int
	first            int64
	last             market.Bar
	trades, whys     int
	held             float64
}

// liveResult is what the strategy ind did for real, as its report and chart
// show it: nothing yet but the account's money before its first order.
func (a *application) liveResult(ind *indicator) *pine.StrategyResult {
	b := a.liveBookOf(ind)
	if b == nil {
		_, equity, _, _ := a.liveAccount(ind)
		b = &liveBook{Start: equity, Since: math.MaxInt64 - 1, Units: 1}
	}
	bars, _ := a.displayBars()
	key := liveCacheKey{ind: ind.ID, symbol: a.symbol, interval: a.interval, book: b, since: b.Since, start: b.Start, bars: len(bars), trades: len(b.Trades)}
	if b.Profile == "" {
		key.book = nil
	}
	if len(bars) > 0 {
		key.first, key.last = bars[0].T, bars[len(bars)-1]
	}
	for _, h := range b.Held {
		key.held += h.Left*h.Entry + h.SL + float64(h.Time)
	}
	for _, tr := range b.Trades {
		key.whys += len(tr.Why)
	}
	if a.liveCache.res == nil || a.liveCache.key != key {
		iv, _ := market.ParseInterval(a.interval)
		a.liveCache.key, a.liveCache.res = key, b.result(bars, iv.Ms())
	}
	return a.liveCache.res
}
