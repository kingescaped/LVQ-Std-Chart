package main

import "testing"

// Closing the main window puts all windows away while there is an icon to
// bring them back, and quits where the settings say so.
func TestCloseToTray(t *testing.T) {
	a, tt, opened := windowsApp(t, defaultSettings())
	main := &testWindow{}
	a.mainWindow().os = main
	a.openChartInWindow(a.activeCell())
	if len(opened) != 1 {
		t.Fatalf("%d windows opened", len(opened))
	}
	if a.closesToTray() {
		t.Fatal("puts the windows away with no icon to bring them back")
	}
	openSettings(t, tt, "外观")
	if tt.HasText("关闭窗口时") {
		t.Fatal("a choice that does nothing here")
	}
	click(t, tt, "取消")

	a.trayed = true
	if !a.closesToTray() {
		t.Fatal("closing quits by default")
	}
	hidden := func(want bool) {
		t.Helper()
		if main.hidden != want {
			t.Fatalf("main window hidden: %v", main.hidden)
		}
		for key, w := range opened {
			if w.hidden != want || w.closed {
				t.Fatalf("window %s hidden: %v, closed: %v", key, w.hidden, w.closed)
			}
		}
	}
	a.putAway()
	hidden(true)
	a.bringBack()
	hidden(false)

	choose := func(way, done string) {
		openSettings(t, tt, "外观")
		click(t, tt, "关闭窗口时")
		click(t, tt, way)
		click(t, tt, done)
	}
	choose("退出程序", "取消")
	if !a.closesToTray() {
		t.Fatal("cancelling the settings keeps the choice")
	}
	choose("退出程序", "确认")
	if a.closesToTray() {
		t.Fatal("closing does not quit though chosen")
	}
	choose("收进右下角托盘，继续运行", "确认")
	a.quitting = true
	if a.closesToTray() {
		t.Fatal("a quit is held up")
	}
}
