package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"candle/lang"
	"candle/market"
	"candle/pine"
	"candle/trading"
)

// An Exness account keeps every entry as a position of its own, with its own
// stop. A run on one does not forward signals: every poll it works the
// strategy out from the account's equity, compares what the strategy has open
// on the forming bar with the positions this run opened, and does the one
// thing that is missing: close, open or move a stop. A request that failed
// or a restart leaves a difference, which the next poll sees again.

const (
	// followLife is how long after its bar opened an entry may still be sent.
	followLife = 3 * time.Minute
	// followAppear is how long an entry may take to show among the positions.
	followAppear = time.Minute
	// followRetry is how long a refused or unfinished request is left alone.
	followRetry = 15 * time.Second
	// followConfirm is how long the server's version of the bar that just
	// closed is waited for; the chart has it from the ticks.
	followConfirm = 20 * time.Second
	// followWarmup is how many bars the script reads before it may trade, and
	// followHistory how many it is given. The chart may show any number, and
	// a daily average over those would differ after a restart.
	followWarmup  = 200
	followHistory = 3000
	// followDrift is how far the price may have run from the strategy's
	// entry, as a part of the way to its stop, for the entry to be sent.
	followDrift = 0.25
)

// followState is what a run has to remember of the account between two polls
// and across a restart. From, Capital and Inputs stay while it holds
// positions, so the strategy it compares with stays the one that opened them.
type followState struct {
	Interval string
	Strategy string
	From     int64     // the bar the strategy trades from
	Capital  float64   // the account's equity then
	Inputs   []float64 `json:",omitempty"`
	Held     []followHeld
	Done     []string    `json:",omitempty"` // entries sent or passed over
	Sent     *followSent `json:",omitempty"`
}

// followHeld is a position this run opened, for the entry Lot.
type followHeld struct {
	Lot, ID, Volume string
	Side            int
}

// followSent is an entry on its way: Known are the positions there were
// before, so the new one tells itself apart from those opened by hand.
type followSent struct {
	Lot, Volume string
	Side        int
	Known       []string
	At          time.Time
}

// followRuntime is what an armed run keeps in memory only.
type followRuntime struct {
	vm     *pine.Machine
	rules  *trading.ExnessRules
	asking bool // the rules are on their way
	askAt  time.Time

	barT  int64     // the newest bar seen
	barAt time.Time // when it was seen to open; zero when it was not

	own    []market.Bar // the newest bars of an account the charts do not read
	ownAt  time.Time    // when they came, or were first asked for
	owning bool         // they are on their way

	past     []market.Bar // closed bars as the server has them
	checked  int64        // the newest bar whose predecessors are in past
	checking bool
	checkAt  time.Time
	since    time.Time

	booked    bool // the book knows of this run
	dealing   bool // the deals are on their way
	dealsAt   time.Time
	dealsWait time.Duration
	dealsErr  string

	hold map[string]time.Time // requests to leave alone until then
	fail string               // why the last request did not go through
	now  func() time.Time
}

func newFollowRuntime() *followRuntime {
	return &followRuntime{hold: map[string]time.Time{}, now: time.Now}
}

// followsPosition is whether run works by comparing positions.
func followsPosition(run *autoTradeRuntime) bool {
	return run.Cfg.Account.Exchange == trading.Exness
}

func followSideOf(side string) int {
	if side == "short" {
		return -1
	}
	return 1
}

func followKey(t int64, id string, side int) string {
	return fmt.Sprintf("%d|%s|%d", t, id, side)
}

func followLotKey(l pine.StrategyLot) string { return followKey(l.Time, l.ID, l.Side) }

