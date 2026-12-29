package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"candle/exness/exnesstest"
	"candle/market"
	"candle/pine"
	"candle/trading"
)

// followScriptSrc adds to a winning position twice, moves the stop of all of
// it each time, leaves on the opposite cross and turns around at times.
const followScriptSrc = `//@version=6
strategy("Follow", overlay = true, initial_capital = input.float(500, "Capital"), pyramiding = 10, default_qty_type = strategy.fixed, commission_type = strategy.commission.percent, commission_value = 0.005)
risk = input.float(5, "Risk")
fast = ta.sma(close, 5)
slow = ta.sma(close, 20)
rng = ta.sma(high - low, 14)
var float stopAt = na
var float last = na
var int adds = 0
dir = strategy.position_size > 0 ? 1 : strategy.position_size < 0 ? -1 : 0
up = ta.crossover(fast, slow)
dn = ta.crossunder(fast, slow)
leave = dir > 0 and dn or dir < 0 and up
if leave
    strategy.close_all(comment = "Cross")
else if dir != 0
    if adds < 2 and dir * (close - last) > rng
        adds += 1
        last := close
        stopAt := close - dir * 3 * rng
        strategy.entry(dir > 0 ? "L" : "S", dir > 0 ? strategy.long : strategy.short, qty = 2)
    strategy.exit("SL", stop = stopAt)
if (up or dn) and (dir == 0 or leave and hour % 2 == 0)
    s = up ? 1 : -1
    q = math.floor(strategy.equity * risk / 100 / (3 * rng))
    if q > 0
        adds := 0
        last := close
        stopAt := close - s * 3 * rng
        strategy.entry(s > 0 ? "L" : "S", s > 0 ? strategy.long : strategy.short, qty = q)
        strategy.exit("SL", stop = stopAt)
`

type followDeal struct {
	id, side    string
	lots        float64
	entry, exit float64
	sl          float64
	sltp        string
}

// followBroker is an Exness cent account behind the offline Trader API: it
// fills at its price, stops positions out and takes a fee as the script does.
type followBroker struct {
	*exnesstest.Server
	t       *testing.T
	price   float64
	balance float64
	fee     float64
	open    []*followDeal
	closed  []followDeal
	ids     int
	refuse  string // the error the next write ends with
	writes  []string
	rules   map[string]any
	deals   []map[string]any
	now     func() time.Time
	mute    bool // the deals are not told yet
}

const followAccount = "/v1/trading/accounts/123456"

func newFollowBroker(t *testing.T, balance float64) *followBroker {
	b := &followBroker{Server: exnesstest.New(t), t: t, balance: balance, fee: 0.00005,
		rules: map[string]any{"instrument": "XAUUSDc", "contract_size": "1", "volume_min": "0.01", "volume_max": "200", "volume_step": "0.01", "point_digits": 3, "quote_currency": "USD"}}
	b.Routes["GET /v1/configuration/accounts/123456/account"] = exnesstest.JSON(200, map[string]any{"settings": map[string]any{"currency": "USC", "leverage": "1:2000"}})
	b.Routes["GET /v1/configuration/accounts/123456/instruments/XAUUSDc/conditions"] = func(w http.ResponseWriter, r *http.Request) { exnesstest.JSON(200, b.rules)(w, r) }
	b.Routes["GET "+followAccount+"/snapshot"] = b.snapshot
	b.Routes["GET /v1/history/accounts/123456/deals"] = b.history
	b.Routes["GET "+followAccount+"/operations/ok"] = exnesstest.JSON(200, map[string]any{"status": "confirmed"})
	b.Routes["GET "+followAccount+"/operations/no"] = func(w http.ResponseWriter, r *http.Request) {
		exnesstest.JSON(200, map[string]any{"status": "rejected", "error_code": 5005, "error_message": "TRADING_RULE_INVALID_PRICE_LEVELS"})(w, r)
	}
	b.Routes["POST "+followAccount+"/positions"] = func(w http.ResponseWriter, r *http.Request) {
		body := b.body(r)
		what, sl := fmt.Sprintf("open %v %v", body["side"], body["volume"]), 0.0
		if body["stop_loss_price"] == nil {
			what += " without a stop"
		} else {
			sl = b.decimal(body["stop_loss_price"], 3)
		}
		if b.done(w, what) {
			b.add(body["side"].(string), b.decimal(body["volume"], 2), sl)
		}
	}
	return b
}

func (b *followBroker) body(r *http.Request) map[string]any {
	var v map[string]any
	if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
		b.t.Error(err)
	}
	return v
}

// decimal refuses a number with more digits than Exness takes.
func (b *followBroker) decimal(v any, digits int) float64 {
	s, _ := v.(string)
	f, err := strconv.ParseFloat(s, 64)
	if i := strings.IndexByte(s, '.'); err != nil || f <= 0 || i >= 0 && len(s)-i-1 > digits {
		b.t.Errorf("Exness refuses the number %v", v)
	}
	return f
}

func (b *followBroker) done(w http.ResponseWriter, what string) bool {
	op := "ok"
	if b.refuse != "" {
		op, b.refuse, what = "no", "", "refused "+what
	}
	b.writes = append(b.writes, what)
	exnesstest.JSON(202, map[string]any{"operation_id": op, "status": "accepted"})(w, nil)
	return op == "ok"
}

