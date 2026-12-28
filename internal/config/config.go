// Package config manages bivir code's persistent user settings.
package config

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
)

// ProviderConfig holds per-provider user settings. Anything left empty
// falls back to the provider catalog defaults or environment variables.
type ProviderConfig struct {
	APIKey  string   `json:"api_key,omitempty"`
	APIKeys []string `json:"api_keys,omitempty"`
	BaseURL string   `json:"base_url,omitempty"`
	Models  []string `json:"models,omitempty"`
}

// CustomTheme holds the colors and background chosen for the custom theme.
type CustomTheme struct {
	Bg              string `json:"bg,omitempty"`
	Panel           string `json:"panel,omitempty"`
	Text            string `json:"text,omitempty"`
	Accent          string `json:"accent,omitempty"`
	Accent2         string `json:"accent2,omitempty"`
	UserBubble      string `json:"user_bubble,omitempty"`
	CodeBg          string `json:"code_bg,omitempty"`
	BackgroundImage string `json:"background_image,omitempty"` // file name under <data>/backgrounds
	BackgroundName  string `json:"background_name,omitempty"`  // original name for display
}

// DefaultCustomTheme returns the starting palette of the custom theme.
func DefaultCustomTheme() CustomTheme {
	return CustomTheme{
		Bg: "#0b0f11", Panel: "#141b1e", Text: "#eae8e2", Accent: "#f2b45c",
		Accent2: "#ffd28c", UserBubble: "#182226", CodeBg: "#080b0d",
	}
}

// ShaderFile is a user-supplied GLSL background shader loaded from a file.
type ShaderFile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Code string `json:"code"`
}

// MaxShaderCodeBytes bounds each GLSL source kept in the config.
const MaxShaderCodeBytes = 20000

// MaxShaderFiles bounds the user shader library.
const MaxShaderFiles = 32

// NormalizeShaderCode canonicalises line endings and strips a leading BOM.
func NormalizeShaderCode(code string) string {
	code = strings.TrimPrefix(code, "\uFEFF")
	code = strings.ReplaceAll(code, "\r\n", "\n")
	return strings.ReplaceAll(code, "\r", "\n")
}

// NormalizeShaderName derives a short display name from a file name.
func NormalizeShaderName(raw string) string {
	name := strings.TrimSpace(raw)
	name = strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	lower := strings.ToLower(name)
	for _, ext := range []string{".glsl", ".frag", ".fs", ".shader", ".txt"} {
		if strings.HasSuffix(lower, ext) {
			name = name[:len(name)-len(ext)]
			break
		}
	}
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		name = "Shader"
	}
	if r := []rune(name); len(r) > 48 {
		name = strings.TrimSpace(string(r[:48]))
	}
	return name
}

// Pet kinds selectable as the single desktop pet.
var petKinds = map[string]bool{"clawd": true, "bivir": true}

// IsPetKind reports whether kind is a supported desktop pet.
func IsPetKind(kind string) bool { return petKinds[kind] }

// Config is the on-disk settings document.
type Config struct {
	Theme            string                    `json:"theme"`
	Language         string                    `json:"language,omitempty"` // ru | en
	Opacity          int                       `json:"opacity,omitempty"`  // window opacity percent, 55..100
	Blur             int                       `json:"blur,omitempty"`     // glass/background blur in px, 1..30
	Shader           string                    `json:"shader,omitempty"`   // active ShaderFile id, empty = none
	Shaders          []ShaderFile              `json:"shaders,omitempty"`  // user shader library
	Snow             bool                      `json:"snow,omitempty"`
	Pets             *bool                     `json:"pets,omitempty"` // nil = enabled (default)
	Pet              string                    `json:"pet,omitempty"`  // clawd | bivir
	DefaultProvider  string                    `json:"default_provider"`
	DefaultModel     string                    `json:"default_model"`
	PermissionMode   string                    `json:"permission_mode"` // ask | auto | readonly
	AlwaysAllow      []string                  `json:"always_allow,omitempty"`
	ActiveJailbreaks []string                  `json:"active_jailbreaks,omitempty"` // jailbreak ids injected into the system prompt
	FontScale        string                    `json:"font_scale,omitempty"`        // sm | md | lg
	VoiceProvider    string                    `json:"voice_provider,omitempty"`    // provider id for cloud speech-to-text, empty = auto
	VoiceModel       string                    `json:"voice_model,omitempty"`       // transcription/audio-chat model override, empty = auto
	Providers        map[string]ProviderConfig `json:"providers"`
	CustomTheme      CustomTheme               `json:"custom_theme"`
}

// PetsEnabled reports whether the desktop pets are enabled (the default).
func (c Config) PetsEnabled() bool { return c.Pets == nil || *c.Pets }