// settle brings Held and Sent up to date with the account's positions in
// the run's market. It reports whether anything changed, and the entry that
// was sent and never showed.
func (f *followState) settle(positions []trading.Position, now time.Time) (changed bool, missing *followSent) {
	n := len(f.Held)
	f.Held = slices.DeleteFunc(f.Held, func(h followHeld) bool {
		return !slices.ContainsFunc(positions, func(p trading.Position) bool { return p.ID == h.ID })
	})
	changed = len(f.Held) != n
	if f.Sent == nil {
		return changed, nil
	}
	for _, p := range positions {
		if slices.Contains(f.Sent.Known, p.ID) || followSideOf(p.Side) != f.Sent.Side ||
			math.Abs(realValue(p.Amount)-realValue(f.Sent.Volume)) > 1e-9 {
			continue
		}
		f.Held = append(f.Held, followHeld{Lot: f.Sent.Lot, ID: p.ID, Volume: p.Amount, Side: f.Sent.Side})
		f.Done = append(f.Done, f.Sent.Lot)
		f.Sent = nil
		return true, nil
	}
	if now.Sub(f.Sent.At) < followAppear {
		return changed, nil
	}
	missing = f.Sent
	f.Done = append(f.Done, missing.Lot)
	f.Sent = nil
	return true, missing
}

// followNow is what the strategy and the account look like at a poll.
type followNow struct {
	bar       int64 // the forming bar
	open      bool  // its entries may still be sent
	price     float64
	lots      []pine.StrategyLot
	trades    []pine.StrategyTrade
	positions []trading.Position // the run's market only
	orders    []trading.Order
	rules     trading.ExnessRules
	units     float64 // of the strategy's quantity in a lot
	cfg       *autoRunCfg
	full      bool // the run's cap on entries is reached
	held      func(key string) bool
}

// followStep is one request to the exchange.
type followStep struct {
	kind     string // "entry", "close" or "protect"
	key      string // names it, for hold
	lot      pine.StrategyLot
	volume   string
	sl, tp   string
	position trading.Position
	why      string // the strategy's reason to close
}

// followSkip is an entry of the strategy that is not going to be sent.
type followSkip struct {
	lot    pine.StrategyLot
	reason string
}

func (n *followNow) volume(qty float64) string {
	if n.cfg.SizeMode == "fixed" {
		return n.rules.Volume(realValue(strings.TrimSpace(n.cfg.Amount)))
	}
	return n.rules.Volume(qty / n.units)
}

// guard is the stop and target lot is to have on the account.
func (n *followNow) guard(lot pine.StrategyLot) (sl, tp string) {
	price := func(typed string, v float64) string {
		if typed = strings.TrimSpace(typed); n.cfg.SizeMode == "fixed" && typed != "" {
			v = realValue(typed)
		}
		if !validPrice(v) {
			return ""
		}
		return n.rules.Price(v)
	}
	return price(n.cfg.SL, lot.SL), price(n.cfg.TP, lot.TP)
}

