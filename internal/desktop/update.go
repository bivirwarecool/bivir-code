package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultUpdateRepo   = "bivirwarecool/bivir-code"
	updateInstallerName = "bivir-setup.exe"
	updateChecksumName  = "SHA256SUMS.txt"
	updateCheckTTL      = 10 * time.Minute
	updateMaxJSONBytes  = 2 << 20
)

// Update tunables; tests replace them with local servers/fakes.
var (
	updateHTTP           = &http.Client{Timeout: 25 * time.Second}
	updateDownloadClient = &http.Client{}
	updateLaunch         = launchUpdateInstaller
	updateExitDelay      = 900 * time.Millisecond
	updateProgressEvery  = 150 * time.Millisecond
)

// updateInfo describes the result of a release check. Errors are reported in
// band (Error) so background checks stay quiet in the UI.
type updateInfo struct {
	Current     string `json:"current"`
	Latest      string `json:"latest,omitempty"`
	Available   bool   `json:"available"`
	URL         string `json:"url,omitempty"`
	Notes       string `json:"notes,omitempty"`
	PublishedAt string `json:"published_at,omitempty"`
	AssetName   string `json:"asset_name,omitempty"`
	AssetURL    string `json:"asset_url,omitempty"`
	AssetSize   int64  `json:"asset_size,omitempty"`
	ChecksumURL string `json:"checksum_url,omitempty"`
	Error       string `json:"error,omitempty"`
	CheckedAt   int64  `json:"checked_at,omitempty"`
}

// updateManager looks up the latest GitHub release and, on request, downloads
// its installer and launches it silently.
type updateManager struct {
	version string
	push    func(v any)

	checkMu sync.Mutex // serialises release lookups

	mu        sync.Mutex
	info      updateInfo
	checkedAt time.Time
	busy      bool
}

func newUpdateManager(version string, push func(v any)) *updateManager {
	return &updateManager{version: strings.TrimSpace(version), push: push}
}

// updateRepo returns the GitHub repository releases are read from. It can be
// overridden with BIVIR_UPDATE_REPO (owner/name) for forks and tests.
func updateRepo() string {
	if v := strings.TrimSpace(os.Getenv("BIVIR_UPDATE_REPO")); v != "" {
		return v
	}
	return defaultUpdateRepo
}

