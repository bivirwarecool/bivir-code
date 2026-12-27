package desktop

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.2.0", "0.1.0", 1},
		{"v0.2.0", "0.1.0", 1},
		{"0.1.0", "0.1.0", 0},
		{"v0.1.0", "0.1.0", 0},
		{"0.1.0", "0.1.1", -1},
		{"0.10.0", "0.9.9", 1},
		{"1.0", "0.9.9", 1},
		{"0.2", "0.2.0", 0},
		{"0.2.0-beta.1", "0.2.0", -1},
		{"0.2.0", "0.2.0-rc.1", 1},
		{"0.2.0-beta.1", "0.2.0-beta.2", -1},
		{"0.2.0+build.5", "0.2.0", 0},
		{"0.2.0", "nightly", 1},
		{"nightly", "0.2.0", -1},
	}
	for _, tc := range cases {
		if got := compareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
	if got := normalizeVersion("  v0.2.1  "); got != "0.2.1" {
		t.Errorf("normalizeVersion = %q", got)
	}
	if got := safeVersionName("0.2.0-beta+1"); got != "0.2.0-beta1" {
		t.Errorf("safeVersionName = %q", got)
	}
	if got := safeVersionName("../../evil"); strings.ContainsAny(got, `/\`) || got == "" {
		t.Errorf("safeVersionName unsafe = %q", got)
	}
}

func updateReleaseJSON(t *testing.T, tag, baseURL string, size int64, prerelease bool) string {
	t.Helper()
	rel := map[string]any{
		"tag_name":     tag,
		"html_url":     "https://github.com/acme/bivir-code/releases/tag/" + tag,
		"body":         "Release notes for " + tag,
		"published_at": "2026-12-27T20:00:00Z",
		"draft":        false,
		"prerelease":   prerelease,
		"assets": []map[string]any{
			{"name": "bivir-setup.exe", "browser_download_url": baseURL + "/download/bivir-setup.exe", "size": size},
			{"name": "SHA256SUMS.txt", "browser_download_url": baseURL + "/download/SHA256SUMS.txt", "size": 90},
		},
	}
	data, err := json.Marshal(rel)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestUpdateCheckAndCache(t *testing.T) {
	var hits atomic.Int32
	var mu sync.Mutex
	var gotUA, gotAccept string
	var rel atomic.Value
	var status atomic.Int32
	status.Store(http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/bivir-code/releases/latest" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		mu.Lock()
		gotUA, gotAccept = r.Header.Get("User-Agent"), r.Header.Get("Accept")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if code := int(status.Load()); code != http.StatusOK {
			w.WriteHeader(code)
			_, _ = io.WriteString(w, `{"message":"boom"}`)
			return
		}
		_, _ = io.WriteString(w, rel.Load().(string))
	}))
	defer srv.Close()
	t.Setenv("BIVIR_UPDATE_API", srv.URL+"/")
	t.Setenv("BIVIR_UPDATE_REPO", "acme/bivir-code")

	h := newHarness(t)
	h.b.opt.Version = "0.1.0"
	h.b.update.version = "0.1.0"

	rel.Store(updateReleaseJSON(t, "v0.2.0", srv.URL, 4242, false))
	var info updateInfo
	if err := h.call("update.check", map[string]any{}, &info); err != nil {
		t.Fatalf("update.check: %v", err)
	}
	if !info.Available || info.Latest != "0.2.0" || info.Current != "0.1.0" {
		t.Fatalf("unexpected info: %+v", info)
	}
	if info.AssetURL != srv.URL+"/download/bivir-setup.exe" || info.AssetSize != 4242 || info.AssetName != "bivir-setup.exe" {
		t.Fatalf("installer asset not resolved: %+v", info)
	}
	if info.ChecksumURL != srv.URL+"/download/SHA256SUMS.txt" || info.URL == "" || info.Notes == "" {
		t.Fatalf("checksum/release metadata missing: %+v", info)
	}
	mu.Lock()
	if !strings.HasPrefix(gotUA, "bivir-code/0.1.0") || gotAccept != "application/vnd.github+json" {
		t.Fatalf("headers: ua=%q accept=%q", gotUA, gotAccept)
	}
	mu.Unlock()

	// Cached: a second check does not hit the network.
	rel.Store(updateReleaseJSON(t, "v0.3.0", srv.URL, 4242, false))
	if err := h.call("update.check", nil, &info); err != nil || info.Latest != "0.2.0" || hits.Load() != 1 {
		t.Fatalf("second check should be cached: latest=%q hits=%d err=%v", info.Latest, hits.Load(), err)
	}
	// Force refreshes.
	if err := h.call("update.check", map[string]any{"force": true}, &info); err != nil || info.Latest != "0.3.0" || hits.Load() != 2 {
		t.Fatalf("forced check: latest=%q hits=%d err=%v", info.Latest, hits.Load(), err)
	}

	// Same version → no update.
	rel.Store(updateReleaseJSON(t, "v0.1.0", srv.URL, 4242, false))
	if err := h.call("update.check", map[string]any{"force": true}, &info); err != nil || info.Available || info.Latest != "0.1.0" {
		t.Fatalf("same version must not be offered: %+v err=%v", info, err)
	}
	// Older version → no update.
	rel.Store(updateReleaseJSON(t, "v0.0.9", srv.URL, 4242, false))
	if err := h.call("update.check", map[string]any{"force": true}, &info); err != nil || info.Available {
		t.Fatalf("older release must not be offered: %+v err=%v", info, err)
	}
	// Pre-release → never offered.
	rel.Store(updateReleaseJSON(t, "v9.0.0-rc.1", srv.URL, 4242, true))
	if err := h.call("update.check", map[string]any{"force": true}, &info); err != nil || info.Available || info.Latest != "9.0.0-rc.1" {
		t.Fatalf("prerelease must not be offered: %+v err=%v", info, err)
	}

	// API failures are reported in-band (no RPC error) so background checks
	// stay quiet.
	rel.Store(updateReleaseJSON(t, "v0.2.0", srv.URL, 4242, false))
	status.Store(http.StatusInternalServerError)
	if err := h.call("update.check", map[string]any{"force": true}, &info); err != nil {
		t.Fatalf("failed check must not fail the RPC: %v", err)
	}
	if info.Available || !strings.Contains(info.Error, "не удалось проверить обновления: HTTP 500") {
		t.Fatalf("expected in-band error, got %+v", info)
	}
}

func TestUpdateInstallDownloadsVerifiesAndLaunches(t *testing.T) {
	payload := make([]byte, 256<<10)
	for i := range payload {
		payload[i] = byte(i*31 + 7)
	}
	sum := sha256.Sum256(payload)
	goodSum := hex.EncodeToString(sum[:])

	var badSum atomic.Bool
	var shortBody atomic.Bool
	var assetSize atomic.Int64
	var assetVersion atomic.Value
	assetVersion.Store("v0.2.0")
	assetSize.Store(int64(len(payload)))
	var downloadHits atomic.Int32

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/bivir-code/releases/latest":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, updateReleaseJSON(t, assetVersion.Load().(string), srv.URL, assetSize.Load(), false))
		case "/download/bivir-setup.exe":
			downloadHits.Add(1)
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			if shortBody.Load() {
				_, _ = w.Write(payload[:len(payload)-1024])
				return
			}
			// Write in chunks so progress events fire more than once.
			for off := 0; off < len(payload); off += 32 << 10 {
				end := off + 32<<10
				if end > len(payload) {
					end = len(payload)
				}
				_, _ = w.Write(payload[off:end])
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				time.Sleep(time.Millisecond)
			}
		case "/download/SHA256SUMS.txt":
			if badSum.Load() {
				_, _ = io.WriteString(w, strings.Repeat("0", 64)+"  bivir-setup.exe\n")
				return
			}
			_, _ = io.WriteString(w, goodSum+"  bivir-setup.exe\n"+strings.Repeat("a", 64)+"  other.zip\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv("BIVIR_UPDATE_API", srv.URL)
	t.Setenv("BIVIR_UPDATE_REPO", "acme/bivir-code")
	downloadDir := t.TempDir()
	t.Setenv("BIVIR_UPDATE_DIR", downloadDir)

	oldLaunch, oldDelay, oldEvery := updateLaunch, updateExitDelay, updateProgressEvery
	updateExitDelay, updateProgressEvery = 5*time.Millisecond, time.Millisecond
	var launchMu sync.Mutex
	var launches []string
	var launchErr error
	updateLaunch = func(path string) error {
		launchMu.Lock()
		defer launchMu.Unlock()
		if launchErr != nil {
			return launchErr
		}
		launches = append(launches, path)
		return nil
	}
	t.Cleanup(func() { updateLaunch, updateExitDelay, updateProgressEvery = oldLaunch, oldDelay, oldEvery })

	h := newHarness(t)
	h.b.opt.Version = "0.1.0"
	h.b.update.version = "0.1.0"

	waitAction := func(want string, timeout time.Duration) bool {
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			h.mu.Lock()
			got := h.winAction
			h.mu.Unlock()
			if got == want {
				return true
			}
			time.Sleep(5 * time.Millisecond)
		}
		return false
	}
	phases := func() []string {
		var out []string
		for _, ev := range h.eventsOfType("update") {
			if p, ok := ev["phase"].(string); ok {
				out = append(out, p)
			}
		}
		return out
	}
	waitPhase := func(want string, timeout time.Duration) (map[string]any, bool) {
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			for _, ev := range h.eventsOfType("update") {
				if p, _ := ev["phase"].(string); p == want {
					return ev, true
				}
			}
			time.Sleep(5 * time.Millisecond)
		}
		return nil, false
	}

	// No update yet → install is refused.
	assetVersion.Store("v0.1.0")
	if err := h.call("update.install", nil, nil); err == nil || !strings.Contains(err.Error(), "новая версия не найдена") {
		t.Fatalf("install without update error = %v", err)
	}

	// Happy path.
	assetVersion.Store("v0.2.0")
	var info updateInfo
	if err := h.call("update.check", map[string]any{"force": true}, &info); err != nil || !info.Available {
		t.Fatalf("forced check for 0.2.0 = %+v err=%v", info, err)
	}
	var res struct {
		Started bool   `json:"started"`
		Version string `json:"version"`
	}
	if err := h.call("update.install", map[string]any{"version": "0.2.0"}, &res); err != nil || !res.Started || res.Version != "0.2.0" {
		t.Fatalf("update.install = %+v err=%v", res, err)
	}
	// A second install while busy is refused.
	if err := h.call("update.install", nil, nil); err == nil || !strings.Contains(err.Error(), "уже устанавливается") {
		t.Fatalf("concurrent install error = %v", err)
	}
	if !waitAction("close", 5*time.Second) {
		t.Fatalf("app was not asked to close after launching the installer; phases=%v", phases())
	}
	got := phases()
	joined := strings.Join(got, ",")
	for _, want := range []string{"downloading", "installing", "restarting"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing phase %q in %v", want, got)
		}
	}
	if got[len(got)-1] != "restarting" {
		t.Fatalf("last phase = %q, want restarting (%v)", got[len(got)-1], got)
	}
	if ev, ok := waitPhase("downloading", time.Second); !ok || ev["progress"] == nil {
		t.Fatalf("download progress events missing: %v", got)
	}
	launchMu.Lock()
	if len(launches) != 1 || !strings.HasSuffix(launches[0], "bivir-setup-0.2.0.exe") {
		t.Fatalf("launches = %v", launches)
	}
	launched := launches[0]
	launchMu.Unlock()
	if filepathDir := downloadDir; !strings.HasPrefix(launched, filepathDir) {
		t.Fatalf("installer %q not saved in update dir %q", launched, filepathDir)
	}
	data, err := os.ReadFile(launched)
	if err != nil || len(data) != len(payload) {
		t.Fatalf("saved installer mismatch: len=%d err=%v", len(data), err)
	}
	if sha256.Sum256(data) != sum {
		t.Fatal("saved installer content differs from the served asset")
	}
	if _, err := os.Stat(launched + ".part"); !os.IsNotExist(err) {
		t.Fatalf("partial download left behind: %v", err)
	}

	// Checksum mismatch → error event, installer not launched.
	badSum.Store(true)
	h.mu.Lock()
	h.winAction = ""
	h.mu.Unlock()
	h.mu.Lock()
	h.pushLog = nil
	h.mu.Unlock()
	launchMu.Lock()
	launches = nil
	launchMu.Unlock()
	if err := h.call("update.install", nil, &res); err != nil || !res.Started {
		t.Fatalf("second update.install = %+v err=%v", res, err)
	}
	ev, ok := waitPhase("error", 5*time.Second)
	if !ok || !strings.Contains(ev["message"].(string), "контрольная сумма обновления не совпадает") {
		t.Fatalf("expected checksum error event, got %v (phases=%v)", ev, phases())
	}
	launchMu.Lock()
	if len(launches) != 0 {
		t.Fatalf("installer must not be launched after checksum mismatch: %v", launches)
	}
	launchMu.Unlock()
	if waitAction("close", 60*time.Millisecond) {
		t.Fatal("app must not close after a failed download")
	}
	badSum.Store(false)

	// Size mismatch → error event.
	assetSize.Store(int64(len(payload)) + 999)
	if err := h.call("update.check", map[string]any{"force": true}, &info); err != nil || info.AssetSize != int64(len(payload))+999 {
		t.Fatalf("forced check with mismatched size = %+v err=%v", info, err)
	}
	h.mu.Lock()
	h.pushLog = nil
	h.mu.Unlock()
	if err := h.call("update.install", nil, &res); err != nil || !res.Started {
		t.Fatalf("third update.install = %+v err=%v", res, err)
	}
	ev, ok = waitPhase("error", 5*time.Second)
	if !ok || !strings.Contains(ev["message"].(string), "размер загруженного файла не совпадает") {
		t.Fatalf("expected size error event, got %v (phases=%v)", ev, phases())
	}
	assetSize.Store(int64(len(payload)))
	if err := h.call("update.check", map[string]any{"force": true}, &info); err != nil || info.AssetSize != int64(len(payload)) {
		t.Fatalf("forced check after restoring size = %+v err=%v", info, err)
	}

	// Installer launch failure → error event.
	launchMu.Lock()
	launchErr = errors.New("access denied")
	launchMu.Unlock()
	h.mu.Lock()
	h.pushLog = nil
	h.mu.Unlock()
	if err := h.call("update.install", nil, &res); err != nil || !res.Started {
		t.Fatalf("fourth update.install = %+v err=%v", res, err)
	}
	ev, ok = waitPhase("error", 5*time.Second)
	if !ok || !strings.Contains(ev["message"].(string), "не удалось запустить установщик") {
		t.Fatalf("expected launch error event, got %v (phases=%v)", ev, phases())
	}
	if _, err := os.Stat(launched); !os.IsNotExist(err) {
		t.Fatalf("failed installer should be removed: %v", err)
	}
	if downloadHits.Load() < 4 {
		t.Fatalf("expected several downloads, got %d", downloadHits.Load())
	}
}
