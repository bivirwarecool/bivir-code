//go:build windows

package desktop

import (
	"encoding/binary"
	"errors"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32             = windows.NewLazySystemDLL("shell32.dll")
	user32              = windows.NewLazySystemDLL("user32.dll")
	dwmapi              = windows.NewLazySystemDLL("dwmapi.dll")
	procShellExecuteW   = shell32.NewProc("ShellExecuteW")
	procMessageBoxW     = user32.NewProc("MessageBoxW")
	procGetWindowLong   = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLong   = user32.NewProc("SetWindowLongPtrW")
	procSetLayeredAttrs = user32.NewProc("SetLayeredWindowAttributes")
	procShowWindow      = user32.NewProc("ShowWindow")
	procIsZoomed        = user32.NewProc("IsZoomed")
	procPostMessageW    = user32.NewProc("PostMessageW")
	procReleaseCapture  = user32.NewProc("ReleaseCapture")
	procSendMessageW    = user32.NewProc("SendMessageW")
	procSetWindowPos    = user32.NewProc("SetWindowPos")
	procDwmSetAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
	procCallWindowProc  = user32.NewProc("CallWindowProcW")
	procMonitorFromWin  = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfo  = user32.NewProc("GetMonitorInfoW")

	procCreateIconFromRes = user32.NewProc("CreateIconFromResourceEx")
	procGetSystemMetrics  = user32.NewProc("GetSystemMetrics")
	procSetClassLongPtr   = user32.NewProc("SetClassLongPtrW")
)

const (
	winGWLStyle      = ^uintptr(15) // -16
	winGWLExStyle    = ^uintptr(19) // -20
	winGWLPWndProc   = ^uintptr(3)  // -4
	winWSMaximizeBox = 0x00010000
	winWSMinimizeBox = 0x00020000
	winWSSysMenu     = 0x00080000
	winWSThickFrame  = 0x00040000
	winWSCaption     = 0x00C00000
	winWSPopup       = 0x80000000
	winWSExLayered   = 0x00080000
)

type winRect struct {
	Left, Top, Right, Bottom int32
}

type winMonitorInfo struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	DwFlags   uint32
}

var (
	chromeOrigProc      uintptr
	chromeFixingMax     bool
	customChromeWndProc = syscall.NewCallback(customWndProc)
)

func workAreaFor(hwnd uintptr) (winRect, bool) {
	mon, _, _ := procMonitorFromWin.Call(hwnd, 2) // MONITOR_DEFAULTTONEAREST
	if mon == 0 {
		return winRect{}, false
	}
	mi := winMonitorInfo{CbSize: uint32(unsafe.Sizeof(winMonitorInfo{}))}
	ok, _, _ := procGetMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&mi)))
	if ok == 0 {
		return winRect{}, false
	}
	return mi.RcWork, true
}

// fitMaximizedToWorkArea keeps a maximized frameless window inside the monitor
// work area (without the invisible resize frame overflowing under the taskbar).
func fitMaximizedToWorkArea(hwnd uintptr) {
	if chromeFixingMax {
		return
	}
	wr, ok := workAreaFor(hwnd)
	if !ok {
		return
	}
	chromeFixingMax = true
	w := uintptr(wr.Right - wr.Left)
	h := uintptr(wr.Bottom - wr.Top)
	// SWP_NOZORDER|SWP_NOACTIVATE|SWP_FRAMECHANGED
	_, _, _ = procSetWindowPos.Call(hwnd, 0, uintptr(wr.Left), uintptr(wr.Top), w, h, 0x0004|0x0010|0x0020)
	chromeFixingMax = false
}

// customWndProc extends the WebView window procedure: it removes the native
// non-client frame (the thin white strip and resize border drawn by DWM) while
// keeping WS_THICKFRAME for rounded corners/shadow, and fits maximized windows
// to the work area.
func customWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case 0x0083: // WM_NCCALCSIZE
		// Let the client area cover the whole window rectangle.
		return 0
	case 0x0005: // WM_SIZE
		var r uintptr
		if chromeOrigProc != 0 {
			r, _, _ = procCallWindowProc.Call(chromeOrigProc, hwnd, msg, wp, lp)
		}
		if wp == 2 { // SIZE_MAXIMIZED
			fitMaximizedToWorkArea(hwnd)
		}
		return r
	}
	if chromeOrigProc != 0 {
		r, _, _ := procCallWindowProc.Call(chromeOrigProc, hwnd, msg, wp, lp)
		return r
	}
	return 0
}

type iconEntry struct {
	w, h   int
	size   uint32
	offset uint32
}