// SupportedLanguages lists the interface locales bundled with the frontend.
var SupportedLanguages = map[string]bool{
	"ru": true, "en": true, "es": true, "zh": true, "hi": true, "ar": true,
	"pt": true, "fr": true, "de": true, "ja": true, "ko": true, "it": true,
	"tr": true, "vi": true, "id": true, "pl": true, "uk": true, "nl": true,
}

// IsLanguage reports whether code is a supported interface language.
func IsLanguage(code string) bool { return SupportedLanguages[code] }

// Defaults returns a fresh config for first-run users. The interface language
// defaults to English; an explicitly saved language is always preserved.
func Defaults() Config {
	pets := true
	return Config{
		Theme:           "foundry",
		Language:        "en",
		Opacity:         94,
		Blur:            10,
		Pets:            &pets,
		Pet:             "clawd",
		DefaultProvider: "",
		DefaultModel:    "",
		PermissionMode:  "ask",
		FontScale:       "md",
		Providers:       map[string]ProviderConfig{},
		CustomTheme:     DefaultCustomTheme(),
	}
}

func (c Config) clone() Config {
	out := c
	out.AlwaysAllow = append([]string(nil), c.AlwaysAllow...)
	out.ActiveJailbreaks = append([]string(nil), c.ActiveJailbreaks...)
	out.Shaders = append([]ShaderFile(nil), c.Shaders...)
	out.Providers = make(map[string]ProviderConfig, len(c.Providers))
	for k, v := range c.Providers {
		v.Models = append([]string(nil), v.Models...)
		v.APIKeys = append([]string(nil), v.APIKeys...)
		out.Providers[k] = v
	}
	if c.Pets != nil {
		pets := *c.Pets
		out.Pets = &pets
	}
	return out
}

// Store is a concurrency-safe handle to the config file.
type Store struct {
	mu   sync.RWMutex
	path string
	cfg  Config
}

// Dir returns the bivir data directory: $BIVIR_HOME when set, otherwise
// %APPDATA%\.bivir on Windows and ~/.bivir elsewhere.
func Dir() string {
	if v := strings.TrimSpace(os.Getenv("BIVIR_HOME")); v != "" {
		return v
	}
	if runtime.GOOS == "windows" {
		if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
			return filepath.Join(appData, ".bivir")
		}
		if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
			return filepath.Join(cfgDir, ".bivir")
		}
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "."
	}
	return filepath.Join(home, ".bivir")
}

// legacyDir returns the pre-AppData data location (home/.bivir).
func legacyDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".bivir")
}

func samePath(a, b string) bool {
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb))
	}
	return filepath.Clean(aa) == filepath.Clean(bb)
}

// migrateLegacy copies settings, sessions, backgrounds, skills and jailbreaks
// from the old ~/.bivir location into dir when dir has no config yet. Existing
// files in dir are never overwritten, the WebView2 cache is skipped, and any
// failure is non-fatal: the app simply starts with fresh defaults.
func migrateLegacy(dir string) {
	legacy := legacyDir()
	if legacy == "" || samePath(legacy, dir) {
		return
	}
	if info, err := os.Stat(legacy); err != nil || !info.IsDir() {
		return
	}
	if _, err := os.Stat(filepath.Join(dir, "config.json")); err == nil {
		return
	}
	for _, name := range []string{"config.json", "sessions", "backgrounds", "skills", "jailbreaks"} {
		copyMissing(filepath.Join(legacy, name), filepath.Join(dir, name))
	}
}

func copyMissing(src, dst string) {
	info, err := os.Stat(src)
	if err != nil {
		return
	}
	if info.IsDir() {
		if _, err := os.Stat(dst); err == nil {
			return
		}
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return
		}
		for _, entry := range entries {
			copyMissing(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name()))
		}
		return
	}
	if !info.Mode().IsRegular() {
		return
	}
	if _, err := os.Stat(dst); err == nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return
	}
	in, err := os.Open(src)
	if err != nil {
		return
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return
	}
	_ = out.Close()
}

// Load reads the config file, creating it with defaults when missing.
func Load() (*Store, error) {
	dir := Dir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if strings.TrimSpace(os.Getenv("BIVIR_HOME")) == "" {
		migrateLegacy(dir)
	}
	path := filepath.Join(dir, "config.json")
	s := &Store{path: path, cfg: Defaults()}

	raw, err := os.ReadFile(path)
	parsed := false
	if err == nil && len(raw) > 0 {
		var c Config
		if err := json.Unmarshal(raw, &c); err != nil {
			// Keep the broken file around so the user can recover anything useful.
			_ = os.WriteFile(path+".broken", raw, 0o600)
		} else {
			s.cfg = c
			parsed = true
		}
	}
	before := s.cfg.clone()
	s.normalize()
	if _, statErr := os.Stat(path); os.IsNotExist(statErr) {
		_ = s.saveLocked()
	} else if parsed && !reflect.DeepEqual(before, s.cfg) {
		// Persist defaults, cleared legacy fields and other normalizations so the
		// file on disk matches what the app actually uses.
		_ = s.saveLocked()
	}
	return s, nil
}

