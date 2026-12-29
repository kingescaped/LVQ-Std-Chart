package main

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
)

// A broker's pair, as Exness's XAUUSD or Oanda's EUR_USD, wears two discs: what
// is traded in front, what it is priced in behind it. The discs are drawn
// here, so they show offline and at any size.

// pairMarks are the discs' pictures by code, each on a 100×100 square the
// disc is cut from.
var pairMarks = map[string]string{
	"XAU": ingots("#ffd75e", "#c98500", "#fff6d6", "#ffe9a3"),
	"XAG": ingots("#b9c4d2", "#5f6f84", "#ffffff", "#dfe6ee"),
	"XPT": ingots("#9fb8c8", "#3d5a73", "#f3f8fb", "#cfdde7"),
	"XPD": ingots("#c9b8a8", "#75604f", "#fbf6f1", "#e6d8ca"),
	"XCU": ingots("#f0a071", "#9c4a1f", "#ffeadd", "#fbc9a9"),
	"XAL": ingots("#c2c8cf", "#7b858f", "#ffffff", "#e3e7eb"),
	"XNI": ingots("#a9c2b4", "#4c6b5b", "#f2f8f5", "#cfdfd6"),
	"XPB": ingots("#8f97ab", "#3d4357", "#eceef4", "#c2c7d5"),
	"XZN": ingots("#a5b4dc", "#4a5a8c", "#f1f4fc", "#ccd6f0"),

	"OIL": `<rect width="100" height="100" fill="#1f2937"/><path d="M50 18C62 36 72 48 72 61a22 22 0 0 1-44 0C28 48 38 36 50 18Z" fill="#f8fafc"/><path d="M38 60a12.5 12.5 0 0 0 12 13" fill="none" stroke="#94a3b8" stroke-width="5" stroke-linecap="round"/>`,
	"XNG": `<rect width="100" height="100" fill="#0e7490"/><path d="M52 16c4 16 22 24 22 44a24 24 0 0 1-48 0c0-11 6-17 11-24 1 7 4 10 8 11 3-10 1-20 7-31Z" fill="#fff"/><path d="M51 54c2 7 9 9 9 17a10 10 0 0 1-20 0c0-7 7-10 11-17Z" fill="#22b8cf"/>`,

	"BTC": `<rect width="100" height="100" fill="#fff"/><path transform="scale(4.1667)" fill="#f7931a" d="M23.638 14.904c-1.602 6.43-8.113 10.34-14.542 8.736C2.67 22.05-1.244 15.525.362 9.105 1.962 2.67 8.475-1.243 14.9.358c6.43 1.605 10.342 8.115 8.738 14.548v-.002zm-6.35-4.613c.24-1.59-.974-2.45-2.64-3.03l.54-2.153-1.315-.33-.525 2.107c-.345-.087-.705-.167-1.064-.25l.526-2.127-1.32-.33-.54 2.165c-.285-.067-.565-.132-.84-.2l-1.815-.45-.35 1.407s.975.225.955.236c.535.136.63.486.615.766l-1.477 5.92c-.075.166-.24.406-.614.314.015.02-.96-.24-.96-.24l-.66 1.51 1.71.426.93.242-.54 2.19 1.32.327.54-2.17c.36.1.705.19 1.05.273l-.51 2.154 1.32.33.545-2.19c2.24.427 3.93.257 4.64-1.774.57-1.637-.03-2.58-1.217-3.196.854-.193 1.5-.76 1.68-1.93h.01zm-3.01 4.22c-.404 1.64-3.157.75-4.05.53l.72-2.9c.896.23 3.757.67 3.33 2.37zm.41-4.24c-.37 1.49-2.662.735-3.405.55l.654-2.64c.744.18 3.137.524 2.75 2.084v.006z"/>`,
	"ETH": `<rect width="100" height="100" fill="#627eea"/><path d="M50 12 26 51l24-11Z" fill="#fff" fill-opacity=".75"/><path d="M50 12 74 51 50 40Z" fill="#fff" fill-opacity=".5"/><path d="M26 51 50 40v25Z" fill="#fff"/><path d="M74 51 50 40v25Z" fill="#fff" fill-opacity=".75"/><path d="M26 57 50 71v18Z" fill="#fff" fill-opacity=".8"/><path d="M74 57 50 71v18Z" fill="#fff" fill-opacity=".5"/>`,
	"LTC": `<rect width="100" height="100" fill="#345d9d"/><path d="M44 18h15L51 47l10-4-3 10-10 4-4 14h28l-3 11H27l6-21-8 3 3-10 8-3Z" fill="#fff"/>`,

	"USD": usFlag(),
	"EUR": `<rect width="100" height="100" fill="#1e4bb8"/>` + starRing(12, 30, 7, "#ffd83d"),
	"GBP": unionJack,
	"JPY": `<rect width="100" height="100" fill="#fff"/><circle cx="50" cy="50" r="24" fill="#d80027"/>`,
	"CHF": `<rect width="100" height="100" fill="#d80027"/><path d="M41 22h18v19h19v18H59v19H41V59H22V41h19Z" fill="#fff"/>`,
	"CAD": `<rect width="100" height="100" fill="#fff"/><path d="M0 0h25v100H0ZM75 0h25v100H75Z" fill="#d80027"/><path d="M50 24l5 10 6-3-2 14 7-7 2 5 8-1-3 7 4 3-14 11 1 5-12-2v12h-4V66l-12 2 1-5-14-11 4-3-3-7 8 1 2-5 7 7-2-14 6 3Z" fill="#d80027"/>`,
	"AUD": southern("#fff", 9),
	"NZD": southern("#e0162b", 6),
	"CNH": chinaFlag, "CNY": chinaFlag,
	"HKD": `<rect width="100" height="100" fill="#d80027"/>` + petals(),
	"SGD": `<rect width="100" height="100" fill="#fff"/><path d="M0 0h100v50H0Z" fill="#d80027"/><circle cx="36" cy="29" r="14" fill="#fff"/><circle cx="42" cy="29" r="13" fill="#d80027"/>` + star(52, 20, 4, "#fff") + star(45, 27, 4, "#fff") + star(59, 27, 4, "#fff") + star(48, 36, 4, "#fff") + star(56, 36, 4, "#fff"),
	"SEK": cross("#0a5cad", "#ffcd00", ""),
	"NOK": cross("#d80027", "#fff", "#0b2f73"),
	"DKK": cross("#d0142c", "#fff", ""),
	"PLN": `<rect width="100" height="100" fill="#fff"/><path d="M0 50h100v50H0Z" fill="#dc143c"/>`,
	"HUF": bands("#cd2a3e", "#fff", "#436f4d"),
	"CZK": `<rect width="100" height="100" fill="#fff"/><path d="M0 50h100v50H0Z" fill="#d7141a"/><path d="M0 0 50 50 0 100Z" fill="#11457e"/>`,
	"TRY": `<rect width="100" height="100" fill="#d80027"/><circle cx="43" cy="50" r="23" fill="#fff"/><circle cx="49" cy="50" r="18" fill="#d80027"/>` + star(68, 50, 10, "#fff"),
	"ZAR": `<rect width="100" height="100" fill="#fff"/><path d="M0 0h100v34H0Z" fill="#de3831"/><path d="M0 66h100v34H0Z" fill="#002395"/><path d="M0 0 42 42h58v16H42L0 100Z" fill="#007a4d"/><path d="M0 14 36 50 0 86Z" fill="#ffb612"/><path d="M0 24 26 50 0 76Z" fill="#111"/>`,
	"MXN": `<rect width="100" height="100" fill="#fff"/><path d="M0 0h33v100H0Z" fill="#006847"/><path d="M67 0h33v100H67Z" fill="#ce1126"/><circle cx="50" cy="50" r="10" fill="none" stroke="#7a4f1d" stroke-width="5"/>`,
	"THB": `<rect width="100" height="100" fill="#fff"/><path d="M0 0h100v17H0ZM0 83h100v17H0Z" fill="#d80027"/><path d="M0 34h100v32H0Z" fill="#2d2a4a"/>`,
	"VND": `<rect width="100" height="100" fill="#da251d"/>` + star(50, 52, 29, "#ffde00"),
	"IDR": `<rect width="100" height="100" fill="#fff"/><path d="M0 0h100v50H0Z" fill="#d80027"/>`,
}