func systemMetric(index, fallback int) int {
	r, _, _ := procGetSystemMetrics.Call(uintptr(index))
	if int32(r) <= 0 {
		return fallback
	}
	return int(int32(r))
}

// ApplyWindowIcon sets the window, taskbar and Alt-Tab icon from the embedded
// multi-size .ico. The same icon is also linked into bivir.exe as a resource.
func ApplyWindowIcon(hwnd uintptr) {
	if hwnd == 0 || len(iconICO) < 6 {
		return
	}
	if binary.LittleEndian.Uint16(iconICO[0:2]) != 0 || binary.LittleEndian.Uint16(iconICO[2:4]) != 1 {
		return
	}
	count := int(binary.LittleEndian.Uint16(iconICO[4:6]))
	entries := make([]iconEntry, 0, count)
	for i := 0; i < count; i++ {
		off := 6 + i*16
		if off+16 > len(iconICO) {
			break
		}
		w := int(iconICO[off])
		if w == 0 {
			w = 256
		}
		size := binary.LittleEndian.Uint32(iconICO[off+8 : off+12])
		dataOff := binary.LittleEndian.Uint32(iconICO[off+12 : off+16])
		if size == 0 || int(dataOff)+int(size) > len(iconICO) {
			continue
		}
		entries = append(entries, iconEntry{w: w, h: w, size: size, offset: dataOff})
	}
	if len(entries) == 0 {
		return
	}
	makeIcon := func(desired int) uintptr {
		best := entries[len(entries)-1]
		bestDiff := int(^uint(0) >> 1)
		for _, e := range entries {
			diff := e.w - desired
			if diff < 0 {
				diff = -diff
			}
			if diff < bestDiff || (diff == bestDiff && e.w > best.w) {
				best, bestDiff = e, diff
			}
		}
		data := iconICO[best.offset : best.offset+best.size]
		h, _, _ := procCreateIconFromRes.Call(
			uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 1, 0x00030000,
			uintptr(desired), uintptr(desired), 0)
		return h
	}
	if big := makeIcon(systemMetric(11, 32)); big != 0 { // SM_CXICON
		_, _, _ = procSendMessageW.Call(hwnd, 0x0080, 1, big)       // WM_SETICON, ICON_BIG
		_, _, _ = procSetClassLongPtr.Call(hwnd, ^uintptr(13), big) // GCLP_HICON = -14
	}
	if small := makeIcon(systemMetric(49, 16)); small != 0 { // SM_CXSMICON
		_, _, _ = procSendMessageW.Call(hwnd, 0x0080, 0, small)       // WM_SETICON, ICON_SMALL
		_, _, _ = procSetClassLongPtr.Call(hwnd, ^uintptr(33), small) // GCLP_HICONSM = -34
	}
}

// EnableCustomChrome turns the native window into a frameless window with
// rounded corners and no system title bar so the app can draw its own title
// bar and window controls.
func EnableCustomChrome(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	style, _, _ := procGetWindowLong.Call(hwnd, winGWLStyle)
	next := (style &^ (winWSCaption | winWSThickFrame | winWSMinimizeBox | winWSMaximizeBox | winWSSysMenu)) |
		winWSPopup | winWSThickFrame | winWSMinimizeBox | winWSMaximizeBox | winWSSysMenu
	_, _, _ = procSetWindowLong.Call(hwnd, winGWLStyle, next)
	// Subclass the window procedure so the non-client frame is not painted.
	orig, _, _ := procSetWindowLong.Call(hwnd, winGWLPWndProc, customChromeWndProc)
	if orig != 0 {
		chromeOrigProc = orig
	}
	// SWP_NOSIZE|SWP_NOMOVE|SWP_NOZORDER|SWP_NOACTIVATE|SWP_FRAMECHANGED
	_, _, _ = procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, 0x0001|0x0002|0x0004|0x0010|0x0020)
	// Windows 11: ask DWM for rounded corners (DWMWA_WINDOW_CORNER_PREFERENCE=33, DWMWCP_ROUND=2).
	pref := int32(2)
	_, _, _ = procDwmSetAttribute.Call(hwnd, 33, uintptr(unsafe.Pointer(&pref)), 4)
}

func IsWindowMaximized(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	r, _, _ := procIsZoomed.Call(hwnd)
	return r != 0
}

// MinimizeWindow minimizes the native window.
func MinimizeWindow(hwnd uintptr) {
	_, _, _ = procShowWindow.Call(hwnd, 6) // SW_MINIMIZE
}

