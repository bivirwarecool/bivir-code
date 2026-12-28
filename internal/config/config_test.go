package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLoadCreatesDefaults(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BIVIR_HOME", dir)

	s, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if s.Path() != filepath.Join(dir, "config.json") {
		t.Fatalf("Path() = %q", s.Path())
	}
	cfg := s.Get()
	if cfg.Theme != "foundry" || cfg.DefaultProvider != "" || cfg.DefaultModel != "" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.PermissionMode != "ask" || cfg.FontScale != "md" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.Providers == nil {
		t.Fatal("Providers map should not be nil")
	}
	if _, err := os.Stat(filepath.Join(dir, "config.json")); err != nil {
		t.Fatalf("config file not created: %v", err)
	}
}

func TestUpdatePersistsAndNormalizes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BIVIR_HOME", dir)
	s, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	err = s.Update(func(c *Config) {
		c.Theme = "midnight"
		c.PermissionMode = "bogus"
		c.FontScale = "xl"
		c.AlwaysAllow = append(c.AlwaysAllow, "write_file")
		c.Providers["openai"] = ProviderConfig{APIKey: "sk-test", Models: []string{"gpt-5.1"}}
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}

	cfg := s.Get()
	if cfg.Theme != "midnight" {
		t.Fatalf("theme = %q, want midnight", cfg.Theme)
	}
	if cfg.PermissionMode != "ask" {
		t.Fatalf("invalid permission mode should normalize to ask, got %q", cfg.PermissionMode)
	}
	if cfg.FontScale != "md" {
		t.Fatalf("invalid font scale should normalize to md, got %q", cfg.FontScale)
	}

	// A fresh load from disk must observe the update.
	s2, err := Load()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	got := s2.Get()
	if got.Theme != "midnight" || len(got.AlwaysAllow) != 1 || got.AlwaysAllow[0] != "write_file" {
		t.Fatalf("reload mismatch: %+v", got)
	}
	if got.Providers["openai"].APIKey != "sk-test" {
		t.Fatalf("provider key not persisted: %+v", got.Providers)
	}
}

func TestGetReturnsDeepCopy(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BIVIR_HOME", dir)
	s, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	_ = s.Update(func(c *Config) {
		c.AlwaysAllow = []string{"bash"}
		c.Providers["x"] = ProviderConfig{Models: []string{"m1"}}
	})

	a := s.Get()
	a.AlwaysAllow[0] = "changed"
	a.Providers["x"].Models[0] = "changed"
	a.Providers["new"] = ProviderConfig{}

	b := s.Get()
	if b.AlwaysAllow[0] != "bash" {
		t.Fatalf("AlwaysAllow leaked from copy: %v", b.AlwaysAllow)
	}
	if b.Providers["x"].Models[0] != "m1" {
		t.Fatalf("provider models leaked from copy: %v", b.Providers["x"].Models)
	}
	if _, ok := b.Providers["new"]; ok {
		t.Fatal("provider map leaked from copy")
	}
}