func (b *followBroker) add(side string, lots, sl float64) *followDeal {
	b.ids++
	d := &followDeal{id: fmt.Sprint(b.ids), side: side, lots: lots, entry: b.price, sl: sl, sltp: fmt.Sprint(1000 + b.ids)}
	b.balance -= b.fee * b.price * lots * 100
	b.deal("open", *d, b.price, 0)
	b.open = append(b.open, d)
	b.Routes["DELETE "+followAccount+"/positions/"+d.id] = func(w http.ResponseWriter, r *http.Request) {
		if v := r.URL.Query().Get("volume"); v != "" {
			if b.done(w, "part "+d.id+" "+v) {
				part := *d
				part.lots = b.decimal(v, 2)
				d.lots -= part.lots
				b.settle(part, b.price)
			}
			return
		}
		if b.done(w, "close "+d.id) {
			b.drop(d, b.price)
		}
	}
	b.Routes["PATCH "+followAccount+"/orders/"+d.sltp] = func(w http.ResponseWriter, r *http.Request) {
		body := b.body(r)
		if b.done(w, fmt.Sprintf("stop %s %v", d.id, body["stop_loss_price"])) {
			d.sl = b.decimal(body["stop_loss_price"], 3)
		}
	}
	return d
}

func (b *followBroker) settle(d followDeal, price float64) {
	d.exit = price
	b.balance += d.pnl(price) - b.fee*price*d.lots*100
	b.deal("close", d, price, d.pnl(price))
	b.closed = append(b.closed, d)
}

func (b *followBroker) deal(kind string, d followDeal, price, profit float64) {
	text := func(v float64) string { return strconv.FormatFloat(v, 'f', 8, 64) }
	b.deals = append(b.deals, map[string]any{"event_time": b.now().UTC().Format(time.RFC3339), "deal": map[string]any{
		"deal_id": fmt.Sprint(5000 + len(b.deals)), "position_id": d.id, "type": kind, "instrument": "XAUUSDc", "volume": text(d.lots), "price": text(price),
		"commission": text(-b.fee * price * d.lots * 100), "profit": map[string]any{"amount": text(profit), "currency": "USC"}, "create_time": b.now().UTC().Format(time.RFC3339)}})
}

// history answers with two deals a page, and refuses a range over a week.
func (b *followBroker) history(w http.ResponseWriter, r *http.Request) {
	q, at := r.URL.Query(), 0
	from, _ := time.Parse(time.RFC3339, q.Get("from"))
	to, err := time.Parse(time.RFC3339, q.Get("to"))
	if err != nil {
		to = b.now().Add(time.Second)
	}
	if c := q.Get("cursor"); c != "" {
		if len(q) != 2 {
			b.t.Errorf("a cursor goes with a limit only: %v", q)
		}
		var x, y int64
		fmt.Sscanf(c, "%d-%d-%d", &at, &x, &y)
		from, to = time.Unix(x, 0), time.Unix(y, 0)
	} else if to.Sub(from) > 7*24*time.Hour+time.Second || !from.Before(b.now()) || q.Get("instrument") != "XAUUSDc" {
		b.t.Errorf("Exness refuses the range %v", q)
	}
	items := []map[string]any{}
	for _, d := range b.deals {
		if t, _ := time.Parse(time.RFC3339, d["event_time"].(string)); !b.mute && !t.Before(from) && t.Before(to) {
			items = append(items, d)
		}
	}
	page := map[string]any{"items": items[min(at, len(items)):min(at+2, len(items))], "has_more": at+2 < len(items)}
	if at+2 < len(items) {
		page["next_cursor"] = fmt.Sprintf("%d-%d-%d", at+2, from.Unix(), to.Unix())
	}
	exnesstest.JSON(200, page)(w, r)
}

func (b *followBroker) drop(d *followDeal, price float64) {
	b.open = slices.DeleteFunc(b.open, func(o *followDeal) bool { return o == d })
	b.settle(*d, price)
}

func (d *followDeal) pnl(price float64) float64 {
	if d.side == "sell" {
		return (d.entry - price) * d.lots * 100
	}
	return (price - d.entry) * d.lots * 100
}

// move takes the price to p and stops out what it passes.
func (b *followBroker) move(p float64) {
	b.price = p
	for _, d := range slices.Clone(b.open) {
		if d.sl > 0 && (d.side == "buy" && p <= d.sl || d.side == "sell" && p >= d.sl) {
			b.drop(d, d.sl)
		}
	}
}

func (b *followBroker) snapshot(w http.ResponseWriter, _ *http.Request) {
	text := func(v float64, digits int) string { return strconv.FormatFloat(v, 'f', digits, 64) }
	equity := b.balance
	positions, orders := []map[string]any{}, []map[string]any{}
	for _, d := range b.open {
		equity += d.pnl(b.price)
		positions = append(positions, map[string]any{"position_id": d.id, "direction": d.side, "instrument": "XAUUSDc", "volume": text(d.lots, 2), "open_price": text(d.entry, 3), "state": "open"})
		if d.sl > 0 {
			orders = append(orders, map[string]any{"order_id": d.sltp, "position_id": d.id, "order_type": "sltp", "state": "placed", "stop_loss_price": text(d.sl, 3)})
		}
	}
	exnesstest.JSON(200, map[string]any{"positions": positions, "orders": orders,
		"account_state": map[string]any{"balance": text(b.balance, 8), "equity": text(equity, 8), "used_margin": "0"}})(w, nil)
}

type followFeed struct {
	market.Feed
	bars func() []market.Bar
}

func (f followFeed) Klines(_ context.Context, _, _ string, end int64, limit int) ([]market.Bar, error) {
	bars := slices.Clone(f.bars())
	if end > 0 {
		bars = slices.DeleteFunc(bars, func(b market.Bar) bool { return b.T > end })
	}
	return bars[max(0, len(bars)-limit):], nil
}

func (f followFeed) Stream(ctx context.Context, _, _ string, _ func(market.Bar, bool, int64)) error {
	<-ctx.Done()
	return ctx.Err()
}

// followRig drives an armed run over bars, one by one, as they form.
type followRig struct {
	t      *testing.T
	a      *application
	b      *followBroker
	run    *autoTradeRuntime
	script *pine.Script
	bars   []market.Bar
	now    time.Time
	polled func() // after each poll
}

