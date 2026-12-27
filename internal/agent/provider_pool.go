package agent

import (
	"context"
	"errors"
	"fmt"
	"time"

	"bivir.local/code/internal/llm"
)

var (
	poolMinRetryWait      = 1 * time.Second
	poolDefaultRetryWait  = 1500 * time.Millisecond
	poolMaxRetryWait      = 8 * time.Second
	poolTransientBaseWait = 1500 * time.Millisecond
	poolTransientMaxWait  = 12 * time.Second
)

// limitError marks a failure where the user's own quota or rate limit is
// exhausted after every configured API key was tried. The agent loop must not
// auto-resume after it: waiting or retrying cannot help until the limit resets
// or another key is added.
type limitError struct {
	msg string
	err error
}

func (e *limitError) Error() string { return e.msg }
func (e *limitError) Unwrap() error { return e.err }

// overloadError marks transient upstream throttling/overload. The user's quota
// was not charged, so the agent loop may safely try the request again later.
type overloadError struct {
	msg string
	err error
}

func (e *overloadError) Error() string { return e.msg }
func (e *overloadError) Unwrap() error { return e.err }

// providerPool wraps one provider configured with several API keys. Requests
// start from the last working key; when a key is rate-limited (HTTP 429), has
// no quota or is rejected, the pool automatically retries with the next key
// before any output has been streamed. If every key is rate-limited the pool
// waits (honouring Retry-After when present) and tries again; transient
// upstream throttling (bad_response_status_code / "Please try again later")
// gets several backed-off rounds because the user's own quota is not spent.
type providerPool struct {
	mgr        *Manager
	providerID string
	preset     llm.Preset
	name       string // display name (for "custom": derived from the Base URL)
	keys       []string
	providers  []llm.Provider
}

func newProviderPool(m *Manager, id string, preset llm.Preset, baseURL string, keys []string) (*providerPool, error) {
	name := llm.DisplayNameForURL(preset, baseURL)
	pool := &providerPool{mgr: m, providerID: id, preset: preset, name: name, keys: keys}
	if len(keys) == 0 {
		p, err := llm.New(preset.Kind, llm.Options{BaseURL: baseURL, Name: name})
		if err != nil {
			return nil, err
		}
		pool.providers = []llm.Provider{p}
		return pool, nil
	}
	for _, key := range keys {
		p, err := llm.New(preset.Kind, llm.Options{BaseURL: baseURL, APIKey: key, Name: name})
		if err != nil {
			return nil, err
		}
		pool.providers = append(pool.providers, p)
	}
	return pool, nil
}

// Name returns the provider's display name.
func (p *providerPool) Name() string { return p.name }

func (p *providerPool) startIndex() int {
	n := len(p.providers)
	if n <= 1 || p.mgr == nil {
		return 0
	}
	idx := p.mgr.providerKeyStart(p.providerID, n)
	if idx < 0 || idx >= n {
		return 0
	}
	return idx
}

func (p *providerPool) markGood(idx int) {
	if p.mgr != nil {
		p.mgr.setProviderKey(p.providerID, idx, len(p.providers))
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (p *providerPool) Stream(ctx context.Context, req llm.Request, emit func(llm.Event)) (llm.Turn, error) {
	n := len(p.providers)
	start := p.startIndex()
	var keyErr, rateErr, transientErr error
	var retryWait time.Duration
	const maxRoundsLimit = 4

	for round := 0; round < maxRoundsLimit; round++ {
		rateLimited := false
		upstreamOnly := true
		for i := 0; i < n; i++ {
			if ctx.Err() != nil {
				return llm.Turn{}, ctx.Err()
			}
			idx := (start + i) % n
			emitted := false
			guarded := func(ev llm.Event) {
				emitted = true
				if emit != nil {
					emit(ev)
				}
			}
			turn, err := p.providers[idx].Stream(ctx, req, guarded)
			if err == nil {
				p.markGood(idx)
				return turn, nil
			}
			if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				if ctx.Err() != nil {
					return turn, ctx.Err()
				}
				return turn, err
			}
			keyErr = err
			if emitted {
				// Output has already reached the user: retrying with another key
				// would duplicate the partial reply, so surface the error instead.
				return turn, err
			}
			if llm.IsRateLimit(err) {
				rateLimited = true
				if llm.IsUpstreamThrottle(err) {
					transientErr = err
				} else {
					upstreamOnly = false
					rateErr = err
				}
				if w := llm.RetryAfterOf(err); w > retryWait {
					retryWait = w
				}
				continue // try the next API key right away
			}
			if llm.IsKeyFailure(err) {
				upstreamOnly = false
				continue // invalid / revoked / no-quota key: try the next one
			}
			// Not a key-specific failure (network, bad request, …).
			return turn, err
		}
		if !rateLimited {
			break
		}
		allowed := 2
		if upstreamOnly {
			if n == 1 {
				allowed = 4
			} else {
				allowed = 3
			}
		} else if n == 1 {
			allowed = 3
		}
		if round+1 >= allowed {
			break
		}
		var wait time.Duration
		if upstreamOnly {
			wait = retryWait
			if wait <= 0 {
				wait = poolTransientBaseWait * time.Duration(1<<uint(round))
			}
			if wait < poolMinRetryWait {
				wait = poolMinRetryWait
			}
			if wait > poolTransientMaxWait {
				wait = poolTransientMaxWait
			}
		} else {
			wait = retryWait
			if wait <= 0 {
				wait = poolDefaultRetryWait * time.Duration(round+1)
			}
			if wait < poolMinRetryWait {
				wait = poolMinRetryWait
			}
			if wait > poolMaxRetryWait {
				wait = poolMaxRetryWait
			}
		}
		if !sleepCtx(ctx, wait) {
			return llm.Turn{}, ctx.Err()
		}
		start = p.startIndex()
	}
	if rateErr != nil {
		return llm.Turn{}, p.rateLimitError(rateErr)
	}
	if transientErr != nil {
		return llm.Turn{}, p.overloadedError(transientErr)
	}
	if keyErr != nil {
		return llm.Turn{}, keyErr
	}
	return llm.Turn{}, fmt.Errorf("%s: request failed", p.name)
}

func (p *providerPool) rateLimitError(err error) error {
	n := len(p.keys)
	if n > 1 {
		return &limitError{
			msg: fmt.Sprintf("%s: all %d API keys failed (%s). Add another key or try again later", p.name, n, err.Error()),
			err: err,
		}
	}
	return &limitError{
		msg: fmt.Sprintf("%s: rate limit reached (%s). Wait a bit or add another API key in Settings → Providers", p.name, err.Error()),
		err: err,
	}
}

func (p *providerPool) overloadedError(err error) error {
	return &overloadError{
		msg: fmt.Sprintf("%s: provider is temporarily overloaded or throttling requests (%s). Your quota was not charged — try again later or pick another model", p.name, err.Error()),
		err: err,
	}
}

// Models lists the provider's models, rotating to the next key if one is
// rejected or rate-limited.
func (p *providerPool) Models(ctx context.Context) ([]string, error) {
	n := len(p.providers)
	start := p.startIndex()
	var lastErr error
	for i := 0; i < n; i++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		idx := (start + i) % n
		models, err := p.providers[idx].Models(ctx)
		if err == nil {
			p.markGood(idx)
			return models, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !llm.IsKeyFailure(err) {
			return nil, err
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("%s: no API keys configured", p.name)
}