func (s *Store) normalize() {
	d := Defaults()
	if s.cfg.Theme == "" {
		s.cfg.Theme = d.Theme
	}
	if !IsLanguage(s.cfg.Language) {
		s.cfg.Language = d.Language
	}
	if s.cfg.Opacity < 55 || s.cfg.Opacity > 100 {
		s.cfg.Opacity = d.Opacity
	}
	if s.cfg.Blur < 1 || s.cfg.Blur > 30 {
		s.cfg.Blur = d.Blur
	}
	shaders := make([]ShaderFile, 0, len(s.cfg.Shaders))
	seenShaders := map[string]bool{}
	for _, sf := range s.cfg.Shaders {
		id := strings.TrimSpace(sf.ID)
		code := NormalizeShaderCode(sf.Code)
		if id == "" || seenShaders[id] || strings.TrimSpace(code) == "" || len(code) > MaxShaderCodeBytes {
			continue
		}
		shaders = append(shaders, ShaderFile{ID: id, Name: NormalizeShaderName(sf.Name), Code: code})
		seenShaders[id] = true
		if len(shaders) >= MaxShaderFiles {
			break
		}
	}
	if len(shaders) == 0 {
		s.cfg.Shaders = nil
	} else {
		s.cfg.Shaders = shaders
	}
	s.cfg.Shader = strings.TrimSpace(s.cfg.Shader)
	if s.cfg.Shader != "" && !seenShaders[s.cfg.Shader] {
		s.cfg.Shader = ""
	}
	if s.cfg.Pets == nil {
		pets := true
		s.cfg.Pets = &pets
	}
	s.cfg.Pet = strings.ToLower(strings.TrimSpace(s.cfg.Pet))
	if !IsPetKind(s.cfg.Pet) {
		s.cfg.Pet = d.Pet
	}
	ct := &s.cfg.CustomTheme
	def := d.CustomTheme
	normalizeColor := func(v, fallback string) string {
		if !isHexColor(v) {
			return fallback
		}
		return strings.ToLower(v)
	}
	ct.Bg = normalizeColor(ct.Bg, def.Bg)
	ct.Panel = normalizeColor(ct.Panel, def.Panel)
	ct.Text = normalizeColor(ct.Text, def.Text)
	ct.Accent = normalizeColor(ct.Accent, def.Accent)
	ct.Accent2 = normalizeColor(ct.Accent2, def.Accent2)
	ct.UserBubble = normalizeColor(ct.UserBubble, def.UserBubble)
	ct.CodeBg = normalizeColor(ct.CodeBg, def.CodeBg)
	if s.cfg.PermissionMode != "ask" && s.cfg.PermissionMode != "auto" && s.cfg.PermissionMode != "readonly" {
		s.cfg.PermissionMode = d.PermissionMode
	}
	if s.cfg.FontScale != "sm" && s.cfg.FontScale != "md" && s.cfg.FontScale != "lg" {
		s.cfg.FontScale = d.FontScale
	}
	s.cfg.VoiceProvider = strings.TrimSpace(s.cfg.VoiceProvider)
	s.cfg.VoiceModel = strings.TrimSpace(s.cfg.VoiceModel)
	// The built-in offline demo model was removed; drop its stale defaults.
	if s.cfg.DefaultProvider == "demo" {
		s.cfg.DefaultProvider = ""
		if s.cfg.DefaultModel == "bivir-demo" {
			s.cfg.DefaultModel = ""
		}
	}
	if s.cfg.DefaultModel == "bivir-demo" {
		s.cfg.DefaultModel = ""
	}
	if s.cfg.Providers == nil {
		s.cfg.Providers = map[string]ProviderConfig{}
	}
	if len(s.cfg.ActiveJailbreaks) > 0 {
		clean := make([]string, 0, len(s.cfg.ActiveJailbreaks))
		seen := map[string]bool{}
		for _, id := range s.cfg.ActiveJailbreaks {
			id = strings.TrimSpace(id)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			clean = append(clean, id)
		}
		s.cfg.ActiveJailbreaks = clean
	} else {
		s.cfg.ActiveJailbreaks = nil
	}
}

// Path returns the config file path.
func (s *Store) Path() string { return s.path }

// IsHexColor reports whether s is a #rrggbb color.
func IsHexColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for i := 1; i < 7; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func isHexColor(s string) bool { return IsHexColor(s) }

// Get returns a deep copy of the current config.
func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.clone()
}

// Update mutates the config and persists it. The callback runs under the lock.
func (s *Store) Update(fn func(*Config)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cfg.clone()
	fn(&next)
	s.cfg = next
	s.normalize()
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	data, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