func followBars(n int) []market.Bar {
	r := rand.New(rand.NewPCG(3, 4))
	const ms = 4 * 3_600_000
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	price, drift := 4000.0, 0.0
	bars := make([]market.Bar, n)
	round := func(v float64) float64 { return math.Round(v*1000) / 1000 }
	for i := range bars {
		if i%15 == 0 {
			drift = (r.Float64() - 0.5) * 16
		}
		o := price
		c := round(o + drift + (r.Float64()-0.5)*24)
		bars[i] = market.Bar{T: start + int64(i)*ms, O: o, C: c, H: round(max(o, c) + r.Float64()*8), L: round(min(o, c) - r.Float64()*8), V: 1}
		price = c
	}
	return bars
}

func newFollowRig(t *testing.T, src string, bars []market.Bar, balance float64) *followRig {
	t.Helper()
	sc, err := pine.Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	kinds := indKinds
	others := slices.DeleteFunc(slices.Clone(indKinds), func(k indKind) bool { return k.key == "follow" })
	indKinds = append(others, scriptKind("follow", sc, "", ""))
	t.Cleanup(func() { indKinds = kinds })
	b := newFollowBroker(t, balance)
	a := testApp()
	a.file = t.TempDir() + "/settings.json"
	a.bin.HTTP = b.Client()
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	a.symbol, a.interval = "EXNESS:XAUUSDc", "4h"
	a.loading, a.atStart, a.stream = false, true, live
	a.secFeeds = map[string]*securityFeed{"EXNESS:EURUSD 1d": {loading: true, stop: func() {}}}
	r := &followRig{t: t, a: a, b: b, script: sc, bars: bars}
	b.now = func() time.Time { return r.now }
	r.show(followWarmup+1, bars[followWarmup+1].O)
	a.addIndicator(kindOfMust(t, "follow"))
	a.compareFeed = func(string) market.Feed { return followFeed{bars: func() []market.Bar { return a.bars }} }
	creds := b.Creds()
	a.trading.Profiles = []trading.Config{{ID: "ex", Default: true, Exchange: trading.Exness, Market: trading.Perpetual,
		Gateway: creds.Gateway, AccountID: creds.AccountID, APIKey: creds.APIKey, Secret: creds.Secret}}
	a.realTrade.On = true
	a.realTrade.schedule = func(context.Context, func()) {}
	a.set.AutoTrade.IndID = a.indicators[0].ID
	r.arm()
	return r
}

func (r *followRig) arm() {
	r.t.Helper()
	r.a.armAutoTrade()
	r.run = r.a.autoState()
	if !r.run.On || r.run.Cfg.SizeMode != "strategy" {
		r.t.Fatalf("not armed: %q, sizing by %q", r.run.Error, r.run.Cfg.SizeMode)
	}
	r.run.follow = newFollowRuntime()
	r.run.follow.now = func() time.Time { return r.now }
}

// show has bar k forming on the chart, at price so far.
func (r *followRig) show(k int, price float64) {
	b := r.bars[k]
	b.H, b.L, b.C = b.O, b.O, price
	r.a.bars = append(slices.Clone(r.bars[:k]), b)
	r.now = time.UnixMilli(b.T).Add(time.Second)
	r.a.clock = 0
}

func (r *followRig) poll(times int, watched bool) {
	r.t.Helper()
	id, err := r.a.autoIdentityFor(r.run)
	if err != nil {
		r.t.Fatal(err)
	}
	for range times {
		r.a.autoAccountStateFor(id.Config).Updated = time.Time{}
		r.a.refreshAutoAccounts()
		r.a.pollFollow(r.run, id, watched)
		if r.polled != nil {
			r.polled()
		}
		r.now = r.now.Add(2 * time.Second)
	}
}

// play forms bar k: its open, then the rest of it, then the time after its
// entries may be sent.
func (r *followRig) play(k int) {
	r.t.Helper()
	bar := r.bars[k]
	r.b.move(bar.O)
	r.show(k, bar.O)
	r.poll(12, true)
	first, second := bar.L, bar.H
	if bar.H-bar.O < bar.O-bar.L {
		first, second = second, first
	}
	for _, p := range []float64{first, second, bar.C} {
		r.b.move(p)
	}
	r.a.bars[k] = bar
	r.now = time.UnixMilli(bar.T).Add(time.Hour)
	r.poll(4, true)
}

// want is the strategy's own backtest from bar from with capital.
func (r *followRig) want(from int, capital float64) *pine.StrategyResult {
	r.t.Helper()
	env := r.a.runPineEnv(r.run, r.bars)
	env.TradeFrom, env.Capital = from, capital
	m := r.script.Run(nil, r.bars, r.a.indicators[0].Params, 0, env)
	if m.Err != nil {
		r.t.Fatal(m.Err)
	}
	return m.Strategy
}

func sameDeals(t *testing.T, got []followDeal, want []pine.StrategyTrade) {
	t.Helper()
	line := func(side string, lots, entry, exit float64) string {
		return fmt.Sprintf("%s %.2f %.3f %.3f", side, lots, entry, exit)
	}
	var g, w []string
	for _, d := range got {
		g = append(g, line(d.side, d.lots, d.entry, d.exit))
	}
	for _, tr := range want {
		w = append(w, line(map[int]string{1: "buy", -1: "sell"}[tr.Side], tr.Qty/100, tr.Entry, tr.Exit))
	}
	for i := range max(len(g), len(w)) {
		if i >= len(g) || i >= len(w) || g[i] != w[i] {
			t.Fatalf("trade %d differs, the account did\n%s\nthe backtest\n%s", i, strings.Join(g[max(0, i-3):min(len(g), i+3)], "\n"), strings.Join(w[max(0, i-3):min(len(w), i+3)], "\n"))
		}
	}
}