// next is the one request that brings the account closer to the strategy,
// nil when there is none now. Closing comes before opening, and opening
// before moving stops.
func (f *followState) next(n *followNow) (step *followStep, skips []followSkip) {
	lots := map[string]pine.StrategyLot{}
	for _, l := range n.lots {
		lots[followLotKey(l)] = l
	}
	ended := map[string]string{}
	for _, t := range n.trades {
		ended[followKey(t.EntryTime, t.EntryID, t.Side)] = t.ExitID
	}
	type pair struct {
		p   trading.Position
		lot pine.StrategyLot
	}
	var keep []pair
	closing := false
	for _, h := range f.Held {
		i := slices.IndexFunc(n.positions, func(p trading.Position) bool { return p.ID == h.ID })
		if i < 0 {
			continue
		}
		p := n.positions[i]
		lot, ok := lots[h.Lot]
		why, was := ended[h.Lot]
		if !ok && !was && len(n.lots) > 0 && n.lots[0].Side == h.Side {
			// The bars were corrected and the strategy came in elsewhere: the
			// position goes with the ones it has on that side.
			lot, ok = n.lots[0], true
			lot.Full = lot.Qty
		}
		part := ""
		if ok && lot.Qty < lot.Full*(1-1e-9) {
			left := realValue(n.rules.Volume(realValue(h.Volume) * lot.Qty / lot.Full))
			if over := realValue(p.Amount) - left; over > n.rules.VolumeStep/2 {
				part = trading.FormatQty(over, n.rules.VolumeStep)
			}
		}
		if ok && part == "" {
			keep = append(keep, pair{p, lot})
			continue
		}
		closing = true
		if key := "close|" + h.ID; step == nil && !n.held(key) {
			if part != "" {
				p.Amount = part
			}
			step = &followStep{kind: "close", key: key, position: p, why: why}
		}
	}
	if step != nil || closing {
		return step, nil
	}
	if f.Sent != nil {
		return nil, nil
	}
	for i, lot := range n.lots {
		key := followLotKey(lot)
		if slices.Contains(f.Done, key) {
			continue
		}
		volume := n.volume(lot.Qty)
		reason := ""
		switch {
		case i > 0 && len(f.Held) == 0:
			reason = lang.T("前面的仓位已不在账户中，不再加仓")
		case lot.Time != n.bar || !n.open:
			reason = lang.T("开仓时间已过，未下单")
		case n.cfg.SizeMode == "fixed" && lot.Side < 0 && !n.cfg.AllowShort:
			reason = lang.T("策略出现空头信号，但允许做空未开启")
		case n.full:
			reason = lang.F("已达到本次会话的开仓上限 %d 笔，仅处理平仓信号", n.cfg.MaxOrders)
		case volume == "":
			reason = lang.F("手数低于最小 %s 手，未下单", trading.FormatQty(n.rules.VolumeMin, n.rules.VolumeStep))
		}
		if reason != "" {
			f.Done = append(f.Done, key)
			skips = append(skips, followSkip{lot, reason})
			continue
		}
		if n.held("entry|"+key) || validPrice(lot.SL) && math.Abs(n.price-lot.Price) > followDrift*math.Abs(lot.Price-lot.SL) {
			return nil, skips
		}
		sl, tp := n.guard(lot)
		return &followStep{kind: "entry", key: "entry|" + key, lot: lot, volume: volume, sl: sl, tp: tp}, skips
	}
	for _, k := range keep {
		sl, tp := n.guard(k.lot)
		var haveSL, haveTP string
		for _, o := range n.orders {
			if o.PositionID == k.p.ID && o.Type == "tpsl" {
				haveSL, haveTP = o.StopLoss, o.TakeProfit
			}
		}
		key := "protect|" + k.p.ID
		if (sl == "" || realValue(sl) == realValue(haveSL)) && (tp == "" || realValue(tp) == realValue(haveTP)) || n.held(key) {
			continue
		}
		return &followStep{kind: "protect", key: key, lot: k.lot, position: k.p, sl: sl, tp: tp}, skips
	}
	return nil, skips
}

// followFor is what the account id names remembers of run, new when it was
// last kept for another strategy or bar size.
func (a *application) followFor(run *autoTradeRuntime, id realIdentity) *followState {
	key := trading.ProfileID(id.Config) + "|" + id.Symbol
	f := a.set.AutoTrade.Follow[key]
	if f == nil || f.Interval != run.Interval || f.Strategy != run.Strategy {
		f = &followState{Interval: run.Interval, Strategy: run.Strategy}
		if a.set.AutoTrade.Follow == nil {
			a.set.AutoTrade.Follow = map[string]*followState{}
		}
		a.set.AutoTrade.Follow[key] = f
	}
	return f
}

// followClient is what the Exness client gives beside tradingAPI.
type followClient interface {
	ExnessRules(ctx context.Context, symbol string) (trading.ExnessRules, error)
}

