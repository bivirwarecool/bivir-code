package llm

import (
	"net"
	"net/url"
	"os"
	"strings"

	"bivir.local/code/internal/config"
)

// Preset describes a built-in provider endpoint.
type Preset struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind"` // openai | anthropic | gemini
	EnvKey   string   `json:"env_key,omitempty"`
	BaseURL  string   `json:"base_url"`
	NeedsKey bool     `json:"needs_key"`
	Local    bool     `json:"local,omitempty"`
	Models   []string `json:"models"`
	Docs     string   `json:"docs,omitempty"`
}

var presets = []Preset{
	{
		ID: "anthropic", Name: "Anthropic", Kind: "anthropic",
		EnvKey: "ANTHROPIC_API_KEY", BaseURL: "https://api.anthropic.com/v1", NeedsKey: true,
		Models: []string{"claude-sonnet-4-5", "claude-opus-4-1", "claude-haiku-4-5"},
		Docs:   "https://console.anthropic.com/settings/keys",
	},
	{
		ID: "openai", Name: "OpenAI", Kind: "openai",
		EnvKey: "OPENAI_API_KEY", BaseURL: "https://api.openai.com/v1", NeedsKey: true,
		Models: []string{"gpt-5.1", "gpt-5-mini", "gpt-4.1", "gpt-4o"},
		Docs:   "https://platform.openai.com/api-keys",
	},
	{
		ID: "gemini", Name: "Google Gemini", Kind: "gemini",
		EnvKey: "GEMINI_API_KEY", BaseURL: "https://generativelanguage.googleapis.com/v1beta", NeedsKey: true,
		Models: []string{"gemini-4-hydrogen", "gemini-3.8-flash", "gemini-3.6-flash", "gemini-3.5-flash-lite", "gemini-3.1-flash-lite"},
		Docs:   "https://aistudio.google.com/apikey",
	},
	{
		ID: "openrouter", Name: "OpenRouter", Kind: "openai",
		EnvKey: "OPENROUTER_API_KEY", BaseURL: "https://openrouter.ai/api/v1", NeedsKey: true,
		Models: []string{
			"z-ai/glm-5.3:free",
			"~z-ai/glm-latest:free",
			"nvidia/nemotron-3-ultra-550b-a55b:free",
			"nvidia/nemotron-3.5-super-vl:free",
			"nvidia/nemotron-3.5-lightning:free",
			"prime-intellect/intellect-4:free",
			"~recursive/flint-latest:free",
			"recursive/flint-v1.1:free",
			"scaledown/toolcall:free",
			"particle-ai/particle-1:free",
			"google/gemma-4-31b-it:free",
			"google/gemma-4-26b-a4b-it:free",
			"openrouter/free",
		},
		Docs: "https://openrouter.ai/keys",
	},
	// Keyless free providers: no API key is needed, so a fresh install can
	// pick a model and start vibe coding immediately. An optional key can be
	// added in Settings to lift per-IP limits or use personal quotas.
	// Only models verified to handle agent tool calling with solid coding
	// quality are listed here.
	{
		ID: "kilo", Name: "Kilo AI Gateway", Kind: "openai",
		BaseURL: "https://ai-gateway.kilo.ai/api/v1", NeedsKey: false,
		Models: []string{
			"kilo-auto/free",
			"reflection/beam-contributor",
			"nvidia/nemotron-3.5-super-vl:free",
			"nvidia/nemotron-3.5-lightning:free",
		},
	},
	{
		ID: "vireonix", Name: "Vireonix", Kind: "openai",
		BaseURL: "https://vireonix.ai/v1", NeedsKey: false,
		Models: []string{"auto"},
	},
	{
		ID: "flm", Name: "FLM", Kind: "openai",
		BaseURL: "https://flm.stonech.at/v1", NeedsKey: false,
		Models: []string{"auto"},
	},
	// Free-account providers with exact DeepSeek V4.1 Flash (and peers).
	// They need a free API key (no card), so they stay hidden from the model
	// picker until a key is added in Settings.
	{
		ID: "dlnew", Name: "dl.new", Kind: "openai",
		EnvKey: "DL_API_KEY", BaseURL: "https://api.dl.new/v1", NeedsKey: true,
		Models: []string{"deepseek/deepseek-v4.1-flash-1214"},
		Docs:   "https://dl.new/keys",
	},
	{
		ID: "inferaft", Name: "Inferaft", Kind: "openai",
		EnvKey: "INFERAFT_API_KEY", BaseURL: "https://inferaft.com/v1", NeedsKey: true,
		Models: []string{"deepseek-v4.1-flash"},
		Docs:   "https://inferaft.com/dashboard/keys",
	},
	{
		ID: "tokenharbor", Name: "Token Harbor", Kind: "openai",
		EnvKey: "TOKENHARBOR_API_KEY", BaseURL: "https://tokenharbor.ai/v1", NeedsKey: true,
		Models: []string{"deepseek-v4.1-flash:free", "mimo-v2.6-flash:free"},
		Docs:   "https://tokenharbor.ai/signup?next=/dashboard/api-keys",
	},
	{
		ID: "aethercomputee", Name: "AetherComputee", Kind: "openai",
		EnvKey: "AETHERCOMPUTEE_API_KEY", BaseURL: "https://api.aethercomputee.com/v1", NeedsKey: true,
		Models: []string{"deepseek-v4.1-flash", "glm-5.4", "glm-5.3-flash", "mimo-2.6-flash"},
		Docs:   "https://aethercomputee.com/signup",
	},
	{
		ID: "orcarouter", Name: "OrcaRouter", Kind: "openai",
		EnvKey: "ORCAROUTER_API_KEY", BaseURL: "https://api.orcarouter.ai/v1", NeedsKey: true,
		Models: []string{"deepseek/deepseek-v4.1-flash-1214-free", "z-ai/glm-5.3-flash-free"},
		Docs:   "https://www.orcarouter.ai/console",
	},
	{
		ID: "deepseek", Name: "DeepSeek", Kind: "openai",
		EnvKey: "DEEPSEEK_API_KEY", BaseURL: "https://api.deepseek.com/v1", NeedsKey: true,
		Models: []string{"deepseek-chat", "deepseek-reasoner"},
		Docs:   "https://platform.deepseek.com/api_keys",
	},
	{
		ID: "xai", Name: "xAI", Kind: "openai",
		EnvKey: "XAI_API_KEY", BaseURL: "https://api.x.ai/v1", NeedsKey: true,
		Models: []string{"grok-4", "grok-3-mini"},
		Docs:   "https://console.x.ai",
	},
	{
		ID: "groq", Name: "Groq", Kind: "openai",
		EnvKey: "GROQ_API_KEY", BaseURL: "https://api.groq.com/openai/v1", NeedsKey: true,
		Docs: "https://console.groq.com/keys",
	},
	{
		ID: "mistral", Name: "Mistral AI", Kind: "openai",
		EnvKey: "MISTRAL_API_KEY", BaseURL: "https://api.mistral.ai/v1", NeedsKey: true,
		Models: []string{"mistral-large-latest", "codestral-latest", "mistral-small-latest"},
		Docs:   "https://console.mistral.ai/api-keys",
	},
	{
		ID: "together", Name: "Together AI", Kind: "openai",
		EnvKey: "TOGETHER_API_KEY", BaseURL: "https://api.together.xyz/v1", NeedsKey: true,
		Docs: "https://api.together.ai/settings/api-keys",
	},
	{
		ID: "ollama", Name: "Ollama", Kind: "openai",
		BaseURL: "http://localhost:11434/v1", Local: true,
	},
	{
		ID: "lmstudio", Name: "LM Studio", Kind: "openai",
		BaseURL: "http://localhost:1234/v1", Local: true,
	},
	{
		ID: "custom", Name: "Custom API", Kind: "openai",
	},
}

