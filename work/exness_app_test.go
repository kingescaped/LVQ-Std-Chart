package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"candle/exness"
	"candle/exness/exnesstest"
	"candle/market"
	"candle/pine"
	"candle/secret"
	"candle/trading"
)

// hourCandles answers count hourly candles closing at 2000 + the hour of
// the day, the newest opening before from.
func hourCandles(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, _ := time.Parse(time.RFC3339, q.Get("from"))
	var n int
	fmt.Sscan(q.Get("count"), &n)
	var out []map[string]any
	for i := -n - 1; i >= 0; i-- {
		at := from.Truncate(time.Hour).Add(-time.Duration(i) * time.Hour)
		c := 2000 + float64(at.Hour())
		out = append(out, map[string]any{"time": at.Format(time.RFC3339), "open": c - 1, "high": c + 2, "low": c - 2, "close": c, "volume": 10})
	}
	exnesstest.JSON(200, map[string]any{"candles": out})(w, r)
}

// An Exness account set up in the 交易所 API dialog: picked from the
// exchange tabs, its Gateway, account ID, API key and signing key typed in
// and saved, the keys in the credential store and not in the file. The
// search then lists the account's instruments under Exness, and picking
// EXNESS:XAUUSD charts its candles.
func TestExnessAccountChartsAndSearch(t *testing.T) {
	vault = secret.NewMemory()
	t.Cleanup(func() { vault = nil })
	srv := exnesstest.New(t)
	creds := srv.Creds()
	srv.Routes["GET /v1/configuration/accounts/123456/instruments"] = exnesstest.JSON(200, map[string]any{"instruments": []string{"XAUUSD", "EURUSD"}})
	srv.Routes["GET /v1/configuration/accounts/123456/instruments/XAUUSD/conditions"] = exnesstest.JSON(200, map[string]any{"instrument": "XAUUSD", "quote_currency": "USD", "point_digits": 2})
	srv.Routes["GET /v1/market-data/accounts/123456/candles"] = hourCandles

	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.bin.HTTP = srv.Client()
	posts := make(chan func(), 256)
	a.post = func(fn func()) { posts <- fn }
	a.spawn = func(fn func()) { go fn() }
	tt := newTester(a, false)

	if _, err := a.feedOf("EXNESS:XAUUSD").Klines(t.Context(), "EXNESS:XAUUSD", "1h", 0, 5); err == nil || !strings.Contains(err.Error(), "交易所 API") {
		t.Fatalf("with no account: %v", err)
	}
	a.openTrading()
	tt.Frame()
	click(t, tt, "Exness")
	if a.trading.Config.Exchange != trading.Exness || !tt.HasText("差价合约（CFD）") || !tt.HasText("Gateway 地址") {
		t.Fatalf("picked %q, or the dialog shows no Exness fields", a.trading.Config.Exchange)
	}
	for _, f := range [][2]string{{"Exness Gateway 地址", creds.Gateway}, {"Exness 账户 ID", creds.AccountID}, {"API Key", creds.APIKey}, {"签名私钥", creds.Secret}} {
		click(t, tt, f[0])
		tt.Type(f[1])
		tt.Frame()
	}
	tt.Wheel(testPoint(660, 500), 0, 600, false, 0) // the dialog's foot, under the Exness fields
	tt.Advance(time.Second)
	click(t, tt, "保存账户配置")
	cfg, ok := a.exnessProfile()
	if !ok || cfg.Gateway != creds.Gateway || cfg.AccountID != "123456" || cfg.Secret != creds.Secret {
		t.Fatalf("saved %+v (%s)", a.trading.Profiles, a.trading.Message)
	}
	file, _ := os.ReadFile(a.tradingPath())
	if strings.Contains(string(file), creds.Secret) || strings.Contains(string(file), creds.APIKey) {
		t.Fatalf("accounts.json holds a key:\n%s", file)
	}
	if bundle, _, _ := a.bundle(time.Now()); strings.Contains(string(bundle), creds.APIKey) || strings.Contains(string(bundle), creds.Gateway) {
		t.Fatal("the settings bundle carries the Exness account")
	}
	drainPosts(t, posts, func() bool { return a.exnessList != nil })
	a.closeTrading()

	a.clearSearch()
	a.query, a.symSearch = "XAUUSD", true
	a.publishUI()
	tt.Frame()
	if g := a.foundFor("XAUUSD").groups; len(g) == 0 || g[0].sec.key != "exness" || g[0].hits[0].Symbol != "EXNESS:XAUUSD" {
		t.Fatalf("search groups %+v", g)
	}
	base, _ := a.names("EXNESS:XAUUSD")
	click(t, tt, base+a.after("EXNESS:XAUUSD")+"  Exness")
	if a.symbol != "EXNESS:XAUUSD" {
		t.Fatalf("charting %q", a.symbol)
	}
	drainPosts(t, posts, func() bool { return !a.loading && len(a.bars) > 0 })
	last := a.bars[len(a.bars)-1]
	if want := 2000 + float64(time.UnixMilli(last.T).UTC().Hour()); last.C != want {
		t.Fatalf("newest bar %+v, want the close %v of Exness's candle", last, want)
	}
	if _, ok := a.feedOf("EXNESS:XAUUSD").(market.Exness); !ok || !a.hasSeconds("EXNESS:XAUUSD") || a.venue("EXNESS:XAUUSD") != "Exness" {
		t.Fatal("EXNESS: markets are not Exness's feed")
	}
	if got := a.feedMeta("EXNESS:XAUUSD"); got != (market.FeedMeta{Source: "Exness"}) {
		t.Fatalf("the live badge names %+v as EXNESS:XAUUSD's source, want Exness as it trades", got)
	}
}