func TestBrokenConfigIsBackedUp(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BIVIR_HOME", dir)
	broken := []byte("{not valid json")
	if err := os.WriteFile(filepath.Join(dir, "config.json"), broken, 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg := s.Get(); cfg.Theme != "foundry" {
		t.Fatalf("broken config should fall back to defaults, got %+v", cfg)
	}
	backup, err := os.ReadFile(filepath.Join(dir, "config.json.broken"))
	if err != nil {
		t.Fatalf("broken backup missing: %v", err)
	}
	if string(backup) != string(broken) {
		t.Fatalf("backup = %q, want %q", backup, broken)
	}
}

func TestPartialConfigGetsDefaults(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BIVIR_HOME", dir)
	raw, _ := json.Marshal(map[string]any{
		"theme":            "nord",
		"default_provider": "openai",
		"providers":        map[string]any{"openai": map[string]string{"api_key": "k"}},
	})
	if err := os.WriteFile(filepath.Join(dir, "config.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg := s.Get()
	if cfg.Theme != "nord" || cfg.DefaultProvider != "openai" {
		t.Fatalf("stored values lost: %+v", cfg)
	}
	if cfg.DefaultModel != "" || cfg.PermissionMode != "ask" || cfg.FontScale != "md" {
		t.Fatalf("missing values not defaulted: %+v", cfg)
	}
}

func TestDirHonorsEnv(t *testing.T) {
	t.Setenv("BIVIR_HOME", `C:\custom\bivir`)
	if got := Dir(); got != `C:\custom\bivir` {
		t.Fatalf("Dir() = %q", got)
	}
}

func TestDirUsesAppDataOnWindows(t *testing.T) {
	t.Setenv("BIVIR_HOME", "")
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)
	got := Dir()
	want := filepath.Join(appData, ".bivir")
	if runtime.GOOS == "windows" && got != want {
		t.Fatalf("Dir() = %q, want %q", got, want)
	}
	if runtime.GOOS != "windows" && !strings.HasSuffix(got, filepath.Join(".bivir")) {
		t.Fatalf("Dir() = %q, want ~/.bivir on non-Windows", got)
	}
}

func TestLoadMigratesLegacyDir(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("AppData migration is Windows-only")
	}
	appData := t.TempDir()
	home := t.TempDir()
	t.Setenv("BIVIR_HOME", "")
	t.Setenv("APPDATA", appData)
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)

	legacy := filepath.Join(home, ".bivir")
	write := func(rel, body string) {
		p := filepath.Join(legacy, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("config.json", `{"theme":"nord","default_provider":"openai","default_model":"gpt-5.1","providers":{"openai":{"api_key":"k"}}}`)
	write(filepath.Join("sessions", "ses_1.json"), `{"id":"ses_1"}`)
	write(filepath.Join("backgrounds", "bg-1.jpg"), "jpeg")
	write(filepath.Join("skills", "review", "SKILL.md"), "---\nname: review\n---\nbody")
	write(filepath.Join("jailbreaks", "jb.md"), "prompt")
	write(filepath.Join("webview2", "cache.bin"), "large cache")

	s, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	target := filepath.Join(appData, ".bivir")
	if s.Path() != filepath.Join(target, "config.json") {
		t.Fatalf("Path() = %q", s.Path())
	}
	cfg := s.Get()
	if cfg.Theme != "nord" || cfg.DefaultProvider != "openai" || cfg.DefaultModel != "gpt-5.1" || cfg.Providers["openai"].APIKey != "k" {
		t.Fatalf("migrated config lost values: %+v", cfg)
	}
	for _, rel := range []string{
		filepath.Join("sessions", "ses_1.json"),
		filepath.Join("backgrounds", "bg-1.jpg"),
		filepath.Join("skills", "review", "SKILL.md"),
		filepath.Join("jailbreaks", "jb.md"),
	} {
		if _, err := os.Stat(filepath.Join(target, rel)); err != nil {
			t.Errorf("migrated file %s missing: %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(target, "webview2")); !os.IsNotExist(err) {
		t.Errorf("webview2 cache should not be migrated: %v", err)
	}
	// The legacy folder is left untouched.
	if _, err := os.Stat(filepath.Join(legacy, "config.json")); err != nil {
		t.Errorf("legacy config should stay in place: %v", err)
	}
}

func TestLoadMigrationSkipsExistingAppDataConfig(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("AppData migration is Windows-only")
	}
	appData := t.TempDir()
	home := t.TempDir()
	t.Setenv("BIVIR_HOME", "")
	t.Setenv("APPDATA", appData)
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)

	legacy := filepath.Join(home, ".bivir")
	if err := os.MkdirAll(filepath.Join(legacy, "sessions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "config.json"), []byte(`{"theme":"nord"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "sessions", "old.json"), []byte(`{"id":"old"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(appData, ".bivir")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "config.json"), []byte(`{"theme":"midnight"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := s.Get().Theme; got != "midnight" {
		t.Fatalf("existing AppData config overwritten: theme = %q", got)
	}
	if _, err := os.Stat(filepath.Join(target, "sessions", "old.json")); !os.IsNotExist(err) {
		t.Errorf("migration should not run when AppData config exists: %v", err)
	}
}

func TestLoadDropsLegacyDemoDefaults(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BIVIR_HOME", dir)
	raw := `{"theme":"foundry","default_provider":"demo","default_model":"bivir-demo","providers":{}}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg := s.Get()
	if cfg.DefaultProvider != "" || cfg.DefaultModel != "" {
		t.Fatalf("legacy demo defaults not cleared: %+v", cfg)
	}
	disk, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved Config
	if err := json.Unmarshal(disk, &saved); err != nil {
		t.Fatalf("saved config is not valid JSON: %v", err)
	}
	if saved.DefaultProvider != "" || saved.DefaultModel != "" {
		t.Fatalf("legacy demo defaults still on disk: %+v", saved)
	}
}

func TestLanguageDefaultsAndNormalizes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BIVIR_HOME", dir)
	s, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := s.Get().Language; got != "en" {
		t.Fatalf("default language = %q, want en", got)
	}
	if err := s.Update(func(c *Config) { c.Language = "ru" }); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got := s.Get().Language; got != "ru" {
		t.Fatalf("language = %q, want ru", got)
	}
	if err := s.Update(func(c *Config) { c.Language = "en" }); err != nil {
		t.Fatalf("Update back to en: %v", err)
	}
	if got := s.Get().Language; got != "en" {
		t.Fatalf("language = %q, want en", got)
	}
	if err := s.Update(func(c *Config) { c.Language = "de" }); err != nil {
		t.Fatalf("Update de: %v", err)
	}
	if got := s.Get().Language; got != "de" {
		t.Fatalf("language = %q, want de", got)
	}
	if err := s.Update(func(c *Config) { c.Language = "xx" }); err != nil {
		t.Fatalf("Update invalid: %v", err)
	}
	if got := s.Get().Language; got != "en" {
		t.Fatalf("invalid language should normalize to en, got %q", got)
	}
}

func TestSavedRussianLanguageIsPreserved(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BIVIR_HOME", dir)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"theme":"nord","language":"ru"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := s.Get().Language; got != "ru" {
		t.Fatalf("saved language = %q, want ru (must not be reset to the English default)", got)
	}
}

func TestOpacityDefaultsAndNormalizes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BIVIR_HOME", dir)
	s, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := s.Get().Opacity; got != 94 {
		t.Fatalf("default opacity = %d, want 94", got)
	}
	if err := s.Update(func(c *Config) { c.Opacity = 80 }); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got := s.Get().Opacity; got != 80 {
		t.Fatalf("opacity = %d, want 80", got)
	}
	for _, bad := range []int{0, 10, 54, 101} {
		if err := s.Update(func(c *Config) { c.Opacity = bad }); err != nil {
			t.Fatalf("Update invalid %d: %v", bad, err)
		}
		if got := s.Get().Opacity; got != 94 {
			t.Fatalf("invalid opacity %d should normalize to 94, got %d", bad, got)
		}
	}
}

func TestBlurAndCustomThemeNormalize(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BIVIR_HOME", dir)
	s, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg := s.Get()
	if cfg.Blur != 10 {
		t.Fatalf("default blur = %d, want 10", cfg.Blur)
	}
	if cfg.CustomTheme.Bg != "#0b0f11" || cfg.CustomTheme.Accent != "#f2b45c" || cfg.CustomTheme.CodeBg != "#080b0d" {
		t.Fatalf("unexpected custom theme defaults: %+v", cfg.CustomTheme)
	}
	if err := s.Update(func(c *Config) {
		c.Blur = 24
		c.CustomTheme.Bg = "#101820"
		c.CustomTheme.Accent = "#5ac8fa"
		c.CustomTheme.BackgroundImage = "bg-1.gif"
		c.CustomTheme.BackgroundName = "cat.gif"
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	got := s.Get()
	if got.Blur != 24 || got.CustomTheme.Bg != "#101820" || got.CustomTheme.Accent != "#5ac8fa" || got.CustomTheme.BackgroundImage != "bg-1.gif" {
		t.Fatalf("values not persisted: %+v", got)
	}
	for _, bad := range []int{0, -5, 31} {
		if err := s.Update(func(c *Config) { c.Blur = bad }); err != nil {
			t.Fatalf("Update blur %d: %v", bad, err)
		}
		if got := s.Get().Blur; got != 10 {
			t.Fatalf("invalid blur %d should normalize to 10, got %d", bad, got)
		}
	}
	if err := s.Update(func(c *Config) {
		c.CustomTheme.Bg = "not-a-color"
		c.CustomTheme.Panel = "#12345"
		c.CustomTheme.Text = "#ABCDEF"
	}); err != nil {
		t.Fatalf("Update invalid colors: %v", err)
	}
	ct := s.Get().CustomTheme
	if ct.Bg != "#0b0f11" || ct.Panel != "#141b1e" || ct.Text != "#abcdef" {
		t.Fatalf("invalid colors should fall back and valid ones normalize: %+v", ct)
	}
	if ct.BackgroundImage != "bg-1.gif" {
		t.Fatalf("background fields should survive normalization: %+v", ct)
	}
}

func TestAmbienceConfigNormalize(t *testing.T) {
	// A config written before pets/snow/shaders existed enables pets by default
	// and selects the Clawd pet.
	dir := t.TempDir()
	t.Setenv("BIVIR_HOME", dir)
	legacy := `{"theme":"foundry","language":"en","opacity":94,"blur":10,"shader":"aurora","shader_code":"void main(){}","providers":{},"custom_theme":{"bg":"#0b0f11"}}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(legacy), 0o600); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}
	s, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg := s.Get()
	if !cfg.PetsEnabled() || cfg.Snow || cfg.Shader != "" || len(cfg.Shaders) != 0 || cfg.Pet != "clawd" {
		t.Fatalf("unexpected ambience defaults: pets=%v snow=%v shader=%q shaders=%d pet=%q", cfg.PetsEnabled(), cfg.Snow, cfg.Shader, len(cfg.Shaders), cfg.Pet)
	}
	if NormalizeShaderName(`C:\shaders\My Cool.frag`) != "My Cool" || NormalizeShaderName("  .glsl ") != "Shader" {
		t.Fatalf("NormalizeShaderName mismatch: %q / %q", NormalizeShaderName(`C:\shaders\My Cool.frag`), NormalizeShaderName("  .glsl "))
	}
	if NormalizeShaderCode("\uFEFFa\r\nb\rc") != "a\nb\nc" {
		t.Fatal("NormalizeShaderCode mismatch")
	}
	petsOff := false
	if err := s.Update(func(c *Config) {
		c.Shaders = []ShaderFile{
			{ID: "s1", Name: "  First.GLSL ", Code: "void mainImage(out vec4 c, in vec2 p) { c = vec4(1.0); }\r\n"},
			{ID: "s1", Name: "duplicate", Code: "void main() {}"},
			{ID: "s2", Name: "empty", Code: "   "},
			{ID: "s3", Name: "big", Code: strings.Repeat("x", MaxShaderCodeBytes+1)},
			{ID: "s4", Name: "Second", Code: "void main() {}"},
		}
		c.Shader = " s4 "
		c.Snow = true
		c.Pets = &petsOff
		c.Pet = " BIVIR "
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	got := s.Get()
	if len(got.Shaders) != 2 || got.Shaders[0].ID != "s1" || got.Shaders[0].Name != "First" ||
		got.Shaders[0].Code != "void mainImage(out vec4 c, in vec2 p) { c = vec4(1.0); }\n" ||
		got.Shaders[1].ID != "s4" || got.Shader != "s4" || !got.Snow || got.PetsEnabled() || got.Pet != "bivir" {
		t.Fatalf("ambience values not normalized: %+v", got)
	}
	if err := s.Update(func(c *Config) { c.Shader = "nope" }); err != nil {
		t.Fatalf("Update invalid shader: %v", err)
	}
	if got := s.Get(); got.Shader != "" || len(got.Shaders) != 2 {
		t.Fatalf("invalid active shader should be cleared, got %q with %d shaders", got.Shader, len(got.Shaders))
	}
	if err := s.Update(func(c *Config) { c.Pet = "whale" }); err != nil {
		t.Fatalf("Update invalid pet: %v", err)
	}
	if got := s.Get(); got.Pet != "clawd" {
		t.Fatalf("invalid pet should fall back to clawd, got %q", got.Pet)
	}
	if !IsPetKind("clawd") || !IsPetKind("bivir") || IsPetKind("whale") || IsPetKind("") {
		t.Fatal("IsPetKind mismatch")
	}
}