// ingots are three bars of a metal on a disc shading from one color to
// another.
func ingots(from, to, front, top string) string {
	bar := func(x, y int) string {
		return fmt.Sprintf(`<path d="M%d %dh20l5 7H%dZ" fill="%s"/><path d="M%d %dh30l5 16H%dZ" fill="%s"/>`, x+8, y, x+3, top, x+3, y+8, x-2, front)
	}
	return `<defs><linearGradient id="metal" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="` + from + `"/><stop offset="1" stop-color="` + to + `"/></linearGradient></defs>` +
		`<rect width="100" height="100" fill="url(#metal)"/>` + bar(32, 24) + bar(12, 51) + bar(52, 51)
}

// star is a five-pointed star, one point up.
func star(cx, cy, r float64, fill string) string {
	var b strings.Builder
	for i := range 10 {
		d := r
		if i%2 == 1 {
			d = r * 0.4
		}
		sin, cos := math.Sincos(float64(i) * math.Pi / 5)
		fmt.Fprintf(&b, "%.1f,%.1f ", cx+d*sin, cy-d*cos)
	}
	return `<polygon points="` + strings.TrimSpace(b.String()) + `" fill="` + fill + `"/>`
}

func starRing(n int, ring, r float64, fill string) string {
	var b strings.Builder
	for i := range n {
		sin, cos := math.Sincos(float64(i) / float64(n) * 2 * math.Pi)
		b.WriteString(star(50+ring*sin, 50-ring*cos, r, fill))
	}
	return b.String()
}