// Over hundreds of bars the account does what the backtest of the same
// capital did: the same entries and adds in the same lots at the same
// opens, the stop of every position moved with each add, all of them closed
// together, and turned around where the strategy does.
func TestFollowTradesTheBacktest(t *testing.T) {
	bars := followBars(480)
	r := newFollowRig(t, followScriptSrc, bars, 1000)
	for k := followWarmup + 1; k < len(bars); k++ {
		r.play(k)
		if r.run.Error != "" {
			t.Fatalf("bar %d: %s", k, r.run.Error)
		}
	}
	want := r.want(followWarmup+1, 1000)
	sides, stops, chains := map[int]int{}, 0, map[int]int{}
	for _, tr := range want.Trades {
		sides[tr.Side]++
		chains[tr.ExitBar]++
		if tr.ExitID == "SL" {
			stops++
		}
	}
	if len(want.Trades) < 20 || sides[1] == 0 || sides[-1] == 0 || stops == 0 || stops == len(want.Trades) || len(chains) == len(want.Trades) {
		t.Fatalf("the backtest is no test: %d trades, sides %v, %d stopped, %d exits", len(want.Trades), sides, stops, len(chains))
	}
	sameDeals(t, r.b.closed, want.Trades)
	if len(r.b.open) != len(want.Open) {
		t.Fatalf("%d positions left open, want %d", len(r.b.open), len(want.Open))
	}
	if equity := r.b.balance; len(r.b.open) == 0 && math.Abs(equity-want.Cash) > 0.01 {
		t.Fatalf("balance %.2f, the backtest has %.2f", equity, want.Cash)
	}
}

// A script that sizes from the capital typed in, not to compound, does so on
// the account too, whatever that has.
func TestFollowSizesFromTheTypedCapital(t *testing.T) {
	src := strings.NewReplacer(`strategy("Follow", overlay = true, initial_capital = input.float(500, "Capital")`, "typed = input.float(3000, \"Capital\")\nstrategy(\"Follow\", overlay = true, initial_capital = typed",
		"math.floor(strategy.equity *", "math.floor(math.min(typed, strategy.equity) *").Replace(followScriptSrc)
	bars := followBars(480)
	lots := func(capital float64) (out []string) {
		r := newFollowRig(t, src, bars, capital)
		for k := followWarmup + 1; k < len(bars); k++ {
			if r.play(k); r.run.Error != "" {
				t.Fatalf("bar %d: %s", k, r.run.Error)
			}
		}
		want := r.want(followWarmup+1, capital)
		sameDeals(t, r.b.closed, want.Trades)
		for _, d := range r.b.closed {
			out = append(out, fmt.Sprintf("%s %.2f %.3f", d.side, d.lots, d.entry))
		}
		return out
	}
	small, large := lots(5000), lots(50000)
	if len(small) < 10 || !slices.Equal(small, large) {
		t.Fatalf("5,000 traded\n%v\n50,000\n%v", small, large)
	}
}

// followPlanSrc trades by the bar: in on 3, more on 5 with the stop moved,
// out on 9, short on 12, turned around on 15. Orders fill on the next bar.
const followPlanSrc = `//@version=6
strategy("Plan", overlay = true, initial_capital = 500, pyramiding = 10, default_qty_type = strategy.fixed)
n = bar_index - 201
var float stopAt = na
if n == 3
    stopAt := 3000
    strategy.entry("L", strategy.long, qty = math.floor(strategy.equity / 100))
if n == 5 and strategy.position_size > 0
    stopAt := 3100.12345
    strategy.entry("L", strategy.long, qty = 6)
if n == 9
    strategy.close_all(comment = "Out")
if n == 12 or n == 15
    strategy.close_all()
    stopAt := n == 12 ? 5000 : 3000
    strategy.entry(n == 12 ? "S" : "L", n == 12 ? strategy.short : strategy.long, qty = 4)
if n < 9 or n >= 12
    strategy.exit("SL", stop = stopAt)
`

func planRig(t *testing.T, balance float64) *followRig {
	return newFollowRig(t, followPlanSrc, followBars(230), balance)
}

// plan plays the bars from first to last, counted as followPlanSrc does.
func (r *followRig) plan(first, last int) {
	r.t.Helper()
	for n := first; n <= last; n++ {
		r.play(followWarmup + 1 + n)
	}
}

func (r *followRig) wrote(want ...string) {
	r.t.Helper()
	if !slices.Equal(r.b.writes, want) {
		r.t.Fatalf("requests\n%s\nwant\n%s\nerror %q", strings.Join(r.b.writes, "\n"), strings.Join(want, "\n"), r.run.Error)
	}
	r.b.writes = nil
}

// The lots are the strategy's worked out from what the account has when a
// trade begins, the stop is cut to the digits the instrument takes, and the
// order log has a row for each entry and each position closed.
func TestFollowOrders(t *testing.T) {
	r := planRig(t, 1000)
	r.plan(0, 4)
	r.wrote("open buy 0.10")
	r.plan(5, 6)
	r.wrote("open buy 0.06", "stop 1 3100.123")
	r.plan(7, 10)
	r.wrote("close 1", "close 2")
	r.b.balance = 3000 // a deposit
	r.plan(11, 13)
	r.wrote("open sell 0.04")
	r.plan(14, 16)
	r.wrote("close 3", "open buy 0.04")
	if f := r.a.set.AutoTrade.Follow["ex|XAUUSDc"]; f == nil || f.Capital != r.b.balance+r.b.fee*r.b.open[0].entry*4 && math.Abs(f.Capital-3000) > 200 {
		t.Fatalf("sized from %+v, the account has %.2f", f, r.b.balance)
	}
	if r.run.Orders != 7 || r.run.Entries != 4 || !strings.Contains(r.run.LastMessage, "0.04") {
		t.Fatalf("%d requests, %d entries, %q", r.run.Orders, r.run.Entries, r.run.LastMessage)
	}
	rows := 0
	for _, o := range r.a.autoOrders {
		if o.Status != "" || o.Amount <= 0 {
			t.Fatalf("log row %+v", o)
		}
		rows++
	}
	if rows != 7 {
		t.Fatalf("%d rows in the order log, want 7", rows)
	}
}