// pollFollow is pollOneAuto for a run that follows the strategy's position.
// watched is whether the poll before this one was a moment ago.
func (a *application) pollFollow(run *autoTradeRuntime, id realIdentity, watched bool) {
	if run.follow == nil {
		run.follow = newFollowRuntime()
	}
	rt := run.follow
	now := rt.now()
	defer func(before [3]string) {
		if before != [3]string{run.Error, run.Wait, run.LastMessage} {
			a.publishUI()
		}
	}([3]string{run.Error, run.Wait, run.LastMessage})
	run.Error, run.Wait = "", ""

	cl := a.autoRunCell(run)
	if cl == nil {
		run.Error, rt.barT = lang.T("绑定图表周期不可用，已暂停下单"), 0
		return
	}
	// Whatever the chart draws, the strategy trades the market's own bars.
	var shown []market.Bar
	if !a.chartsRead(id.Config) {
		if shown = a.accountBars(run, id, now); shown == nil {
			if run.Wait = lang.T("正在读取此账户的 K 线"); now.Sub(rt.ownAt) > ownBarsStale {
				rt.barT = 0
			}
			return
		}
	} else if rt.own, rt.ownAt = nil, (time.Time{}); !cl.loading && cl.stream == live && (cl.share == nil || !cl.share.preview) {
		shown = cl.live()
	}
	if len(shown) == 0 {
		run.Error, rt.barT = lang.T("绑定图表周期不可用，已暂停下单"), 0
		return
	}
	barT := shown[len(shown)-1].T
	if barT != rt.barT {
		if rt.barAt = now; rt.barT == 0 || !watched {
			rt.barAt = time.Time{}
		}
		rt.barT, rt.since = barT, now
	}
	if rt.rules == nil {
		a.askFollowRules(run, id, now)
		return
	}
	if a.checkFollowBars(run, id, barT, now); len(rt.past) == 0 || rt.checked != barT && now.Sub(rt.since) < followConfirm {
		run.Wait = lang.T("正在核对刚收盘的 K 线")
		return
	}
	bars, last := slices.Clone(rt.past), rt.past[len(rt.past)-1].T
	for _, b := range shown {
		if b.T > last {
			bars = append(bars, b)
		}
	}
	st := a.autoAccountStateFor(id.Config)
	if !a.autoBalanceFresh(st) || st.PositionErr != "" || st.OrderErr != "" || len(st.Balances) == 0 {
		if run.Wait = a.autoAccountWaitReason(id.Config); run.Wait == "" {
			run.Wait = lang.T("账户数据未就绪，等待刷新")
		}
		return
	}
	if a.autoWriteBusy() {
		run.Wait = lang.T("上一笔订单处理中，等待结果")
		return
	}
	money := st.Balances[0]
	units, ok := rt.rules.LotUnits(money.Asset)
	if gold := strings.HasPrefix(strings.ToUpper(id.Symbol), "XAU"); !ok || gold && units != goldLot {
		run.Error = lang.F("无法确认 %s 一手的大小，已暂停下单（合约 %s，报价 %s，账户 %s）", id.Symbol,
			strconv.FormatFloat(rt.rules.ContractSize, 'f', -1, 64), rt.rules.Quote, money.Asset)
		return
	}
	script, params := followScript(cl, run.IndID)
	if script == nil {
		run.Error = lang.T("策略指标已被删除或改为非策略，运行已暂停；请重新选择策略")
		return
	}
	if script.StrategyWith(params).ProcessOnClose {
		run.Error = lang.T("此策略在 K 线收盘价成交，实盘无法跟随")
		return
	}
	if len(bars) <= followWarmup {
		run.Error = lang.T("K 线太少，策略还不能下单")
		return
	}

	f := a.followFor(run, id)
	equity := realValue(money.Total)
	anchor := func() bool {
		if equity <= 0 {
			run.Error = lang.T("账户余额不足，无法下单")
			return false
		}
		f.From, f.Capital, f.Inputs, f.Done = barT, equity, slices.Clone(params), nil
		a.save()
		return true
	}
	if f.From == 0 && !anchor() {
		return
	}
	env := a.runPineEnv(run, bars)
	if !a.chartsRead(id.Config) {
		env.Security = func(sym, tf string) ([]market.Bar, error) {
			mark := ""
			if market.IsExness(sym) {
				mark = runAccountMark + id.Config.AccountID
			}
			return a.securityBarsFrom(sym, tf, mark, a.runFeed(id.Config))
		}
	}
	from := slices.IndexFunc(bars, func(b market.Bar) bool { return b.T >= f.From })
	if from < 0 {
		run.Wait = lang.T("图表还没有最新的 K 线，等待刷新")
		return
	}
	env.TradeFrom, env.Capital = max(from, followWarmup), f.Capital
	rt.vm = script.Run(rt.vm, bars, f.Inputs, 0, env)
	switch {
	case rt.vm.Err != nil:
		run.Error = rt.vm.Err.Error()
		return
	case rt.vm.Waiting():
		run.Wait = lang.T("正在载入策略需要的其他周期 K 线")
		return
	case rt.vm.Strategy == nil:
		run.Error = lang.T("策略没有运行结果")
		return
	}
	sim := rt.vm.Strategy

	var positions []trading.Position
	for _, p := range st.Positions {
		if p.Symbol == id.Symbol {
			positions = append(positions, p)
		}
	}
	changed, missing := f.settle(positions, now)
	if missing != nil {
		rt.fail = lang.F("已提交的 %s 手没有出现在账户中，请核对交易所", missing.Volume)
	}
	for key, until := range rt.hold {
		if !now.Before(until) {
			delete(rt.hold, key)
		}
	}
	iv, _ := market.ParseInterval(run.Interval)
	life := min(followLife, time.Duration(iv.Ms())*time.Millisecond/4)
	forming := now.UnixMilli()+a.clock < barT+iv.Ms()
	n := &followNow{bar: barT, open: forming && !rt.barAt.IsZero() && now.Sub(rt.barAt) < life, price: bars[len(bars)-1].C,
		lots: sim.Open, trades: sim.Trades, positions: positions, orders: st.Orders, rules: *rt.rules, units: units, cfg: &run.Cfg,
		full: run.Cfg.MaxOrders > 0 && run.Entries >= run.Cfg.MaxOrders,
		held: func(key string) bool { _, ok := rt.hold[key]; return ok }}
	step, skips := f.next(n)
	for _, s := range skips {
		rt.fail = s.reason
		log := a.autoSignalLogBase(run.Key, run.Strategy, id.Symbol, run.Interval, &run.Cfg, followSignal(s.lot))
		if slices.ContainsFunc(a.autoOrders, func(o autoOrderLog) bool { return o.Sig == log.Sig && o.Key == log.Key }) {
			continue // the exchange's own reason is there
		}
		log.Price, log.Status = s.lot.Price, s.reason
		a.appendAutoOrder(log)
	}
	if changed || len(skips) > 0 {
		a.save()
	}
	a.keepBook(run, id, f, st, positions, sim, units, now)
	run.LastMessage = followStatus(f, n, money)
	if step != nil {
		a.sendFollow(run, id, f, step, n)
		return
	}
	run.Error = rt.fail
	// With nothing open and nothing on its way, the next entry is sized from
	// what the account has now. Not while this bar's entries may still come.
	if len(f.Held) == 0 && f.Sent == nil && !n.open && f.From != barT {
		anchor()
	}
}