// updateAPIBase returns the GitHub API root; BIVIR_UPDATE_API overrides it.
func updateAPIBase() string {
	if v := strings.TrimSpace(os.Getenv("BIVIR_UPDATE_API")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "https://api.github.com"
}

// updateDownloadDir is where the installer of a new release is saved.
// BIVIR_UPDATE_DIR overrides it (used by tests).
func updateDownloadDir() string {
	if v := strings.TrimSpace(os.Getenv("BIVIR_UPDATE_DIR")); v != "" {
		return v
	}
	return filepath.Join(os.TempDir(), "bivir-update")
}

// Check returns the cached release information when it is fresh, otherwise it
// asks GitHub for the latest release.
func (m *updateManager) Check(ctx context.Context, force bool) (updateInfo, error) {
	if info, ok := m.cached(force); ok {
		return info, nil
	}
	m.checkMu.Lock()
	defer m.checkMu.Unlock()
	if info, ok := m.cached(force); ok {
		return info, nil
	}
	info, err := m.fetchLatest(ctx)
	if err != nil {
		return updateInfo{Current: m.version, Error: err.Error()}, err
	}
	m.mu.Lock()
	m.info = info
	m.checkedAt = time.Now()
	m.mu.Unlock()
	return info, nil
}

func (m *updateManager) cached(force bool) (updateInfo, bool) {
	if force {
		return updateInfo{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.checkedAt.IsZero() || time.Since(m.checkedAt) >= updateCheckTTL {
		return updateInfo{}, false
	}
	return m.info, true
}

func (m *updateManager) fetchLatest(ctx context.Context) (updateInfo, error) {
	info := updateInfo{Current: m.version}
	endpoint := updateAPIBase() + "/repos/" + updateRepo() + "/releases/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return info, fmt.Errorf("не удалось проверить обновления: %v", err)
	}
	req.Header.Set("User-Agent", "bivir-code/"+m.version)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := updateHTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return info, fmt.Errorf("не удалось проверить обновления: %v", ctx.Err())
		}
		return info, fmt.Errorf("не удалось проверить обновления: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return info, fmt.Errorf("не удалось проверить обновления: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, updateMaxJSONBytes+1))
	if err != nil {
		return info, fmt.Errorf("не удалось проверить обновления: %v", err)
	}
	if int64(len(data)) > updateMaxJSONBytes {
		return info, errors.New("не удалось проверить обновления: слишком большой ответ")
	}
	var rel struct {
		TagName     string `json:"tag_name"`
		HTMLURL     string `json:"html_url"`
		Body        string `json:"body"`
		PublishedAt string `json:"published_at"`
		Draft       bool   `json:"draft"`
		Prerelease  bool   `json:"prerelease"`
		Assets      []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
			Size               int64  `json:"size"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(data, &rel); err != nil {
		return info, fmt.Errorf("не удалось проверить обновления: %v", err)
	}
	latest := normalizeVersion(rel.TagName)
	info.Latest = latest
	info.URL = rel.HTMLURL
	info.Notes = strings.TrimSpace(rel.Body)
	info.PublishedAt = rel.PublishedAt
	info.CheckedAt = time.Now().UnixMilli()
	if rel.Draft || rel.Prerelease {
		// releases/latest never returns these; never offer them as updates.
		return info, nil
	}
	info.Available = latest != "" && compareVersions(latest, m.version) > 0
	for _, a := range rel.Assets {
		name := strings.ToLower(strings.TrimSpace(a.Name))
		if a.BrowserDownloadURL == "" {
			continue
		}
		switch name {
		case updateInstallerName:
			info.AssetName = a.Name
			info.AssetURL = a.BrowserDownloadURL
			info.AssetSize = a.Size
		case strings.ToLower(updateChecksumName), updateInstallerName + ".sha256":
			info.ChecksumURL = a.BrowserDownloadURL
		}
	}
	return info, nil
}

func (b *Backend) rpcUpdateCheck(payload json.RawMessage) (any, error) {
	var in struct {
		Force bool `json:"force"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if b.update == nil {
		return updateInfo{Current: b.opt.Version}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	info, err := b.update.Check(ctx, in.Force)
	if err != nil {
		// A failed check is advisory: report it in-band so background checks
		// stay silent and only manual checks show the reason.
		return updateInfo{Current: b.opt.Version, Error: info.Error, CheckedAt: time.Now().UnixMilli()}, nil
	}
	return info, nil
}

// rpcUpdateInstall downloads the installer of the latest release and starts it
// silently in the background; progress is pushed as {"type":"update"} events.
func (b *Backend) rpcUpdateInstall(payload json.RawMessage) (any, error) {
	var in struct {
		Version string `json:"version"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	m := b.update
	if m == nil {
		return nil, errors.New("обновление недоступно")
	}
	m.mu.Lock()
	busy := m.busy
	m.mu.Unlock()
	if busy {
		return nil, errors.New("обновление уже устанавливается")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	info, err := m.Check(ctx, false)
	cancel()
	if err != nil {
		return nil, err
	}
	if !info.Available {
		return nil, errors.New("новая версия не найдена")
	}
	if strings.TrimSpace(info.AssetURL) == "" {
		return nil, errors.New("для релиза не найден установщик")
	}
	m.mu.Lock()
	if m.busy {
		m.mu.Unlock()
		return nil, errors.New("обновление уже устанавливается")
	}
	m.busy = true
	m.mu.Unlock()
	go b.runUpdateInstall(info)
	return map[string]any{"started": true, "version": info.Latest}, nil
}

func (m *updateManager) pushEvent(phase, version string, extra map[string]any) {
	if m.push == nil {
		return
	}
	ev := map[string]any{"type": "update", "phase": phase, "version": version}
	for k, v := range extra {
		ev[k] = v
	}
	m.push(ev)
}

func (m *updateManager) fail(version, message string) {
	m.pushEvent("error", version, map[string]any{"message": message})
}

func (b *Backend) runUpdateInstall(info updateInfo) {
	m := b.update
	defer func() {
		m.mu.Lock()
		m.busy = false
		m.mu.Unlock()
	}()
	m.pushEvent("downloading", info.Latest, map[string]any{"progress": 0})

	dir := updateDownloadDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		m.fail(info.Latest, fmt.Sprintf("не удалось создать папку обновления: %v", err))
		return
	}
	target := filepath.Join(dir, "bivir-setup-"+safeVersionName(info.Latest)+".exe")
	part := target + ".part"
	_ = os.Remove(part)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	if err := m.downloadInstaller(ctx, info, part); err != nil {
		_ = os.Remove(part)
		m.fail(info.Latest, err.Error())
		return
	}
	_ = os.Remove(target)
	if err := os.Rename(part, target); err != nil {
		_ = os.Remove(part)
		m.fail(info.Latest, fmt.Sprintf("не удалось сохранить обновление: %v", err))
		return
	}
	m.pushEvent("installing", info.Latest, nil)
	if err := updateLaunch(target); err != nil {
		_ = os.Remove(target)
		m.fail(info.Latest, fmt.Sprintf("не удалось запустить установщик: %v", err))
		return
	}
	m.pushEvent("restarting", info.Latest, nil)
	// Give the UI a moment to show the restarting state, then close so the
	// silent installer can replace files and relaunch the new version.
	time.Sleep(updateExitDelay)
	if b.opt.WindowControl != nil {
		_, _ = b.opt.WindowControl("close")
	}
}

// downloadInstaller streams the release asset to dest, pushes progress and
// verifies the size and (when the release ships SHA256SUMS.txt) the checksum.
func (m *updateManager) downloadInstaller(ctx context.Context, info updateInfo, dest string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.AssetURL, nil)
	if err != nil {
		return fmt.Errorf("не удалось скачать обновление: %v", err)
	}
	req.Header.Set("User-Agent", "bivir-code/"+m.version)
	resp, err := updateDownloadClient.Do(req)
	if err != nil {
		return fmt.Errorf("не удалось скачать обновление: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("не удалось скачать обновление: HTTP %d", resp.StatusCode)
	}
	total := resp.ContentLength
	if total <= 0 {
		total = info.AssetSize
	}
	f, err := os.Create(dest)
	if err != nil {
		return fmt.Errorf("не удалось сохранить обновление: %v", err)
	}
	sum := sha256.New()
	var written int64
	lastPush := time.Time{}
	lastPct := -1
	buf := make([]byte, 64<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				_ = f.Close()
				return fmt.Errorf("не удалось сохранить обновление: %v", werr)
			}
			_, _ = sum.Write(buf[:n])
			written += int64(n)
			if total > 0 && written > total {
				_ = f.Close()
				return errors.New("размер загруженного файла не совпадает")
			}
			pct := 0
			if total > 0 {
				pct = int(written * 100 / total)
				if pct > 99 && written < total {
					pct = 99
				}
			}
			now := time.Now()
			if pct != lastPct || now.Sub(lastPush) >= updateProgressEvery {
				lastPct = pct
				lastPush = now
				m.pushEvent("downloading", info.Latest, map[string]any{"progress": pct, "received": written, "total": total})
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = f.Close()
			return fmt.Errorf("не удалось скачать обновление: %v", rerr)
		}
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("не удалось сохранить обновление: %v", err)
	}
	if info.AssetSize > 0 && written != info.AssetSize {
		return errors.New("размер загруженного файла не совпадает")
	}
	if strings.TrimSpace(info.ChecksumURL) != "" {
		want, err := m.fetchChecksum(ctx, info)
		if err != nil {
			return err
		}
		if want != "" && !strings.EqualFold(hex.EncodeToString(sum.Sum(nil)), want) {
			return errors.New("контрольная сумма обновления не совпадает")
		}
	}
	m.pushEvent("downloading", info.Latest, map[string]any{"progress": 100, "received": written, "total": total})
	return nil
}

// fetchChecksum downloads the release checksum file and returns the SHA-256
// hex digest listed for the installer ("" when the file has no entry for it).
func (m *updateManager) fetchChecksum(ctx context.Context, info updateInfo) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.ChecksumURL, nil)
	if err != nil {
		return "", fmt.Errorf("не удалось получить контрольную сумму обновления: %v", err)
	}
	req.Header.Set("User-Agent", "bivir-code/"+m.version)
	resp, err := updateDownloadClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("не удалось получить контрольную сумму обновления: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("не удалось получить контрольную сумму обновления: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return "", fmt.Errorf("не удалось получить контрольную сумму обновления: %v", err)
	}
	assetName := strings.ToLower(updateInstallerName)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) == 0 {
			continue
		}
		sum := strings.ToLower(fields[0])
		if len(sum) != 64 || !isHexString(sum) {
			continue
		}
		if len(fields) == 1 {
			return sum, nil
		}
		name := strings.ToLower(strings.TrimPrefix(fields[len(fields)-1], "*"))
		if name == assetName || strings.HasSuffix(name, "/"+assetName) {
			return sum, nil
		}
	}
	return "", nil
}

func isHexString(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// safeVersionName keeps a release version usable as a file name component.
func safeVersionName(v string) string {
	v = strings.TrimSpace(v)
	var sb strings.Builder
	for _, r := range v {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '.', r == '-', r == '_':
			sb.WriteRune(r)
		}
	}
	if sb.Len() == 0 {
		return "latest"
	}
	return sb.String()
}

// normalizeVersion strips surrounding spaces and a leading "v"/"V".
func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	return strings.TrimSpace(v)
}

type parsedVersion struct {
	nums [3]int
	pre  string
	ok   bool
}

func parseVersion(v string) parsedVersion {
	s := normalizeVersion(v)
	if s == "" {
		return parsedVersion{}
	}
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	var p parsedVersion
	if i := strings.IndexByte(s, '-'); i >= 0 {
		p.pre = s[i+1:]
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return parsedVersion{}
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return parsedVersion{}
		}
		p.nums[i] = n
	}
	p.ok = true
	return p
}

// compareVersions orders two version strings ("v0.2.0", "0.2.0-beta.1").
// Pre-releases sort before the matching final release.
func compareVersions(a, b string) int {
	pa, pb := parseVersion(a), parseVersion(b)
	if !pa.ok && !pb.ok {
		return strings.Compare(normalizeVersion(a), normalizeVersion(b))
	}
	if !pa.ok {
		return -1
	}
	if !pb.ok {
		return 1
	}
	for i := 0; i < 3; i++ {
		if pa.nums[i] != pb.nums[i] {
			if pa.nums[i] < pb.nums[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case pa.pre == pb.pre:
		return 0
	case pa.pre == "":
		return 1
	case pb.pre == "":
		return -1
	case pa.pre < pb.pre:
		return -1
	default:
		return 1
	}
}