// What the exchange refuses is asked again, and nothing is left behind.
func TestFollowRefused(t *testing.T) {
	r := planRig(t, 1000)
	r.plan(0, 3)
	r.b.refuse = "once"
	r.plan(4, 4)
	r.wrote("refused open buy 0.10", "open buy 0.10")
	r.plan(5, 5)
	r.b.refuse = "once"
	r.plan(6, 6)
	r.wrote("refused open buy 0.06", "open buy 0.06", "stop 1 3100.123")
	r.plan(7, 9)
	r.b.refuse = "once"
	r.plan(10, 10)
	r.wrote("refused close 1", "close 2", "close 1")
	if len(r.b.open) != 0 {
		t.Fatalf("still open %+v", r.b.open)
	}
}

// An entry whose answer was lost is looked for among the positions: it is
// not sent twice, and the run manages it.
func TestFollowLostAnswer(t *testing.T) {
	r := planRig(t, 1000)
	r.plan(0, 3)
	open := r.b.Routes["POST "+followAccount+"/positions"]
	r.b.Routes["POST "+followAccount+"/positions"] = func(w http.ResponseWriter, _ *http.Request) {
		r.b.writes = append(r.b.writes, "lost")
		r.b.add("buy", 0.10, 3000)
		panic(http.ErrAbortHandler)
	}
	r.plan(4, 4)
	r.wrote("lost")
	r.b.Routes["POST "+followAccount+"/positions"] = open
	r.plan(5, 10)
	r.wrote("open buy 0.06", "stop 1 3100.123", "close 1", "close 2")

	// One that never arrived is not sent again either: it may still come.
	r = planRig(t, 1000)
	r.plan(0, 3)
	r.b.Routes["POST "+followAccount+"/positions"] = func(http.ResponseWriter, *http.Request) {
		r.b.writes = append(r.b.writes, "lost")
		panic(http.ErrAbortHandler)
	}
	r.plan(4, 8)
	r.wrote("lost")
}

// The app closed while a trade was open goes on with it when the run is
// armed again: an add it slept through is left out, the stop moves and the
// exit comes. A position opened by hand is not the run's.
func TestFollowRestart(t *testing.T) {
	r := planRig(t, 1050)
	r.b.price = r.bars[followWarmup+1].O
	r.b.add("buy", 0.01, 0)
	hand := r.b.open[0]
	r.plan(0, 4)
	r.wrote("open buy 0.10")

	data, err := json.Marshal(r.a.set.AutoTrade)
	if err != nil {
		t.Fatal(err)
	}
	ind := r.a.set.AutoTrade.IndID
	r.a.set.AutoTrade = autoTradeSettings{}
	if err := json.Unmarshal(data, &r.a.set.AutoTrade); err != nil {
		t.Fatal(err)
	}
	r.a.set.AutoTrade.IndID = ind
	r.a.autoTrade = autoTradeRuntime{}
	for n := 5; n <= 6; n++ {
		r.b.move(r.bars[followWarmup+1+n].O)
	}
	r.show(followWarmup+1+6, r.b.price)
	r.arm()
	r.now = r.now.Add(time.Hour)
	r.poll(6, false)
	r.wrote("stop 2 3100.123")
	r.plan(7, 10)
	r.wrote("close 2")
	r.plan(11, 13)
	r.wrote("open sell 0.04")
	if len(r.b.open) != 2 || r.b.open[0] != hand || hand.sl != 0 {
		t.Fatalf("the position opened by hand was touched: %+v", r.b.open)
	}
}

// A run armed in the middle of the strategy's trade waits for the next one.
func TestFollowArmedLate(t *testing.T) {
	r := planRig(t, 1000)
	r.plan(4, 8)
	r.wrote()
	r.plan(9, 13)
	r.wrote("open sell 0.04")
}

// A stop hit on the account ends the trade: no add on its own after it.
func TestFollowStoppedOut(t *testing.T) {
	r := planRig(t, 1000)
	r.plan(0, 4)
	r.b.drop(r.b.open[0], 3990)
	r.plan(5, 8)
	r.wrote("open buy 0.10")
	r.plan(9, 13)
	r.wrote("open sell 0.04")
}

// An account too small for the smallest lot opens nothing and says so.
func TestFollowTooSmall(t *testing.T) {
	r := planRig(t, 1000)
	r.b.rules["volume_min"], r.run.follow.rules = "0.2", nil
	r.plan(0, 4)
	r.wrote()
	if !strings.Contains(r.run.Error, "0.20") || len(r.a.autoOrders) != 1 || r.a.autoOrders[0].Status != r.run.Error {
		t.Fatalf("error %q, log %+v", r.run.Error, r.a.autoOrders)
	}
}

// Without knowing what a lot is worth nothing is sent, nor while the bars
// the script asks for are loading.
func TestFollowHoldsBack(t *testing.T) {
	r := planRig(t, 1000)
	r.b.rules["contract_size"], r.run.follow.rules = "100", nil // a lot a hundred times the cent account's
	r.plan(0, 4)
	r.wrote()
	if !strings.Contains(r.run.Error, "USC") {
		t.Fatalf("error %q", r.run.Error)
	}

	r = newFollowRig(t, followPlanSrc+"x = request.security(\"EXNESS:EURUSD\", \"D\", close)\nplot(x)\n", followBars(230), 1000)
	r.plan(0, 4)
	r.wrote()
	if r.run.Wait == "" || !r.run.follow.vm.Waiting() {
		t.Fatalf("waiting for %q", r.run.Wait)
	}
}

// The chart's own version of a closed bar gives way to the server's.
func TestFollowConfirmsBars(t *testing.T) {
	r := newFollowRig(t, `//@version=6
strategy("Close", overlay = true, default_qty_type = strategy.fixed)
if close == 1234
    strategy.entry("L", strategy.long, qty = 5)
`, followBars(230), 1000)
	r.a.compareFeed = func(string) market.Feed {
		return followFeed{bars: func() []market.Bar {
			bars := slices.Clone(r.a.bars)
			if len(bars) == followWarmup+1+4 {
				bars[len(bars)-2].C = 1234 // the tick that closed bar 2 was missed
			}
			return bars
		}}
	}
	r.plan(0, 3)
	r.wrote("open buy 0.05 without a stop")
}

