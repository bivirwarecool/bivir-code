//go:build windows

package desktop

import (
	"testing"
	"time"
)

func TestVoiceHelperReady(t *testing.T) {
	m := newVoiceManager(nil, nil, "")
	defer m.Close()
	installed := m.waitInstalled(10 * time.Second)
	if len(installed) == 0 {
		t.Fatal("voice helper did not report installed recognizers")
	}
	for _, r := range installed {
		if r.Culture == "" || r.ID == "" {
			t.Fatalf("bad recognizer entry: %+v", r)
		}
	}
}

func TestMatchRecognizer(t *testing.T) {
	installed := []voiceRecognizer{{Culture: "en-US", ID: "en"}, {Culture: "de-DE", ID: "de"}}
	if c, id, fb, ok := matchRecognizer(installed, "en-US"); !ok || c != "en-US" || id != "en" || fb {
		t.Fatalf("exact match failed: %q %q %v %v", c, id, fb, ok)
	}
	if c, _, fb, ok := matchRecognizer(installed, "de-AT"); !ok || c != "de-DE" || !fb {
		t.Fatalf("language match failed: %q %v %v", c, fb, ok)
	}
	if _, _, _, ok := matchRecognizer(installed, "ru-RU"); ok {
		t.Fatal("ru-RU must not match installed en-US/de-DE")
	}
	if c, _, fb, ok := matchRecognizer(installed, ""); !ok || c != "en-US" || !fb {
		t.Fatalf("empty locale should pick first recognizer: %q %v %v", c, fb, ok)
	}
	if _, _, _, ok := matchRecognizer(nil, "en-US"); ok {
		t.Fatal("no recognizers must not match")
	}
}
