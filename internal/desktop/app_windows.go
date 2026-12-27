//go:build windows

package desktop

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	webview2 "github.com/jchv/go-webview2"

	"bivir.local/code/internal/agent"
	"bivir.local/code/internal/config"
	"bivir.local/code/internal/jailbreaks"
	"bivir.local/code/internal/skills"
	"bivir.local/code/internal/store"
)

// RunOptions carries everything the desktop window needs to start.
type RunOptions struct {
	Version    string
	Root       string
	DataDir    string
	Cfg        *config.Store
	Store      *store.Store
	Skills     *skills.Registry
	Jailbreaks *jailbreaks.Registry
	Mgr        *agent.Manager
	Debug      bool
}

const pushBridge = `(function () {
  window.__bivirQueue = window.__bivirQueue || [];
  window.__bivirPush = function (value) {
    if (typeof window.__bivirOnPush === "function") window.__bivirOnPush(value);
    else window.__bivirQueue.push(value);
  };
})();`

// Run opens the native window and blocks until it is closed.
func Run(opt RunOptions) error {
	html, err := RenderIndex()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(opt.DataDir, 0o755); err != nil {
		return err
	}
	debug := opt.Debug || os.Getenv("BIVIR_DEBUG") != ""
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     debug,
		AutoFocus: true,
		// Keep the browser profile next to bivir's own data so the app works
		// even when installed in a read-only folder.
		DataPath: filepath.Join(opt.DataDir, "webview2"),
		WindowOptions: webview2.WindowOptions{
			Title:  "bivir code",
			Width:  1400,
			Height: 900,
			Center: true,
		},
	})
	if w == nil {
		return errors.New("не удалось открыть окно WebView2. Установите компонент Microsoft Edge WebView2 Runtime и попробуйте снова")
	}
	defer w.Destroy()
	EnableCustomChrome(uintptr(w.Window()))
	ApplyWindowIcon(uintptr(w.Window()))

	closed := make(chan struct{})
	push := func(v any) {
		select {
		case <-closed:
			return
		default:
		}
		data, err := json.Marshal(v)
		if err != nil {
			return
		}
		script := "window.__bivirPush && window.__bivirPush(" + string(data) + ")"
		w.Dispatch(func() {
			select {
			case <-closed:
				return
			default:
			}
			w.Eval(script)
		})
	}

	backend := NewBackend(BackendOptions{
		Version:    opt.Version,
		Root:       opt.Root,
		DataDir:    opt.DataDir,
		Cfg:        opt.Cfg,
		Store:      opt.Store,
		Skills:     opt.Skills,
		Jailbreaks: opt.Jailbreaks,
		Mgr:        opt.Mgr,
		Push:       push,
		SetTitle: func(title string) {
			select {
			case <-closed:
				return
			default:
			}
			w.Dispatch(func() {
				select {
				case <-closed:
					return
				default:
				}
				w.SetTitle(title)
			})
		},
		OpenURL:  OpenExternal,
		OpenPath: OpenExternal,
		SetOpacity: func(percent int) {
			w.Dispatch(func() { applyWindowOpacity(w, percent) })
		},
		WindowControl: func(action string) (bool, error) {
			return ControlWindow(uintptr(w.Window()), action)
		},
	})
	defer backend.Close()

	// Installed before Bind so the push queue exists even for early events.
	w.Init(pushBridge)
	if err := w.Bind("bivirInvoke", backend.Invoke); err != nil {
		return err
	}
	w.SetHtml(html)
	applyWindowOpacity(w, opt.Cfg.Get().Opacity)
	w.Run()

	close(closed)
	backend.Close()
	return nil
}

func applyWindowOpacity(w webview2.WebView, percent int) {
	if w == nil || w.Window() == nil {
		return
	}
	_ = SetWindowOpacity(uintptr(w.Window()), percent)
}