// On an Exness account the dialog offers the strategy's own size, and with
// it no direction or stops to type in; fixed lots bring those back.
func TestFollowDialog(t *testing.T) {
	r := planRig(t, 1000)
	r.plan(0, 6)
	a := r.a
	a.autoState().Dialog = true
	tt := newTester(a, true)
	tt.Resize(1320, 1000)
	tt.Frame()
	shot(t, tt, "live-theo-bot")
	for _, want := range []string{"按策略", "固定手数"} {
		if !tt.HasText(want) {
			t.Fatalf("no %q in the dialog", want)
		}
	}
	if tt.HasText("跟随空头信号") || tt.HasText("止损价") {
		t.Fatal("the strategy's own size leaves direction and stops to type in")
	}
	click(t, tt, "固定手数")
	tt.Frame()
	if a.set.AutoTrade.SizeMode != "fixed" || !tt.HasText("跟随空头信号") || !tt.HasText("止损价") || !tt.HasText("数量") {
		t.Fatalf("fixed lots: mode %q", a.set.AutoTrade.SizeMode)
	}
	click(t, tt, "按策略")
	click(t, tt, "运行管理")
	shot(t, tt, "live-quan-ly")
	if !tt.HasText(r.run.LastMessage+" · Exness ex · 2 笔") || !strings.Contains(r.run.LastMessage, "3100.123") {
		t.Fatalf("the manager does not show %q", r.run.LastMessage)
	}
}

// The live side is what the exchange did and nothing of the backtest: empty
// with the account's money when the strategy is turned on, then each trade at
// the price and with the profit of its deals.
func TestFollowBook(t *testing.T) {
	r := planRig(t, 1002)
	a, ind := r.a, &r.a.indicators[0]
	r.plan(0, 2)
	if !a.liveShown(ind) {
		t.Fatal("a running strategy does not show its live side")
	}
	res := a.liveResult(ind)
	if res.TotalTrades != 0 || res.PosSide != 0 || res.InitialCapital != 1002 || res.NetProfit != 0 || len(res.Signals) != 0 {
		t.Fatalf("before the first order: %+v", res)
	}
	r.plan(3, 6)
	res = a.liveResult(ind)
	if len(res.Open) != 2 || res.TotalTrades != 0 || res.Open[0].Qty != 10 || res.Open[1].Qty != 6 || res.Open[0].SL != 3100.123 || res.Open[0].ID != "L" {
		t.Fatalf("with two entries: %+v", res.Open)
	}
	last := a.bars[len(a.bars)-1].C
	if want := r.b.balance + r.b.open[0].pnl(last) + r.b.open[1].pnl(last); math.Abs(res.Equity-want) > 1e-6 {
		t.Fatalf("equity %.4f, want %.4f", res.Equity, want)
	}

	// The account closes them, but tells of it only later.
	r.b.mute = true
	r.plan(7, 10)
	if res = a.liveResult(ind); res.TotalTrades != 0 || len(res.Open) != 0 {
		t.Fatalf("closed, untold: %d trades, %d open", res.TotalTrades, len(res.Open))
	}
	r.b.mute = false
	r.plan(11, 16)
	res = a.liveResult(ind)
	if len(res.Trades) != 3 || len(res.Open) != 1 || res.PosSide != 1 {
		t.Fatalf("%d trades, %d open", len(res.Trades), len(res.Open))
	}
	sum := 0.0
	for i, tr := range res.Trades {
		d := r.b.closed[i]
		want := d.pnl(d.exit) - r.b.fee*(d.entry+d.exit)*d.lots*100
		if math.Abs(tr.PnL-want) > 1e-6 || math.Abs(tr.Entry-d.entry) > 1e-6 || math.Abs(tr.Exit-d.exit) > 1e-6 || math.Abs(tr.Qty-d.lots*100) > 1e-6 || tr.ExitID == "" {
			t.Fatalf("trade %d is %+v, the account did %+v for %.4f", i, tr, d, want)
		}
		if bars := a.bars; bars[tr.EntryBar].T > tr.EntryTime || bars[tr.ExitBar].T > tr.ExitTime || tr.ExitBar <= tr.EntryBar {
			t.Fatalf("trade %d on bars %d to %d", i, tr.EntryBar, tr.ExitBar)
		}
		sum += tr.PnL
	}
	if math.Abs(res.Cash-1002-sum) > 1e-6 || res.WinningTrades+res.LosingTrades != 3 {
		t.Fatalf("cash %.4f after %.4f", res.Cash, sum)
	}
	if n := len(strategyTradeGroups(res.Trades, true)); n != 2 {
		t.Fatalf("%d groups, want the two entries closed together as one", n)
	}

	// It is on the disk for the next start, where the strategy is off.
	var set settings
	raw, err := json.Marshal(a.set)
	if err == nil {
		err = json.Unmarshal(raw, &set)
	}
	if err != nil || len(set.AutoTrade.Books) != 1 || len(set.AutoTrade.Books[0].Trades) != 3 {
		t.Fatalf("saved %+v, %v", set.AutoTrade.Books, err)
	}
	a.stopRun(r.run)
	if a.liveShown(ind) || a.strategyShown(ind, a.seriesFor(ind).vm.Strategy) == res {
		t.Fatal("a stopped strategy does not go back to its backtest")
	}
	a.showSide(ind.ID, sideLive)
	if got := a.strategyShown(ind, nil); len(got.Trades) != 3 {
		t.Fatalf("its live side has %d trades", len(got.Trades))
	}
}

