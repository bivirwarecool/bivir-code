package desktop

import (
	"strings"
	"testing"

	"bivir.local/code/internal/config"
)

func TestAmbienceRPC(t *testing.T) {
	h := newHarness(t)
	var boot struct {
		Config uiConfig `json:"config"`
	}
	if err := h.call("bootstrap", nil, &boot); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if !boot.Config.Pets || boot.Config.Snow || boot.Config.Pet != "claude" {
		t.Fatalf("unexpected ambience defaults: %+v", boot.Config)
	}

	var cfgRes struct {
		Config uiConfig `json:"config"`
	}

	// Snow.
	if err := h.call("config.set_snow", map[string]any{"enabled": true}, &cfgRes); err != nil {
		t.Fatalf("config.set_snow: %v", err)
	}
	if !cfgRes.Config.Snow {
		t.Fatal("snow should be enabled")
	}

	// Pets default on, one selectable mascot.
	if err := h.call("config.set_pets", map[string]any{"enabled": false}, &cfgRes); err != nil {
		t.Fatalf("config.set_pets off: %v", err)
	}
	if cfgRes.Config.Pets {
		t.Fatal("pets should be disabled")
	}
	if err := h.call("config.set_pets", map[string]any{"enabled": true}, &cfgRes); err != nil {
		t.Fatalf("config.set_pets on: %v", err)
	}
	if !cfgRes.Config.Pets {
		t.Fatal("pets should be enabled again")
	}
	if err := h.call("config.set_pet", map[string]any{"pet": "bivir"}, &cfgRes); err != nil {
		t.Fatalf("config.set_pet bivir: %v", err)
	}
	if cfgRes.Config.Pet != "bivir" {
		t.Fatalf("pet = %q, want bivir", cfgRes.Config.Pet)
	}
	// Legacy "clawd" is accepted as an alias for the renamed Claude pet.
	if err := h.call("config.set_pet", map[string]any{"pet": "clawd"}, &cfgRes); err != nil {
		t.Fatalf("config.set_pet legacy clawd: %v", err)
	}
	if cfgRes.Config.Pet != "claude" {
		t.Fatalf("legacy pet = %q, want claude", cfgRes.Config.Pet)
	}
	if err := h.call("config.set_pet", map[string]any{"pet": "whale"}, nil); err == nil || !strings.Contains(err.Error(), "неизвестный питомец") {
		t.Fatalf("invalid pet error = %v", err)
	}

	// Values persist across bootstrap and survive a config reload.
	var boot2 struct {
		Config uiConfig `json:"config"`
	}
	if err := h.call("bootstrap", nil, &boot2); err != nil {
		t.Fatalf("bootstrap after ambience: %v", err)
	}
	if !boot2.Config.Snow || !boot2.Config.Pets || boot2.Config.Pet != "claude" {
		t.Fatalf("ambience not persisted: %+v", boot2.Config)
	}
	reloaded, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	got := reloaded.Get()
	if !got.Snow || !got.PetsEnabled() || got.Pet != "claude" {
		t.Fatalf("ambience missing on disk: %+v", got)
	}
}