// ToggleMaximizeWindow maximizes or restores the window and returns the new state.
func ToggleMaximizeWindow(hwnd uintptr) bool {
	if IsWindowMaximized(hwnd) {
		_, _, _ = procShowWindow.Call(hwnd, 9) // SW_RESTORE
		return false
	}
	_, _, _ = procShowWindow.Call(hwnd, 3) // SW_MAXIMIZE
	return true
}

// CloseWindow posts WM_CLOSE so the WebView message loop shuts down normally.
func CloseWindow(hwnd uintptr) {
	_, _, _ = procPostMessageW.Call(hwnd, 0x0010, 0, 0)
}

// DragWindow starts the native move loop for a frameless window.
func DragWindow(hwnd uintptr) {
	_, _, _ = procReleaseCapture.Call()
	_, _, _ = procSendMessageW.Call(hwnd, 0x00A1, 2, 0) // WM_NCLBUTTONDOWN, HTCAPTION
}

// ResizeWindow starts the native resize loop for one window edge or corner.
func ResizeWindow(hwnd uintptr, edge string) bool {
	codes := map[string]uintptr{
		"w": 10, "e": 11, "n": 12, "nw": 13, "ne": 14, "s": 15, "sw": 16, "se": 17,
	}
	code, ok := codes[strings.ToLower(edge)]
	if !ok {
		return false
	}
	_, _, _ = procReleaseCapture.Call()
	_, _, _ = procSendMessageW.Call(hwnd, 0x00A1, code, 0)
	return true
}

// ControlWindow dispatches one custom title-bar action.
func ControlWindow(hwnd uintptr, action string) (bool, error) {
	if hwnd == 0 {
		return false, errors.New("окно ещё не создано")
	}
	switch {
	case action == "minimize":
		MinimizeWindow(hwnd)
	case action == "toggle_maximize":
		return ToggleMaximizeWindow(hwnd), nil
	case action == "close":
		CloseWindow(hwnd)
	case action == "drag":
		DragWindow(hwnd)
	case action == "state":
	case strings.HasPrefix(action, "resize:"):
		if IsWindowMaximized(hwnd) {
			return true, nil
		}
		if !ResizeWindow(hwnd, strings.TrimPrefix(action, "resize:")) {
			return false, errors.New("неизвестное действие окна")
		}
	default:
		return IsWindowMaximized(hwnd), errors.New("неизвестное действие окна")
	}
	return IsWindowMaximized(hwnd), nil
}

// listDriveRoots returns the available Windows drive letters.
func listDriveRoots() []browseDir {
	mask, err := windows.GetLogicalDrives()
	if err != nil || mask == 0 {
		return []browseDir{{Name: "C:", Path: `C:\`}}
	}
	out := []browseDir{}
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		letter := string(rune('A' + i))
		out = append(out, browseDir{Name: letter + ":", Path: letter + `:\`})
	}
	return out
}

// OpenExternal opens a URL, file or folder with the user's default handler.
func OpenExternal(target string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	const swShowNormal = 1
	rc, _, _ := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		0, 0,
		swShowNormal,
	)
	if rc <= 32 {
		return errors.New("Windows не смогла открыть «" + target + "»")
	}
	return nil
}

// ShowMessage displays a native message box. It is used for errors that happen
// before the main window exists, when a GUI build has no console to print to.
func ShowMessage(title, text string, isError bool) {
	t, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	m, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	flags := uintptr(0x00000040) // MB_ICONINFORMATION
	if isError {
		flags = 0x00000010 // MB_ICONERROR
	}
	_, _, _ = procMessageBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), flags)
}

// SetWindowOpacity applies whole-window alpha transparency using a layered
// Win32 window. percent is clamped to 30..100.
func SetWindowOpacity(hwnd uintptr, percent int) error {
	if hwnd == 0 {
		return errors.New("окно ещё не создано")
	}
	if percent < 30 {
		percent = 30
	}
	if percent > 100 {
		percent = 100
	}
	const (
		gwlExStyle  = ^uintptr(19) // -20 as an index
		wsExLayered = 0x00080000
		lwaAlpha    = 0x00000002
	)
	ex, _, _ := procGetWindowLong.Call(hwnd, gwlExStyle)
	_, _, _ = procSetWindowLong.Call(hwnd, gwlExStyle, ex|wsExLayered)
	alpha := uintptr(percent * 255 / 100)
	ok, _, callErr := procSetLayeredAttrs.Call(hwnd, 0, alpha, lwaAlpha)
	if ok == 0 {
		return callErr
	}
	return nil
}