// Live trading from a chart routes EXNESS: charts to the Exness account by
// the account's own instrument code, and nothing else across.
func TestExnessChartRouting(t *testing.T) {
	ex := trading.Config{Exchange: trading.Exness, Market: trading.Perpetual}
	if got, err := realChartSymbol(ex, "EXNESS:XAUUSDm"); err != nil || got != "XAUUSDm" {
		t.Fatalf("EXNESS:XAUUSDm -> %q, %v", got, err)
	}
	if _, err := realChartSymbol(ex, "BTCUSDT"); err == nil {
		t.Fatal("an Exness account traded a Binance chart")
	}
	if _, err := realChartSymbol(trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}, "EXNESS:XAUUSD"); err == nil {
		t.Fatal("a Binance account traded an Exness chart")
	}
}

// A ticks stream that Exness refuses leaves the chart reconnecting with the
// reason in the status's tooltip; the next tick clears it.
func TestExnessStreamSaysWhyItStopped(t *testing.T) {
	a := testApp()
	a.stream, a.streamErr = reconnecting, streamReason(&exness.Error{Code: 1002, Name: "AUTH_PERMISSION_DENIED"})
	tt := newTester(a, true)
	hover(t, tt, "重连中")
	tt.Advance(2 * time.Second)
	if !slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.Contains(s, "AUTH_PERMISSION_DENIED") }) {
		t.Fatalf("no reason in the tooltip: %q", tt.Texts())
	}
	a.stream, a.streamErr = live, ""
	a.publishUI()
	tt.Frame()
	if tt.HasText("重连中") {
		t.Fatal("still reconnecting once live")
	}
}

// Of an Exness account's money only the number is read, whatever currency it
// is in: 1000 on a cent account is 1000 to the bar, the report and a run.
func TestExnessBalanceIsItsNumber(t *testing.T) {
	a := testApp()
	cfg := trading.Config{Exchange: trading.Exness, Market: trading.Perpetual}
	for _, currency := range []string{"USC", "USD", "EUR"} {
		rows := []trading.Balance{{Asset: currency, Total: "1000", Free: "990"}, {Asset: currency + " balance", Total: "1010", Free: "1010"}}
		a.realTrade.Config, a.realTrade.Balances = cfg, rows
		if total, free, _ := a.realBalance(); total != 1000 || free != 990 {
			t.Errorf("%s: the account has %v, %v free", currency, total, free)
		}
		if got := []string{a.realMoneyShort(), a.realMoney(1000), a.realSignedMoney(-95), a.realSignedMoney(0)}; !slices.Equal(got, []string{"1,000", "1000.00", "-95.00", "0.00"}) {
			t.Errorf("%s: written %q", currency, got)
		}
		st := &autoAccountState{Config: cfg, Balances: rows, Updated: time.Now()}
		if total, free, _ := a.autoBalance(st, "XAUUSD"); total != 1000 || free != 990 {
			t.Errorf("%s: a run's account has %v, %v free", currency, total, free)
		}
		// No lot rules of the instrument are known, so a percentage is not
		// turned into an order.
		if amount, _ := a.autoOrderAmount(&autoRunCfg{SizeMode: "percent", SizePct: 0.1}, st, "XAUUSD", "3600"); amount != "" {
			t.Errorf("%s: a percentage gives an order of %s", currency, amount)
		}
	}
	a.realTrade.Config, a.realTrade.Symbol = trading.Config{Exchange: trading.Binance}, "BTCUSDT"
	a.realTrade.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "990"}}
	if got := []string{a.realMoneyShort(), a.realMoney(1000)}; !slices.Equal(got, []string{"$1,000", "1000.00 USDT"}) {
		t.Errorf("Binance: written %q", got)
	}
}