// genericHostLabels are sub-domain prefixes that describe the role of a host
// rather than the service itself ("api.reformboss.com" → "reformboss").
var genericHostLabels = map[string]bool{
	"api": true, "www": true, "gateway": true, "proxy": true, "llm": true, "ai": true, "openai": true, "v1": true,
}

// ProviderNameFromURL derives a short service name from an API base URL:
// "https://api.reformboss.com/v1" → "reformboss",
// "https://api.tokenrouter.com/v1" → "tokenrouter". IP addresses and
// single-label hosts (localhost) keep their port so several local servers stay
// distinguishable; an empty string means no usable host.
func ProviderNameFromURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" {
		return ""
	}
	if net.ParseIP(host) != nil || !strings.Contains(host, ".") {
		if port := u.Port(); port != "" {
			return host + ":" + port
		}
		return host
	}
	labels := strings.Split(host, ".")
	for len(labels) > 2 && genericHostLabels[labels[0]] {
		labels = labels[1:]
	}
	return labels[0]
}

// DisplayNameForURL is DisplayName for an already resolved endpoint.
func DisplayNameForURL(preset Preset, baseURL string) string {
	if preset.ID != "custom" {
		return preset.Name
	}
	if name := ProviderNameFromURL(baseURL); name != "" {
		return name
	}
	return preset.Name
}