func followScript(cl *cell, indID int64) (*pine.Script, []float64) {
	for i := range cl.indicators {
		if ind := &cl.indicators[i]; ind.ID == indID {
			if k, ok := kindOf(ind.Kind); ok && k.script != nil {
				return k.script, ind.Params
			}
		}
	}
	return nil, nil
}

func followSignal(l pine.StrategyLot) pine.StrategySignal {
	return pine.StrategySignal{Time: l.Time, Kind: "entry", ID: l.ID, Side: l.Side, Price: l.Price, Qty: l.Qty, SL: l.SL, TP: l.TP, Comment: l.Comment}
}

// followStatus is the run's state in a line.
func followStatus(f *followState, n *followNow, money trading.Balance) string {
	if len(f.Held) == 0 {
		return lang.F("等待信号 · 按 %s %s 计算手数", money.Total, money.Asset)
	}
	lots, stop := 0.0, ""
	for _, h := range f.Held {
		for _, p := range n.positions {
			if p.ID == h.ID {
				lots += realValue(p.Amount)
			}
		}
		for _, o := range n.orders {
			if o.PositionID == h.ID && o.StopLoss != "" {
				stop = o.StopLoss
			}
		}
	}
	if stop == "" {
		stop = "—"
	}
	return lang.F("持有 %d 笔，共 %s 手，止损 %s", len(f.Held), trading.FormatQty(lots, n.rules.VolumeStep), stop)
}