// Making another Exness account the default one moves everything that reads
// EXNESS: markets over to it: the open chart, a market compared with, a
// script's other bars and the watchlist, none keeping a bar, a price or a
// connection of the account before. Its bars are kept on the disk apart.
func TestExnessAccountSwitch(t *testing.T) {
	vault = secret.NewMemory()
	t.Cleanup(func() { vault = nil })
	type account struct {
		srv     *exnesstest.Server
		cfg     trading.Config
		sockets atomic.Int32
	}
	accounts := map[string]*account{}
	for id, price := range map[string]float64{"111": 2000, "222": 3000} {
		srv := exnesstest.New(t)
		srv.Account = id
		ac := &account{srv: srv}
		srv.Routes["GET /v1/configuration/accounts/"+id+"/instruments"] = exnesstest.JSON(200, map[string]any{"instruments": []string{"XAUUSD", "EURUSD"}})
		for _, code := range []string{"XAUUSD", "EURUSD"} {
			srv.Routes["GET /v1/configuration/accounts/"+id+"/instruments/"+code+"/conditions"] = exnesstest.JSON(200, map[string]any{"instrument": code, "quote_currency": "USD", "point_digits": 2})
		}
		srv.Routes["GET /v1/market-data/accounts/"+id+"/candles"] = func(w http.ResponseWriter, r *http.Request) {
			at := time.Now().UTC().Truncate(time.Hour)
			var out []map[string]any
			for i := 4; i >= 0; i-- {
				out = append(out, map[string]any{"time": at.Add(-time.Duration(i) * time.Hour).Format(time.RFC3339), "open": price, "high": price, "low": price, "close": price, "volume": 10})
			}
			exnesstest.JSON(200, map[string]any{"candles": out})(w, r)
		}
		srv.Ticks = func(conn *websocket.Conn, _ map[string]any) {
			ac.sockets.Add(1)
			defer ac.sockets.Add(-1)
			for _, code := range []string{"XAUUSD", "EURUSD"} {
				tick, _ := json.Marshal(map[string]any{"instrument": code, "bid": price, "ask": price, "timestamp": time.Now().UTC().Format(time.RFC3339Nano)})
				conn.Write(context.Background(), websocket.MessageText, tick)
			}
			conn.Read(context.Background()) // until the program hangs up
		}
		c := srv.Creds()
		ac.cfg = trading.Config{ID: "p" + id, Name: id, Default: id == "111", Exchange: trading.Exness, Market: trading.Perpetual, Gateway: c.Gateway, AccountID: id, APIKey: c.APIKey, Secret: c.Secret}
		accounts[id] = ac
	}
	one, two := accounts["111"], accounts["222"]

	const gold, euro = "EXNESS:XAUUSD", "EXNESS:EURUSD"
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.bin.HTTP = one.srv.Client()
	a.trading.Profiles = []trading.Config{one.cfg, two.cfg}
	a.set.Watch, a.set.WatchDecks = []string{gold}, nil
	posts := make(chan func(), 1024)
	a.post = func(fn func()) { posts <- fn }
	a.spawn = func(fn func()) { go fn() }
	a.loadExness()
	a.open(gold, "1h")
	a.addCompare(euro)
	a.watchQuotes()
	reads := func(price float64) bool {
		if a.loading || len(a.bars) == 0 || a.stream != live || a.quotes[gold].Last != price || len(a.compares) != 1 || len(a.compares[0].Bars) == 0 || a.exnessList == nil {
			return false
		}
		sec, err := a.securityBars(euro, "240")
		if err != nil {
			return false
		}
		for _, bars := range [][]market.Bar{a.bars, a.compares[0].Bars, sec} {
			for _, b := range bars {
				if b.O != price || b.C != price {
					return false
				}
			}
		}
		return true
	}
	drainPosts(t, posts, func() bool { return reads(2000) })
	_, _, kept := a.klineProfile(gold)
	of := a.runFeed(one.cfg)
	if _, err := a.securityBarsFrom(euro, "240", runAccountMark+"111", of); err != pine.ErrSecurityPending {
		t.Fatal(err)
	}

	a.trading.Config = two.cfg
	a.setDefaultTradingProfile()
	if a.trading.Message != "默认交易账户已保存，图表真实交易将使用此账户" {
		t.Fatal(a.trading.Message)
	}
	drainPosts(t, posts, func() bool { return reads(3000) })
	if _, _, now := a.klineProfile(gold); now == kept {
		t.Fatalf("both accounts' bars are kept under %q", now)
	}
	if a.secFeeds[euro+" 4h"+runAccountMark+"111"] == nil {
		t.Fatal("the bars of a strategy still on the first account are gone")
	}
	a.secFeeds[euro+" 4h"+runAccountMark+"111"].stop()
	drainPosts(t, posts, func() bool { return one.sockets.Load() == 0 })

	// The same account saved again leaves all as it is.
	share := a.share
	a.realProfilesChanged()
	if a.share != share {
		t.Fatal("reconnects with nothing changed")
	}
	a.park()
	a.stopWatch()
	for _, f := range a.secFeeds {
		f.stop()
	}
}