// Positions a stop takes and one closed in part are told by their deals too,
// also those of weeks with the program closed.
func TestFollowBookAfterWeeks(t *testing.T) {
	r := planRig(t, 1000)
	r.plan(0, 6)
	r.b.price = 3100.123
	r.now = r.now.Add(24 * 24 * time.Hour)
	for len(r.b.open) > 0 {
		r.b.drop(r.b.open[0], 3100.123)
	}
	r.poll(3, false)
	book := r.a.liveBookOf(&r.a.indicators[0])
	if len(book.Trades) != 2 || len(book.Held) != 0 {
		t.Fatalf("%d trades, still holding %+v", len(book.Trades), book.Held)
	}
	if out := time.UnixMilli(book.Trades[0].Out); r.now.Sub(out) > time.Minute || book.Trades[0].Exit != 3100.123 {
		t.Fatalf("closed %s at %g", out, book.Trades[0].Exit)
	}
}

// While the strategy trades, the buttons that would order by hand are gone,
// and the chart, the report and the column on the right tell live from
// backtest.
func TestFollowLiveView(t *testing.T) {
	r := planRig(t, 1002)
	r.plan(0, 6)
	a := r.a
	ind := &a.indicators[0]
	tt := newTester(a, true)
	tt.Resize(1500, 1000)
	tt.Frame()
	for _, gone := range []string{"买入", "卖出", "平仓"} {
		if tt.HasText(gone) {
			t.Fatalf("%q is still on the chart", gone)
		}
	}
	if tt.HasText("-100.0%") || tt.HasText("+$0.00") {
		t.Fatal("a position's result is not worked out from the price")
	}
	if !tt.HasText("实盘 -13.8% (0笔)") || tt.HasText("Plan 策略回测") {
		t.Fatal("the legend does not name the side shown")
	}
	shot(t, tt, "live-chart")
	click(t, tt, "Plan 实盘")
	tt.Frame()
	for _, want := range []string{"正在实盘运行", "停止实盘", "持仓中的订单", "还没有真实平仓的订单"} {
		if !tt.HasText(want) {
			t.Fatalf("no %q in the live report", want)
		}
	}
	if tt.HasText("回测区间") || tt.HasText("导出 Excel") {
		t.Fatal("the live report has parts of the backtest")
	}
	shot(t, tt, "live-bao-cao")
	click(t, tt, "回测")
	tt.Frame()
	if a.liveShown(ind) || !tt.HasText("回测区间") {
		t.Fatal("the switch does not show the backtest")
	}
	if !tt.HasText("Plan 策略回测") || tt.HasText("Plan 实盘") {
		t.Fatal("the legend still names the live side")
	}
	shot(t, tt, "live-bao-cao-backtest")
	click(t, tt, "实盘")
	click(t, tt, "放到右侧栏")
	tt.Frame()
	if a.stratOpen || !tt.HasText("正在实盘运行") || !tt.HasText("完整报告") {
		t.Fatal("no strategy in the column on the right")
	}
	r.plan(7, 16)
	a.publishUI()
	tt.Frame()
	shot(t, tt, "live-cot-phai")
	a.toggleRealTrading()
	if !a.realTrade.On {
		t.Fatal("the live trading button stops the bar a strategy trades through")
	}
	click(t, tt, "自选")
	tt.Frame()
	if tt.HasText("正在实盘运行") || !tt.HasText("策略机器人") {
		t.Fatal("the watchlist does not come back")
	}
	click(t, tt, "策略机器人")
	click(t, tt, "停止实盘")
	tt.Frame()
	if r.run.On || !tt.HasText("买入") || !tt.HasText("应用到实盘") {
		t.Fatal("stopping does not bring the bar back")
	}
	shot(t, tt, "live-da-dung")
}

// The marks a strategy's script draws at its simulated trades leave the chart
// with the backtest, and its averages stay.
func TestFollowLiveHidesSimulatedMarks(t *testing.T) {
	r := newFollowRig(t, followPlanSrc+`
plot(close - 10, "Average", color = #00FF01, linewidth = 3)
plot(close + 10, "Stop", color = #FF00FE, style = plot.style_linebr, linewidth = 3)
plotshape(bar_index % 5 == 0, "Signal", shape.square, location.abovebar, color = #01FFFF, size = size.small)
`, followBars(230), 1002)
	a, id := r.a, r.a.indicators[0].ID
	tt := newTester(a, true)
	count := func(side string) (n [3]int) {
		a.showSide(id, side)
		tt.Frame()
		img := tt.Image()
		for i := 0; i+3 < len(img.Pix); i += 4 {
			switch [3]uint8(img.Pix[i : i+3]) {
			case [3]uint8{0, 0xff, 1}:
				n[0]++
			case [3]uint8{0xff, 0, 0xfe}:
				n[1]++
			case [3]uint8{1, 0xff, 0xff}:
				n[2]++
			}
		}
		return n
	}
	if n := count(sideBacktest); n[0] == 0 || n[1] == 0 || n[2] == 0 {
		t.Fatalf("average, stop and signal pixels in the backtest: %v", n)
	}
	if n := count(sideLive); n[0] == 0 || n[1] != 0 || n[2] != 0 {
		t.Fatalf("average, stop and signal pixels live: %v", n)
	}
}