// askFollowRules reads how the market's orders are to be written.
func (a *application) askFollowRules(run *autoTradeRuntime, id realIdentity, now time.Time) {
	rt := run.follow
	if run.Error = rt.fail; run.Error == "" {
		run.Wait = lang.T("正在读取品种的手数规则")
	}
	if rt.asking || now.Sub(rt.askAt) < followRetry {
		return
	}
	client, err := a.tradingClient(id.Config)
	if err != nil {
		run.Error = err.Error()
		return
	}
	api, ok := client.(followClient)
	if !ok {
		run.Error = lang.T("交易客户端不支持此操作")
		return
	}
	rt.asking, rt.askAt = true, now
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	a.spawn(func() {
		defer cancel()
		rules, err := api.ExnessRules(ctx, id.Symbol)
		a.post(func() {
			rt.asking = false
			if rt.fail = realError(err); err == nil {
				rt.rules = &rules
			}
		})
	})
}

// runFeed is where a run on cfg's account gets its bars: the account's own
// prices, also while the charts read another account's.
func (a *application) runFeed(cfg trading.Config) func(string) market.Feed {
	return func(sym string) market.Feed {
		if market.IsExness(sym) && !a.chartsRead(cfg) {
			return a.exnessFeedOf(cfg)
		}
		return a.compareBarFeed(sym)
	}
}

// ownBarsStale is how old bars of a run's own account may be: longer, and
// whether a bar just opened is not known.
const ownBarsStale = 15 * time.Second

// accountBars are the newest bars, the one forming last, of a run whose
// account the charts do not read: asked for at each poll, nil until there.
func (a *application) accountBars(run *autoTradeRuntime, id realIdentity, now time.Time) []market.Bar {
	rt := run.follow
	if rt.ownAt.IsZero() {
		rt.ownAt = now
	}
	if !rt.owning {
		rt.owning = true
		feed, symbol, interval := a.runFeed(id.Config)(run.Symbol), run.Symbol, run.Interval
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		a.spawn(func() {
			defer cancel()
			got, err := feed.Klines(ctx, symbol, interval, 0, 3)
			a.post(func() {
				if rt.owning = false; err == nil && len(got) > 0 {
					rt.own, rt.ownAt = got, rt.now()
				}
			})
		})
	}
	if now.Sub(rt.ownAt) > ownBarsStale {
		return nil
	}
	return rt.own
}