func petals() string {
	var b strings.Builder
	for i := range 5 {
		fmt.Fprintf(&b, `<ellipse cx="50" cy="33" rx="9" ry="15" fill="#fff" transform="rotate(%d 50 50)"/>`, i*72)
	}
	return b.String()
}

func bands(top, middle, bottom string) string {
	return `<rect width="100" height="34" fill="` + top + `"/><rect y="33" width="100" height="34" fill="` + middle + `"/><rect y="67" width="100" height="33" fill="` + bottom + `"/>`
}

// cross is a Nordic flag, with a second cross inside the first when inner is
// a color.
func cross(field, outer, inner string) string {
	s := `<rect width="100" height="100" fill="` + field + `"/><path d="M28 0h20v40h52v20H48v40H28V60H0V40h28Z" fill="` + outer + `"/>`
	if inner != "" {
		s += `<path d="M33 0h10v45h57v10H43v45H33V55H0V45h33Z" fill="` + inner + `"/>`
	}
	return s
}

func usFlag() string {
	var b strings.Builder
	b.WriteString(`<rect width="100" height="100" fill="#fff"/>`)
	for y := 0; y < 100; y += 22 {
		fmt.Fprintf(&b, `<rect y="%d" width="100" height="11" fill="#d80027"/>`, y)
	}
	b.WriteString(`<rect width="52" height="55" fill="#1a47b8"/>`)
	for _, p := range [][2]float64{{36, 12}, {20, 26}, {40, 28}, {12, 43}, {27, 43}, {42, 43}} {
		b.WriteString(star(p[0], p[1], 7, "#fff"))
	}
	return b.String()
}

const unionJack = `<rect width="100" height="100" fill="#0a2f87"/><path d="M0 0 100 100M100 0 0 100" stroke="#fff" stroke-width="18"/><path d="M0 0 100 100M100 0 0 100" stroke="#d80027" stroke-width="7"/><path d="M50 0v100M0 50h100" stroke="#fff" stroke-width="30"/><path d="M50 0v100M0 50h100" stroke="#d80027" stroke-width="17"/>`

var chinaFlag = `<rect width="100" height="100" fill="#de2910"/>` + star(36, 46, 20, "#ffde00") + star(62, 24, 7, "#ffde00") + star(73, 38, 7, "#ffde00") + star(73, 56, 7, "#ffde00") + star(62, 70, 7, "#ffde00")

// southern is the flag of a country under the Southern Cross: the Union Jack
// in its corner, and the stars.
func southern(ink string, r float64) string {
	s := `<rect width="100" height="100" fill="#0a2f87"/><g transform="scale(.5)">` + unionJack + `</g>`
	for _, p := range [][2]float64{{74, 22}, {61, 44}, {87, 40}, {74, 74}} {
		if ink != "#fff" {
			s += star(p[0], p[1], r+4, "#fff")
		}
		s += star(p[0], p[1], r, ink)
	}
	if ink == "#fff" {
		s += star(30, 74, 13, ink)
	}
	return s
}

// pairSources are the brokers whose symbols spell a pair out.
var pairSources = []string{"EXNESS:", "Oanda:", "Biquote:", "MT5:"}

// brokerCode is what sym trades at a broker, without what brokers write
// into and after it: "XAUUSD" of EXNESS:XAUUSDm, Oanda:XAU_USD and
// MT5:XAUUSD.r. "" on another market.
func brokerCode(sym string) string {
	for _, p := range pairSources {
		code, ok := strings.CutPrefix(sym, p)
		if !ok {
			continue
		}
		code = strings.NewReplacer("_", "", "/", "").Replace(code)
		if i := strings.IndexFunc(code, func(r rune) bool { return (r < 'A' || r > 'Z') && (r < '0' || r > '9') }); i >= 0 {
			code = code[:i]
		}
		return code
	}
	return ""
}