// With another account made the default while it runs, a strategy goes on by
// the bars of the account it trades on, whatever the chart shows by then.
func TestFollowOwnAccountsBars(t *testing.T) {
	r := planRig(t, 1000)
	a := r.a
	r.plan(0, 4)
	asked := 0
	r.b.Routes["GET /v1/market-data/accounts/123456/candles"] = func(w http.ResponseWriter, q *http.Request) {
		asked++
		if got := q.URL.Query().Get("instrument"); got != "XAUUSDc" {
			t.Errorf("asked for %s", got)
		}
		n, _ := strconv.Atoi(q.URL.Query().Get("count"))
		var out []map[string]any
		for _, b := range a.bars[max(0, len(a.bars)+n):] {
			out = append(out, map[string]any{"time": time.UnixMilli(b.T).UTC().Format(time.RFC3339), "open": b.O, "high": b.H, "low": b.L, "close": b.C, "volume": b.V})
		}
		exnesstest.JSON(200, map[string]any{"candles": out})(w, q)
	}
	other := a.trading.Profiles[0]
	other.ID, other.AccountID = "other", "999"
	a.trading.Profiles[0].Default = false
	a.trading.Profiles = append(a.trading.Profiles, other)
	a.compareFeed = func(string) market.Feed { t.Error("read the chart's account"); return followFeed{} }
	a.stream, a.loading = reconnecting, true // the chart has none of the other account's yet
	r.plan(5, 16)
	if asked == 0 || r.run.Error != "" {
		t.Fatalf("asked %d times: %q", asked, r.run.Error)
	}
	if len(r.b.closed) != 3 || len(r.b.open) != 1 {
		t.Fatalf("%d closed, %d open", len(r.b.closed), len(r.b.open))
	}
	bar := func(n int) float64 { return r.bars[followWarmup+1+n].O }
	for i, want := range [][2]float64{{bar(4), bar(10)}, {bar(6), bar(10)}, {bar(13), bar(16)}} {
		if d := r.b.closed[i]; d.entry != want[0] || d.exit != want[1] {
			t.Fatalf("trade %d from %g to %g, want %v", i, d.entry, d.exit, want)
		}
	}

	// Its account out of reach, it waits, and sends nothing for a bar whose
	// opening it did not see.
	r.b.Routes["GET /v1/market-data/accounts/123456/candles"] = exnesstest.JSON(500, map[string]any{})
	r.poll(12, true)
	if r.run.Wait == "" || r.run.follow.barT != 0 {
		t.Fatalf("goes on with old bars: %q, %q", r.run.Wait, r.run.Error)
	}
}

// On an Exness account the live bar's Buy and Sell send lots: the smallest
// until another size is picked, also where a share of the funds was saved.
func TestExnessBarOrdersInLots(t *testing.T) {
	r := newFollowRig(t, followPlanSrc, followBars(followWarmup+20), 1000)
	a, s := r.a, &r.a.realTrade
	a.stopRun(a.autoState())
	a.set.DrawTools = false
	a.realTrade.identity = realIdentity{}
	id, err := a.realIdentity()
	if err != nil {
		t.Fatal(err)
	}
	a.set.RealSizePresets = map[string]realSizePreset{realStopScope(id): {SizeMode: "percent", SizePct: 0.5}}
	s.Kind, s.MarginMode = "market", "cross"
	a.syncRealIdentity()
	a.refreshRealTrading(true)
	tt := newTester(a, true)
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()
	order := func(button string) {
		t.Helper()
		click(t, tt, button)
		if s.Pending == nil {
			t.Fatalf("no order to confirm: %q", s.Message)
		}
		if text := strings.Join(tt.Texts(), "\n"); !strings.Contains(text, s.Amount+" 手数") {
			t.Fatalf("the lots are not in the dialog:\n%s", text)
		}
		click(t, tt, "确认提交真实交易")
		a.refreshRealTrading(true)
		tt.Frame()
	}
	order("买入")
	click(t, tt, "下单手数")
	if tt.HasText("50%") {
		t.Fatal("offers a share of the funds")
	}
	shot(t, tt, "exness-bar-lots")
	click(t, tt, "0.05")
	order("卖出")
	if want := []string{"open buy 0.01 without a stop", "open sell 0.05 without a stop"}; !slices.Equal(r.b.writes, want) {
		t.Fatalf("sent %q, want %q", r.b.writes, want)
	}
	a.stopRealTrading()
	s.On = true
	s.identity = realIdentity{}
	s.Amount = ""
	a.syncRealIdentity()
	if s.SizeMode != "fixed" || s.Amount != "0.05" {
		t.Fatalf("comes back with %s %q", s.SizeMode, s.Amount)
	}
}

// Live trading switched to another account, a strategy that ran before starts
// on that one, which the dialog names: the account of its last run is the
// user's real one when they have gone on to try the demo.
func TestLiveStartsOnTheAccountInUse(t *testing.T) {
	r := newFollowRig(t, followPlanSrc, followBars(followWarmup+20), 1002)
	a := r.a
	a.trading.Profiles[0].Name = "Cent"
	r.plan(0, 2)
	if b := a.liveBookOf(&a.indicators[0]); b == nil || b.Profile != "ex" {
		t.Fatalf("no book of the first account: %+v", b)
	}
	a.stopRun(r.run)
	demo := a.trading.Profiles[0]
	demo.ID, demo.Name, demo.AccountID, demo.Demo, demo.Default = "demo", "Thu", "999", true, false
	a.trading.Profiles = append(a.trading.Profiles, demo)
	a.captureAutoRuns()
	a.restoreAutoRuns()       // as after a restart
	a.spawn = func(func()) {} // the accounts' price streams never end
	a.switchRealTradingAccount(demo)
	if b := a.liveBookOf(&a.indicators[0]); b != nil {
		t.Errorf("shows what was made on %s", b.Profile)
	}

	tt := newTester(a, true)
	a.askLive(a.indicators[0].ID)
	tt.Frame()
	if !tt.HasText("Thu · ") {
		t.Errorf("the dialog does not name the account: %v", tt.Texts())
	}
	shot(t, tt, "live-tai-khoan")
	click(t, tt, "启动自动交易")
	at := a.autoState()
	if !at.On || at.AccountID != "demo" || at.Cfg.Account.ID != "demo" || !strings.Contains(at.Key, "demo") {
		t.Fatalf("on %v, account %q, trades on %q, key %q: %s", at.On, at.AccountID, at.Cfg.Account.ID, at.Key, at.Error)
	}

	// Running, it stays there, whatever live trading shows.
	a.switchRealTradingAccount(a.trading.Profiles[0])
	if at.Cfg.Account.ID != "demo" || at.AccountID != "demo" {
		t.Fatalf("moved to %q", at.Cfg.Account.ID)
	}
}
