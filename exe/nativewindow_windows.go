//go:build windows

package main

import "github.com/jchv/go-webview2"

func openNativeWindow() bool {
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  "BoltDM — Download Manager",
			Width:  900,
			Height: 640,
			Center: true,
		},
	})
	if w == nil {
		return false
	}
	defer w.Destroy()
	w.SetSize(900, 640, webview2.HintFixed)
	w.Navigate(uiURL)
	w.Run()
	return true
}
