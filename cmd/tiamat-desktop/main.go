//go:build windows

package main

import (
	"context"
	"flag"
	"log"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"

	"tiamat-harness/internal/app"
)

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	dwmapi               = windows.NewLazySystemDLL("dwmapi.dll")
	kernel32             = windows.NewLazySystemDLL("kernel32.dll")
	procLoadImageW       = user32.NewProc("LoadImageW")
	procSendMsgW         = user32.NewProc("SendMessageW")
	procPostMsgW         = user32.NewProc("PostMessageW")
	procGetWindowLongPtr = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtr = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProcW  = user32.NewProc("CallWindowProcW")
	procSetWindowPos     = user32.NewProc("SetWindowPos")
	procShowWindow       = user32.NewProc("ShowWindow")
	procIsZoomed         = user32.NewProc("IsZoomed")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
	procReleaseCapture   = user32.NewProc("ReleaseCapture")
	procDwmSetWinAttr    = dwmapi.NewProc("DwmSetWindowAttribute")
	procDwmExtendFrame   = dwmapi.NewProc("DwmExtendFrameIntoClientArea")
	procGetModH          = kernel32.NewProc("GetModuleHandleW")
)

const (
	imageIcon         = 1
	lrDefault         = 0x00000040
	wmSetIcon         = 0x0080
	wmClose           = 0x0010
	wmNCCalcSize      = 0x0083
	wmNCLBtnDown      = 0x00A1
	htCaption         = 2
	iconSmall         = 0
	iconBig           = 1
	iconResID         = 1
	gwlStyle          = ^uintptr(15) // -16
	gwlpWndProc       = ^uintptr(3)  // -4
	wsCaption         = 0x00C00000
	wsThickFrame      = 0x00040000
	wsMinimizeBox     = 0x00020000
	wsMaximizeBox     = 0x00010000
	swpNoMove         = 0x0002
	swpNoSize         = 0x0001
	swpNoZOrder       = 0x0004
	swpFrameChg       = 0x0020
	swMinimize        = 6
	swMaximize        = 3
	swRestore         = 9
	smCXFrame         = 32
	smCYFrame         = 33
	smCXPaddedBorder  = 92
	dwmwaCorner       = 33
	dwmwcpRound       = 2
)

type rect struct {
	Left, Top, Right, Bottom int32
}

type ncCalcSizeParams struct {
	Rgrc [3]rect
	Lppos uintptr
}

type margins struct {
	Left, Right, Top, Bottom int32
}

var origWndProc uintptr

//go:nosplit
func ncCalcParamsFromLParam(lParam uintptr) *ncCalcSizeParams {
	// Win32 WM_NCCALCSIZE passes a native OS-allocated pointer in lParam (outside Go's GC heap).
	return *(**ncCalcSizeParams)(unsafe.Pointer(&lParam))
}

func customWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	if msg == wmNCCalcSize && wParam != 0 {
		// Returning 0 removes the default ~6px white non-client top border completely.
		// When maximized, inset the client rect by the OS frame thickness so content doesn't clip off-screen.
		zoomed, _, _ := procIsZoomed.Call(hwnd)
		if zoomed != 0 && lParam != 0 {
			params := ncCalcParamsFromLParam(lParam)
			cxFrame, _, _ := procGetSystemMetrics.Call(smCXFrame)
			cyFrame, _, _ := procGetSystemMetrics.Call(smCYFrame)
			pad, _, _ := procGetSystemMetrics.Call(smCXPaddedBorder)
			insetX := int32(cxFrame + pad)
			insetY := int32(cyFrame + pad)
			params.Rgrc[0].Left += insetX
			params.Rgrc[0].Right -= insetX
			params.Rgrc[0].Top += insetY
			params.Rgrc[0].Bottom -= insetY
		}
		return 0
	}
	ret, _, _ := procCallWindowProcW.Call(origWndProc, hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func applyFramelessAndIcon(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	// Embed taskbar & Alt-Tab icon from .syso resource
	hInst, _, _ := procGetModH.Call(0)
	hIconBig, _, _ := procLoadImageW.Call(hInst, uintptr(iconResID), imageIcon, 32, 32, lrDefault)
	hIconSmall, _, _ := procLoadImageW.Call(hInst, uintptr(iconResID), imageIcon, 16, 16, lrDefault)
	if hIconBig != 0 {
		procSendMsgW.Call(hwnd, wmSetIcon, iconBig, hIconBig)
	}
	if hIconSmall != 0 {
		procSendMsgW.Call(hwnd, wmSetIcon, iconSmall, hIconSmall)
	}

	// Subclass WndProc to handle WM_NCCALCSIZE (eliminates the white top bar)
	cb := syscall.NewCallback(customWndProc)
	origWndProc, _, _ = procSetWindowLongPtr.Call(hwnd, gwlpWndProc, cb)

	// Keep WS_THICKFRAME + Min/Max for native snap, resize & animations, remove default caption
	style, _, _ := procGetWindowLongPtr.Call(hwnd, gwlStyle)
	style &^= wsCaption
	style |= wsThickFrame | wsMinimizeBox | wsMaximizeBox
	procSetWindowLongPtr.Call(hwnd, gwlStyle, style)

	// Restore crisp DWM window shadow & Windows 11 rounded corners
	m := margins{Left: 0, Right: 0, Top: 0, Bottom: 1}
	procDwmExtendFrame.Call(hwnd, uintptr(unsafe.Pointer(&m)))
	pref := uint32(dwmwcpRound)
	procDwmSetWinAttr.Call(hwnd, dwmwaCorner, uintptr(unsafe.Pointer(&pref)), unsafe.Sizeof(pref))

	procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoZOrder|swpFrameChg)
}