// DisplayName returns the provider name shown in the UI and in error messages.
// Built-in providers keep their catalog name; the generic "custom" slot is
// named after the service its Base URL points at ("reformboss", "tokenrouter",
// …) so the composer and provider list never show a faceless "Custom API" once
// an endpoint is configured.
func DisplayName(preset Preset, pc config.ProviderConfig) string {
	if preset.ID != "custom" {
		return preset.Name
	}
	base := strings.TrimSpace(pc.BaseURL)
	if base == "" {
		base = preset.BaseURL
	}
	if name := ProviderNameFromURL(base); name != "" {
		return name
	}
	return preset.Name
}

// Presets returns the provider catalog in display order.
func Presets() []Preset {
	out := make([]Preset, len(presets))
	copy(out, presets)
	return out
}

// PresetByID looks up a catalog entry.
func PresetByID(id string) (Preset, bool) {
	for _, p := range presets {
		if p.ID == id {
			return p, true
		}
	}
	return Preset{}, false
}

func storedKeys(pc config.ProviderConfig) []string {
	seen := map[string]bool{}
	out := []string{}
	add := func(k string) {
		k = strings.TrimSpace(k)
		if k == "" || seen[k] {
			return
		}
		seen[k] = true
		out = append(out, k)
	}
	add(pc.APIKey)
	for _, k := range pc.APIKeys {
		add(k)
	}
	return out
}

// ConfigKeys returns every API key available for a provider in priority order:
// the primary stored key, additional stored keys, and finally the provider's
// environment variable. Duplicates and blank values are skipped.
func ConfigKeys(preset Preset, pc config.ProviderConfig) []string {
	keys := storedKeys(pc)
	if preset.EnvKey != "" {
		if v := strings.TrimSpace(os.Getenv(preset.EnvKey)); v != "" {
			seen := false
			for _, k := range keys {
				if k == v {
					seen = true
					break
				}
			}
			if !seen {
				keys = append(keys, v)
			}
		}
	}
	return keys
}

// ResolveConfig merges user settings with catalog defaults and environment
// variables. keySource is "config", "env" or "".
func ResolveConfig(preset Preset, pc config.ProviderConfig) (baseURL, apiKey, keySource string) {
	stored := storedKeys(pc)
	if len(stored) > 0 {
		apiKey = stored[0]
		keySource = "config"
	} else if preset.EnvKey != "" {
		if v := strings.TrimSpace(os.Getenv(preset.EnvKey)); v != "" {
			apiKey = v
			keySource = "env"
		}
	}
	baseURL = strings.TrimRight(strings.TrimSpace(pc.BaseURL), "/")
	if baseURL == "" {
		baseURL = preset.BaseURL
	}
	return baseURL, apiKey, keySource
}

// MergeModels returns preset + custom + live model ids without duplicates,
// preserving order.
func MergeModels(preset, custom, live []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, list := range [][]string{preset, custom, live} {
		for _, m := range list {
			m = strings.TrimSpace(m)
			if m == "" || seen[m] {
				continue
			}
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}
