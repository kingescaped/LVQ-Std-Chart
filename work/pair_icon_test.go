package main

import (
	"image/color"
	"testing"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestBrokerIcons(t *testing.T) {
	a := testApp()
	pair := func(base, quote string) iconSpec { return iconSpec{kind: iconPair, key: base, fallback: quote} }
	for sym, want := range map[string]iconSpec{
		"EXNESS:XAUUSD": pair("XAU", "USD"), "EXNESS:XAUUSDm": pair("XAU", "USD"), "MT5:XAUUSD.r": pair("XAU", "USD"), "Oanda:XAU_USD": pair("XAU", "USD"),
		"EXNESS:BTCUSD": pair("BTC", "USD"), "EXNESS:EURJPY": pair("EUR", "JPY"), "Biquote:GBPUSD": pair("GBP", "USD"),
		"EXNESS:USOIL": pair("OIL", "USD"), "EXNESS:UKOIL": pair("OIL", "GBP"),
		"EXNESS:SOLUSD":   {kind: iconLogo, key: "SOL", fallback: "SOL"},
		"EXNESS:US30":     {kind: iconBadge, text: "30", color: "#1e3a8a"},
		"Oanda:SUGAR_USD": {kind: iconLetter, key: "SUGAR"},
	} {
		if got := a.iconSpec(sym); got != want {
			t.Errorf("%s has %+v, want %+v", sym, got, want)
		}
	}
	for _, sym := range []string{"BTCUSDT", "XAUUSDT.P", "EXNESS:AAPL", "EXNESS:BTCXAU"} {
		if got, ok := brokerIcon(sym); ok {
			t.Errorf("%s is drawn as a broker's pair: %+v", sym, got)
		}
	}
}

// Every mark draws in full, and shows in front of its currency's flag.
func TestPairMarks(t *testing.T) {
	for code := range pairMarks {
		s := pairSVG(code, "JPY")
		if bad := s.Unsupported(); len(bad) > 0 {
			t.Errorf("%s is drawn with %v, which does not show", code, bad)
		}
		img := s.Image(100, 100, color.White)
		if img.RGBAAt(36, 36).A != 255 || img.RGBAAt(80, 80).A != 255 || img.RGBAAt(98, 2).A != 0 {
			t.Errorf("%s: its two discs are not where they should be", code)
		}
	}
	if img := pairSVG("XAU", "JPY").Image(100, 100, color.White); !near8(img.RGBAAt(74, 74), mygostyle.Hex("#d80027"), 2) {
		t.Errorf("the yen's sun behind gold is %v", img.RGBAAt(74, 74))
	}
}

func TestPairIconsInTheWatchlist(t *testing.T) {
	a := testApp()
	a.set.Watch = []string{"EXNESS:XAUUSD", "EXNESS:BTCUSD", "EXNESS:EURUSD", "EXNESS:USDJPY", "EXNESS:USOIL"}
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	bitcoin := func(p color.RGBA) bool { return near8(p, mygostyle.Hex("#f7931a"), 6) }
	if n := countPixels(tt.Image(), ui.Rect{X: 1320 - watchW, Y: topChrome, W: watchW, H: 700}, bitcoin); n < 60 {
		t.Errorf("%d pixels of Bitcoin's orange in the watchlist", n)
	}
	shot(t, tt, "pair-icons")
}