func main() {
	homeFlag := flag.String("home", "", "Path to Tiamat workspace directory (defaults to ~/.tiamat)")
	hostFlag := flag.String("host", "", "HTTP listen host override")
	portFlag := flag.Int("port", 0, "HTTP listen port override")
	debugFlag := flag.Bool("debug", false, "Enable WebView2 developer tools")
	flag.Parse()

	rt, err := app.Start(app.Options{
		HomeDir:            *homeFlag,
		Host:               *hostFlag,
		Port:               *portFlag,
		FallbackPort:       true,
		EnableDesktopToken: true,
	})
	if err != nil {
		log.Fatalf("start tiamat harness: %v", err)
	}

	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     *debugFlag,
		AutoFocus: true,
		DataPath:  filepath.Join(rt.Config.HomeDir, "webview2"),
		WindowOptions: webview2.WindowOptions{
			Title:  "Tiamat Harness",
			Width:  1280,
			Height: 840,
			IconId: iconResID,
			Center: true,
		},
	})
	if w == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = rt.Shutdown(ctx)
		cancel()
		log.Fatal("failed to initialize WebView2 window (ensure Microsoft Edge WebView2 Runtime is installed)")
	}
	defer w.Destroy()

	hwnd := uintptr(unsafe.Pointer(w.Window()))
	applyFramelessAndIcon(hwnd)

	w.Init("window.__tiamatDesktop = true;")
	_ = w.Bind("tiamatStartDrag", func() {
		w.Dispatch(func() {
			procReleaseCapture.Call()
			procSendMsgW.Call(hwnd, wmNCLBtnDown, htCaption, 0)
		})
	})
	_ = w.Bind("tiamatMinimize", func() {
		w.Dispatch(func() {
			procShowWindow.Call(hwnd, swMinimize)
		})
	})
	_ = w.Bind("tiamatToggleMaximize", func() {
		w.Dispatch(func() {
			zoomed, _, _ := procIsZoomed.Call(hwnd)
			if zoomed != 0 {
				procShowWindow.Call(hwnd, swRestore)
			} else {
				procShowWindow.Call(hwnd, swMaximize)
			}
		})
	})
	_ = w.Bind("tiamatClose", func() {
		w.Dispatch(func() {
			procPostMsgW.Call(hwnd, wmClose, 0, 0)
		})
	})
	_ = w.Bind("tiamatOpenExternal", func(rawURL string) {
		u, err := url.Parse(strings.TrimSpace(rawURL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return
		}
		h := strings.ToLower(u.Hostname())
		if h != "127.0.0.1" && h != "localhost" && h != "::1" {
			return
		}
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", u.String()).Start()
	})

	w.SetSize(1280, 840, webview2.HintNone)
	w.Navigate(rt.DesktopURL)
	w.Run()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = rt.Shutdown(ctx)
}
