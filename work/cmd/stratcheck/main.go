// Command stratcheck runs a shipped strategy script over real Binance
// history and prints its backtest statistics. It is a development tool for
// validating that a built-in strategy actually works before shipping it.
//
//	go run ./cmd/stratcheck -proxy -file ../work/indicators/strat_trend.pine -symbol BTCUSDT -interval 4h -pages 3
//
// With -bars it reads a K-line cache file (klines/.../data.json) instead, so
// any market the app has charted is checked offline. -set gives an input by
// its title, more than one parted by ";;"; -trades writes the closed trades and
// -signals every fill. -from starts trading at a time, the bars before it only
// warming the indicators up.
package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"candle/market"
	"candle/pine"
)

func main() {
	proxy := flag.Bool("proxy", false, "use the system proxy")
	file := flag.String("file", "", "strategy .pine file")
	symbol := flag.String("symbol", "BTCUSDT", "Binance symbol")
	interval := flag.String("interval", "4h", "kline interval")
	pages := flag.Int("pages", 3, "pages of 1000 bars")
	cached := flag.String("bars", "", "K-line cache file to run on instead of Binance")
	set := flag.String("set", "", `inputs by title, "title=value;;title=value"`)
	trades := flag.String("trades", "", "write the closed trades to this CSV file")
	signals := flag.String("signals", "", "write every fill to this CSV file")
	from := flag.Int64("from", 0, "trade only from this bar time on (Unix ms)")
	flag.Parse()
	if *file == "" {
		fmt.Fprintln(os.Stderr, "stratcheck: -file is required")
		os.Exit(2)
	}
	src, err := os.ReadFile(*file)
	if err != nil {
		fail(err)
	}
	script, err := pine.Compile(string(src))
	if err != nil {
		fail(err)
	}
	if !script.IsStrategy {
		fail(fmt.Errorf("%s is not a strategy", *file))
	}

	inputs, err := setInputs(script, *set)
	if err != nil {
		fail(err)
	}
	if *cached != "" {
		bars, err := cachedBars(*cached)
		if err != nil {
			fail(err)
		}
		check(script, bars, inputs, *symbol, *interval, *trades, *signals, *from)
		return
	}

	tr := http.DefaultTransport.(*http.Transport).Clone()
	if *proxy {
		tr.Proxy = market.SystemProxy
	}
	b := market.Binance{HTTP: &http.Client{Transport: tr}}
	var bars []market.Bar
	ctx := context.Background()
	for page, end := 1, int64(0); page <= *pages; page++ {
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		got, err := b.Klines(c, *symbol, *interval, end, 1000)
		cancel()
		if err != nil {
			fail(err)
		}
		if len(got) == 0 {
			break
		}
		bars = append(got, bars...)
		end = got[0].T - 1
		if len(got) < 1000 {
			break
		}
	}
	check(script, bars, inputs, *symbol, *interval, *trades, *signals, *from)
}

// setInputs is the script's inputs with those set names given their value.
func setInputs(script *pine.Script, set string) ([]float64, error) {
	inputs := make([]float64, len(script.Inputs))
	for i, in := range script.Inputs {
		inputs[i] = in.Def
	}
	if set == "" {
		return inputs, nil
	}
next:
	for _, one := range strings.Split(set, ";;") {
		title, value, _ := strings.Cut(one, "=")
		v, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return nil, fmt.Errorf("-set %q: %w", one, err)
		}
		for i, in := range script.Inputs {
			if in.Title == title {
				inputs[i] = v
				continue next
			}
		}
		return nil, fmt.Errorf("-set %q: no such input", title)
	}
	return inputs, nil
}

func cachedBars(file string) ([]market.Bar, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var got struct {
		Bars []market.Bar `json:"bars"`
	}
	err = json.Unmarshal(data, &got)
	return got.Bars, err
}

func writeTrades(file string, trades []pine.StrategyTrade) error {
	out, err := os.Create(file)
	if err != nil {
		return err
	}
	defer out.Close()
	w := csv.NewWriter(out)
	w.Write([]string{"side", "qty", "entry_time", "exit_time", "entry", "exit", "fee", "pnl", "equity", "exit_id"})
	num := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
	for _, t := range trades {
		w.Write([]string{strconv.Itoa(t.Side), num(t.Qty), strconv.FormatInt(t.EntryTime, 10), strconv.FormatInt(t.ExitTime, 10),
			num(t.Entry), num(t.Exit), num(t.Fee), num(t.PnL), num(t.CumEquity), t.ExitID})
	}
	w.Flush()
	return w.Error()
}

// writeSignals writes the fills, each with what the script's first plot (its
// stop, in ours) was on the bar before, where the order was made.
func writeSignals(file string, signals []pine.StrategySignal, plots [][]float64) error {
	out, err := os.Create(file)
	if err != nil {
		return err
	}
	defer out.Close()
	w := csv.NewWriter(out)
	w.Write([]string{"time", "kind", "id", "side", "price", "qty", "comment", "plot"})
	num := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
	for _, s := range signals {
		plot := ""
		if len(plots) > 0 && s.Bar > 0 {
			plot = num(plots[0][s.Bar-1])
		}
		w.Write([]string{strconv.FormatInt(s.Time, 10), s.Kind, s.ID, strconv.Itoa(s.Side), num(s.Price), num(s.Qty), s.Comment, plot})
	}
	w.Flush()
	return w.Error()
}

// check runs the script on bars and prints what its backtest came to.
func check(script *pine.Script, bars []market.Bar, inputs []float64, symbol, interval, trades, signals string, from int64) {
	if len(bars) < 300 {
		fail(fmt.Errorf("only %d bars", len(bars)))
	}
	ivms := int64(4 * 3600_000)
	if iv, ok := market.ParseInterval(interval); ok {
		ivms = iv.Ms()
	}
	env := pine.Env{Tick: 0.01, Ticker: symbol, IntervalMs: ivms, Period: interval, Loc: time.UTC, LastClosed: true}
	env.TradeFrom = sort.Search(len(bars), func(i int) bool { return bars[i].T >= from })
	m := script.Run(nil, bars, inputs, 0, env)
	if m.Err != nil {
		fail(m.Err)
	}
	res := m.Strategy
	if res == nil {
		fail(fmt.Errorf("no strategy result"))
	}
	if trades != "" {
		if err := writeTrades(trades, res.Trades); err != nil {
			fail(err)
		}
	}
	if signals != "" {
		if err := writeSignals(signals, res.Signals, m.Plots); err != nil {
			fail(err)
		}
	}
	fmt.Printf("strategy=%s  symbol=%s  interval=%s  bars=%d\n", script.Title, symbol, interval, len(bars))
	fmt.Printf("range=%s .. %s\n", time.UnixMilli(bars[0].T).Format("2006-01-02"), time.UnixMilli(bars[len(bars)-1].T).Format("2006-01-02"))
	fmt.Printf("net=%+.2f%%  equity=%.2f  trades=%d  win=%.1f%%  PF=%.2f  maxDD=%.2f%%  sharpe=%.2f\n",
		res.NetProfitPct, res.Equity, res.TotalTrades, res.WinRate, res.ProfitFactor, res.MaxDrawdownPct, res.SharpeRatio)
	fmt.Printf("signals=%d\n", len(res.Signals))
	fmt.Printf("open side=%d size=%g avg=%g\n", res.PosSide, res.PosSize, res.PosAvgPrice)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "stratcheck:", err)
	os.Exit(1)
}
