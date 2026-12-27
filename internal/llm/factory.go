package llm

import "fmt"

// New instantiates a provider for the given API dialect.
func New(kind string, o Options) (Provider, error) {
	switch kind {
	case "openai":
		return NewOpenAI(o), nil
	case "anthropic":
		return NewAnthropic(o), nil
	case "gemini":
		return NewGemini(o), nil
	}
	return nil, fmt.Errorf("unknown provider kind %q", kind)
}