// checkFollowBars reads the newest bars from the server once barT has
// opened: those before it are final there, while the chart put its own
// together from the ticks and may have missed one.
func (a *application) checkFollowBars(run *autoTradeRuntime, id realIdentity, barT int64, now time.Time) {
	rt := run.follow
	if rt.checked == barT || rt.checking || now.Sub(rt.checkAt) < 2*time.Second {
		return
	}
	rt.checking, rt.checkAt = true, now
	feed := a.runFeed(id.Config)(run.Symbol)
	symbol, interval := run.Symbol, run.Interval
	want, past := 10, rt.past
	if iv, _ := market.ParseInterval(interval); len(past) == 0 || barT-past[len(past)-1].T > 8*iv.Ms() {
		want, past = followHistory, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	a.spawn(func() {
		defer cancel()
		got, err := feed.Klines(ctx, symbol, interval, 0, min(want, 1000))
		for err == nil && len(got) > 0 && len(got) < want {
			var older []market.Bar
			older, err = feed.Klines(ctx, symbol, interval, got[0].T-1, 1000)
			if len(older) == 0 {
				break
			}
			got = append(older, got...)
		}
		a.post(func() {
			rt.checking = false
			if err != nil || len(got) == 0 || got[len(got)-1].T < barT {
				return
			}
			got = slices.DeleteFunc(got, func(b market.Bar) bool { return b.T >= barT })
			rt.past, _ = merge(past, got)
			rt.checked = barT
		})
	})
}

// sendFollow sends step to the exchange and writes it in the order log.
func (a *application) sendFollow(run *autoTradeRuntime, id realIdentity, f *followState, step *followStep, n *followNow) {
	rt := run.follow
	now := rt.now()
	rt.hold[step.key] = now.Add(followRetry)
	action := &realAction{Kind: step.kind, Identity: id, Position: step.position, SL: step.sl, TP: step.tp,
		Auto: true, RunID: run.RunID, RunKey: run.Key, Strategy: run.Strategy, Interval: run.Interval,
		Notify: notifySettings{On: run.Cfg.NotifyOn, Webhook: run.Cfg.NotifyWebhook}, NotifyCustom: run.Cfg.NotifyCustom}
	var log *autoOrderLog
	switch step.kind {
	case "entry":
		side := map[int]string{1: "buy", -1: "sell"}[step.lot.Side]
		action.Request = trading.OrderRequest{Symbol: id.Symbol, Side: side, Type: "market", Amount: step.volume,
			PositionSide: map[int]string{1: "long", -1: "short"}[step.lot.Side], MarginMode: "cross"}
		action.SizeNote = lang.F("策略数量 %s，1 手 = %s", strconv.FormatFloat(step.lot.Qty, 'f', -1, 64), strconv.FormatFloat(n.units, 'f', -1, 64))
		known := make([]string, 0, len(n.positions))
		for _, p := range n.positions {
			known = append(known, p.ID)
		}
		f.Sent = &followSent{Lot: followLotKey(step.lot), Volume: step.volume, Side: step.lot.Side, Known: known, At: now}
		l := a.autoSignalLogBase(run.Key, run.Strategy, id.Symbol, run.Interval, &run.Cfg, followSignal(step.lot))
		l.Amount, l.Price, l.SizeBasis = realValue(step.volume), n.price, action.SizeNote
		log = &l
	case "close":
		p := step.position
		l := a.autoSignalLogBase(run.Key, run.Strategy, id.Symbol, run.Interval, &run.Cfg,
			pine.StrategySignal{Time: n.bar, Kind: "exit", ID: step.why, Side: followSideOf(p.Side)})
		l.Sig += "|" + p.ID
		l.Amount, l.Price, l.Entry, l.Side = realValue(p.Amount), n.price, realValue(p.EntryPrice), p.Side
		l.PnL, l.HasPnL = autoOrderPnL(l.Entry, l.Price, l.Amount*n.units, p.Side)
		log = &l
	}
	if log != nil {
		log.Status = lang.T("订单已提交，等待交易所确认")
		a.appendAutoOrder(*log)
	}
	a.save()
	runID, key, session := run.RunID, run.Key, run.Session
	action.AutoDone = func(err error, message string) {
		rt.fail = ""
		if err != nil {
			rt.fail = message
			var unknown *trading.UnknownOutcome
			if step.kind == "entry" && f.Sent != nil {
				if errors.As(err, &unknown) {
					f.Sent.At = rt.now() // it may be there: wait for it to show
				} else {
					f.Sent = nil
				}
			}
		}
		rt.hold[step.key] = rt.now().Add(followRetry)
		if log != nil {
			log.Status = rt.fail
			a.appendAutoOrder(*log)
		}
		if r := a.autoResultRun(runID, key, session, run); r != nil && err == nil {
			if r.LastAt = time.Now(); step.kind != "protect" {
				r.Orders++
			}
			if step.kind == "entry" {
				r.Entries++
			}
		}
		a.save()
	}
	a.realTrade.AutoPending = action
	a.confirmAutoTrade()
}