// pairNames are the pairs whose code is not the one of its two marks.
var pairNames = map[string][2]string{
	"USOIL": {"OIL", "USD"}, "UKOIL": {"OIL", "GBP"}, "XTIUSD": {"OIL", "USD"}, "XBRUSD": {"OIL", "GBP"},
	"WTICOUSD": {"OIL", "USD"}, "BCOUSD": {"OIL", "GBP"}, "NATGASUSD": {"XNG", "USD"},
}

// pairOf splits a broker's code into what it trades and what that is priced
// in; ok when the price's side is a currency with a flag here.
func pairOf(code string) (base, quote string, ok bool) {
	if p, ok := pairNames[code]; ok {
		return p[0], p[1], true
	}
	if len(code) < 6 {
		return "", "", false
	}
	base, quote = code[:len(code)-3], code[len(code)-3:]
	return base, quote, isFlag(quote)
}

// isFlag reports whether code is a currency with a flag, not a metal, an
// energy or a coin.
func isFlag(code string) bool {
	switch code {
	case "OIL", "BTC", "ETH", "LTC":
		return false
	}
	return pairMarks[code] != "" && code[0] != 'X'
}

var pairSVGs = map[string]*ui.SVG{}

// pairSVG is base's disc in front of quote's, which is cut away around it.
func pairSVG(base, quote string) *ui.SVG {
	key := base + quote
	if s := pairSVGs[key]; s != nil {
		return s
	}
	disc := func(id, body string, at, r float64, mask string) string {
		return fmt.Sprintf(`<g%s><clipPath id="%s"><circle cx="%g" cy="%g" r="%g"/></clipPath><g clip-path="url(#%s)"><g transform="translate(%g %g) scale(%g)">%s</g></g>`+
			`<circle cx="%g" cy="%g" r="%g" fill="none" stroke="#000" stroke-opacity=".14" stroke-width="2"/></g>`,
			mask, id, at, at, r, id, at-r, at-r, r/50, body, at, at, r-1)
	}
	s := ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><mask id="cut"><rect width="100" height="100" fill="#fff"/><circle cx="36" cy="36" r="41" fill="#000"/></mask>` +
		disc("quote", pairMarks[quote], 68, 32, ` mask="url(#cut)"`) + disc("base", pairMarks[base], 36, 36, "") + `</svg>`))
	pairSVGs[key] = s
	return s
}

// brokerIcon is how a broker's symbol is drawn: a pair's two discs, a coin's
// picture when it has no disc here, or an index's badge.
func brokerIcon(sym string) (iconSpec, bool) {
	code := brokerCode(sym)
	if code == "" {
		return iconSpec{}, false
	}
	if b, ok := brokerBadges[code]; ok {
		return iconSpec{kind: iconBadge, text: b.text, color: b.color}, true
	}
	base, quote, ok := pairOf(code)
	switch {
	case !ok:
		return iconSpec{}, false
	case crops[base]:
		return iconSpec{kind: iconLetter, key: base}, true
	case pairMarks[base] != "":
		return iconSpec{kind: iconPair, key: base, fallback: quote}, true
	}
	return iconSpec{kind: iconLogo, key: iconCoin(base), fallback: base}, true
}

// crops are the commodities whose code a coin has too.
var crops = map[string]bool{"SUGAR": true, "CORN": true, "WHEAT": true, "SOYBN": true}

// brokerBadges are the brokers' indices, as the futures on them.
var brokerBadges = map[string]badge{
	"US30": badges["CME:YM"], "US30USD": badges["CME:YM"], "US500": badges["CME:ES"], "SPX500USD": badges["CME:ES"],
	"USTEC": badges["CME:NQ"], "NAS100": badges["CME:NQ"], "NAS100USD": badges["CME:NQ"], "US2000USD": badges["CME:RTY"],
	"DE30": perpBadges["GER40"], "DE40": perpBadges["GER40"], "DE30EUR": perpBadges["GER40"], "UK100": perpBadges["UK100"], "UK100GBP": perpBadges["UK100"],
	"JP225": perpBadges["JPN225"], "JP225USD": perpBadges["JPN225"], "HK50": perpBadges["HK50"], "HK33HKD": perpBadges["HK50"],
	"AUS200": perpBadges["AUS200"], "AU200AUD": perpBadges["AUS200"],
}
