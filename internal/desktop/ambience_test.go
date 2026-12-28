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
	if !boot.Config.Pets || boot.Config.Snow || boot.Config.Shader != "" || len(boot.Config.Shaders) != 0 || boot.Config.Pet != "clawd" {
		t.Fatalf("unexpected ambience defaults: %+v", boot.Config)
	}

	var cfgRes struct {
		Config uiConfig          `json:"config"`
		Shader config.ShaderFile `json:"shader"`
	}

	// User shader files: validation, normalization and activation.
	if err := h.call("config.add_shader", map[string]any{"name": "empty.glsl", "code": "   "}, nil); err == nil || !strings.Contains(err.Error(), "пустой") {
		t.Fatalf("empty shader error = %v", err)
	}
	if err := h.call("config.add_shader", map[string]any{"name": "big.glsl", "code": strings.Repeat("x", config.MaxShaderCodeBytes+1)}, nil); err == nil || !strings.Contains(err.Error(), "слишком большой") {
		t.Fatalf("oversized shader error = %v", err)
	}
	glsl := "void mainImage(out vec4 c, in vec2 p) {\r\n  c = vec4(uAccent, 1.0);\r\n}\r\n"
	if err := h.call("config.add_shader", map[string]any{"name": `C:\shaders\Aurora Cool.GLSL`, "code": glsl}, &cfgRes); err != nil {
		t.Fatalf("config.add_shader: %v", err)
	}
	wantCode := "void mainImage(out vec4 c, in vec2 p) {\n  c = vec4(uAccent, 1.0);\n}\n"
	firstID := cfgRes.Shader.ID
	if firstID == "" || cfgRes.Shader.Name != "Aurora Cool" || cfgRes.Shader.Code != wantCode {
		t.Fatalf("shader not normalized: %+v", cfgRes.Shader)
	}
	if cfgRes.Config.Shader != firstID || len(cfgRes.Config.Shaders) != 1 || cfgRes.Config.Shaders[0].Code != wantCode {
		t.Fatalf("shader not saved/active: %+v", cfgRes.Config)
	}
	if err := h.call("config.add_shader", map[string]any{"name": "second.frag", "code": "void main() { gl_FragColor = vec4(1.0); }"}, &cfgRes); err != nil {
		t.Fatalf("config.add_shader second: %v", err)
	}
	secondID := cfgRes.Shader.ID
	if secondID == "" || secondID == firstID || cfgRes.Config.Shader != secondID || len(cfgRes.Config.Shaders) != 2 {
		t.Fatalf("second shader not saved/active: id=%q shaders=%d active=%q", secondID, len(cfgRes.Config.Shaders), cfgRes.Config.Shader)
	}
	if err := h.call("config.set_shader", map[string]any{"shader": firstID}, &cfgRes); err != nil {
		t.Fatalf("config.set_shader first: %v", err)
	}
	if cfgRes.Config.Shader != firstID {
		t.Fatalf("shader = %q, want %q", cfgRes.Config.Shader, firstID)
	}
	if err := h.call("config.set_shader", map[string]any{"shader": "nope"}, nil); err == nil || !strings.Contains(err.Error(), "неизвестный шейдер") {
		t.Fatalf("invalid shader error = %v", err)
	}
	if err := h.call("config.set_shader", map[string]any{"shader": ""}, &cfgRes); err != nil {
		t.Fatalf("config.set_shader none: %v", err)
	}
	if cfgRes.Config.Shader != "" || len(cfgRes.Config.Shaders) != 2 {
		t.Fatalf("disabling shader should keep the library: %+v", cfgRes.Config)
	}
	if err := h.call("config.set_shader", map[string]any{"shader": secondID}, &cfgRes); err != nil {
		t.Fatalf("config.set_shader second: %v", err)
	}
	if err := h.call("config.remove_shader", map[string]any{"id": secondID}, &cfgRes); err != nil {
		t.Fatalf("config.remove_shader active: %v", err)
	}
	if cfgRes.Config.Shader != "" || len(cfgRes.Config.Shaders) != 1 || cfgRes.Config.Shaders[0].ID != firstID {
		t.Fatalf("removing active shader should disable it and keep the rest: %+v", cfgRes.Config)
	}
	if err := h.call("config.remove_shader", map[string]any{"id": "missing"}, nil); err == nil || !strings.Contains(err.Error(), "не найден") {
		t.Fatalf("missing shader error = %v", err)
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
	if boot2.Config.Shader != "" || len(boot2.Config.Shaders) != 1 || boot2.Config.Shaders[0].Code != wantCode ||
		!boot2.Config.Snow || !boot2.Config.Pets || boot2.Config.Pet != "bivir" {
		t.Fatalf("ambience not persisted: %+v", boot2.Config)
	}
	reloaded, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	got := reloaded.Get()
	if len(got.Shaders) != 1 || got.Shaders[0].Code != wantCode || !got.Snow || !got.PetsEnabled() || got.Pet != "bivir" {
		t.Fatalf("ambience missing on disk: %+v", got)
	}
}
