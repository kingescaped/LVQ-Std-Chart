package main

// Closing the main window on Windows puts the program into the notification
// area, by the clock: the charts go on and the strategies go on trading. The
// icon brings the windows back, and its menu quits.

import (
	_ "embed"
	"runtime"

	"github.com/egoist/mygo"

	"candle/lang"
)

//go:embed assets/icon.png
var trayIcon []byte

// quitArg on the command line has the program already running quit, as an
// installer needs: closing its window only puts it away.
const quitArg = "--quit"

const (
	closeToTray = "tray"
	closeQuits  = "quit"
)

var closeWays = []option{{closeToTray, "收进右下角托盘，继续运行"}, {closeQuits, "退出程序"}}

// closesToTray is whether closing the main window only puts it away.
func (a *application) closesToTray() bool {
	return a.trayed && !a.quitting && !a.set.CloseQuits
}

// putAway hides every window, and bringBack shows them, the main one in front.
func (a *application) putAway() {
	for _, w := range a.osWindows() {
		w.Hide()
	}
}

func (a *application) bringBack() {
	for _, w := range a.osWindows() {
		w.Show()
	}
}

// osWindows are the windows open, the main one last.
func (a *application) osWindows() (out []osWindow) {
	for _, p := range a.panels {
		out = append(out, p.os)
	}
	for _, w := range a.windows[1:] {
		out = append(out, w.os)
	}
	return append(out, a.mainWindow().os)
}

// setTray puts the icon into the notification area. Without one, closing
// quits: nothing would bring the windows back.
func (a *application) setTray() {
	if runtime.GOOS != "windows" {
		return
	}
	tray, err := mygo.NewTray(mygo.TrayOptions{ID: "main", Icon: trayIcon, ToolTip: "LVQ Std Chart", Menu: a.trayMenu()})
	if err != nil {
		return
	}
	a.trayed = true
	tray.OnClick(func() { a.post(a.bringBack) })
	mygo.App.OnLocaleChanged(func(string) { tray.SetMenu(a.trayMenu()) })
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { tray.Destroy() })
}

func (a *application) trayMenu() *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: lang.T("打开 LVQ Std Chart"), Click: func(*mygo.MenuItem, *mygo.Window) { a.post(a.bringBack) }},
		mygo.Separator(),
		{Label: lang.T("退出 LVQ Std Chart"), Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
	})
}
