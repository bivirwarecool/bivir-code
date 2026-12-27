package desktop

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"bivir.local/code/internal/llm"
	"bivir.local/code/internal/store"
)

// Attachment limits. Images are stored as raw bytes; text-like files are
// decoded to UTF-8 and truncated to a token-friendly size. The session only
// keeps metadata (id, name, mime, size, kind) — payloads stay under
// <dataDir>/attachments and are loaded again when a request is built.
const (
	maxAttachmentImageBytes  = 8 << 20  // 8 MB per image
	maxAttachmentTextBytes   = 200 << 10 // 200 KB per text file
	maxAttachmentTextRunes   = 24000    // characters kept from a text file
	maxAttachmentsPerMessage = 10
)

var attachmentIDRe = regexp.MustCompile(`^att_[a-z0-9]{6,40}$`)

var attachmentImageMIME = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".webp": "image/webp",
	".gif":  "image/gif",
}

var attachmentImageMIMESet = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/webp": true,
	"image/gif":  true,
}

var attachmentTextMIMESet = map[string]bool{
	"application/json": true, "application/xml": true, "application/javascript": true,
	"application/typescript": true, "application/x-yaml": true, "application/yaml": true,
	"application/toml": true, "application/sql": true, "application/x-sh": true,
	"application/x-httpd-php": true, "application/x-python": true, "application/rtf": false,
}

var attachmentTextExtMIME = map[string]string{
	".txt": "text/plain", ".md": "text/markdown", ".markdown": "text/markdown",
	".json": "application/json", ".jsonl": "application/json", ".csv": "text/csv",
	".tsv": "text/tab-separated-values", ".xml": "application/xml", ".html": "text/html",
	".htm": "text/html", ".css": "text/css", ".js": "text/javascript", ".mjs": "text/javascript",
	".ts": "text/typescript", ".tsx": "text/typescript", ".jsx": "text/javascript",
	".go": "text/x-go", ".py": "text/x-python", ".rb": "text/x-ruby", ".rs": "text/x-rust",
	".java": "text/x-java", ".c": "text/x-c", ".h": "text/x-c", ".cpp": "text/x-c++",
	".hpp": "text/x-c++", ".cs": "text/x-csharp", ".php": "text/x-php", ".swift": "text/x-swift",
	".kt": "text/x-kotlin", ".sh": "text/x-sh", ".bash": "text/x-sh", ".ps1": "text/x-powershell",
	".bat": "text/plain", ".cmd": "text/plain", ".sql": "application/sql", ".yaml": "application/yaml",
	".yml": "application/yaml", ".toml": "application/toml", ".ini": "text/plain",
	".cfg": "text/plain", ".conf": "text/plain", ".log": "text/plain", ".env": "text/plain",
	".gitignore": "text/plain", ".dockerfile": "text/plain", ".vue": "text/html", ".svelte": "text/html",
	".svg": "image/svg+xml", ".tex": "text/plain", ".graphql": "text/plain", ".proto": "text/plain",
}

func (b *Backend) attachmentsDir() string {
	if b.opt.Store != nil {
		return filepath.Join(filepath.Dir(b.opt.Store.Dir()), "attachments")
	}
	return filepath.Join(b.opt.DataDir, "attachments")
}

func cleanMIME(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if i := strings.Index(s, ";"); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	if len(s) > 100 {
		s = s[:100]
	}
	return s
}

func cleanAttachmentName(raw string) string {
	name := strings.TrimSpace(raw)
	// Drop any directory part a browser or client may have sent.
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' || unicode.IsControl(r) {
			return ' '
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		name = "file"
	}
	if r := []rune(name); len(r) > 160 {
		name = string(r[:160])
	}
	return name
}

func imageMIMEByExt(name string) string {
	return attachmentImageMIME[strings.ToLower(filepath.Ext(name))]
}

func decodeAttachmentBase64(data string) ([]byte, error) {
	s := strings.TrimSpace(data)
	if strings.HasPrefix(s, "data:") {
		if i := strings.Index(s, ","); i > 0 {
			s = s[i+1:]
		}
	}
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		switch r {
		case ' ', '\n', '\r', '\t':
			continue
		}
		sb.WriteRune(r)
	}
	s = sb.String()
	if s == "" {
		return nil, errors.New("файл пустой")
	}
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "="))
		if err != nil {
			return nil, errors.New("не удалось прочитать файл: повреждённые данные")
		}
	}
	return raw, nil
}

// decodeAttachmentText decodes bytes as UTF-8 (or UTF-16 with a BOM) and
// rejects binary content. It returns the text and whether decoding succeeded.
func decodeAttachmentText(raw []byte) (string, bool) {
	if len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF {
		raw = raw[3:]
	}
	if len(raw) >= 2 && (raw[0] == 0xFF && raw[1] == 0xFE || raw[0] == 0xFE && raw[1] == 0xFF) {
		little := raw[0] == 0xFF
		raw = raw[2:]
		if len(raw)%2 != 0 {
			raw = raw[:len(raw)-1]
		}
		units := make([]uint16, 0, len(raw)/2)
		for i := 0; i+1 < len(raw); i += 2 {
			if little {
				units = append(units, uint16(raw[i])|uint16(raw[i+1])<<8)
			} else {
				units = append(units, uint16(raw[i])<<8|uint16(raw[i+1]))
			}
		}
		return string(utf16.Decode(units)), true
	}
	if !utf8.Valid(raw) {
		return "", false
	}
	s := string(raw)
	control := 0
	total := 0
	for _, r := range s {
		total++
		if r == 0 {
			return "", false
		}
		if r < 0x20 && r != '\n' && r != '\r' && r != '\t' {
			control++
		}
	}
	if total > 0 && control*10 > total {
		return "", false
	}
	return s, true
}

func truncateAttachmentText(s string) string {
	if r := []rune(s); len(r) > maxAttachmentTextRunes {
		return string(r[:maxAttachmentTextRunes]) + "\n… [truncated]"
	}
	return s
}

// storeAttachment validates an uploaded file, writes its payload under the
// attachments folder and returns session-safe metadata (no data, no text).
func (b *Backend) storeAttachment(name, mime, data string) (llm.Attachment, error) {
	name = cleanAttachmentName(name)
	mime = cleanMIME(mime)
	// Cheap upper bound before decoding so oversized payloads are rejected
	// without allocating the decoded copy.
	if len(data) > (maxAttachmentImageBytes*4/3)+4096 {
		return llm.Attachment{}, errors.New("Файл слишком большой: изображения — до 8 МБ, текстовые файлы — до 200 КБ.")
	}
	raw, err := decodeAttachmentBase64(data)
	if err != nil {
		return llm.Attachment{}, err
	}
	if len(raw) == 0 {
		return llm.Attachment{}, errors.New("файл пустой")
	}
	sniff := cleanMIME(http.DetectContentType(raw))
	extMime := imageMIMEByExt(name)
	looksImage := attachmentImageMIMESet[mime] || attachmentImageMIMESet[extMime] || strings.HasPrefix(mime, "image/")
	if looksImage {
		if len(raw) > maxAttachmentImageBytes {
			return llm.Attachment{}, errors.New("Изображение слишком большое: максимум 8 МБ.")
		}
		if !attachmentImageMIMESet[sniff] {
			return llm.Attachment{}, errors.New("Файл не похож на поддерживаемое изображение (PNG, JPEG, WebP или GIF).")
		}
		id, werr := b.writeAttachment(raw)
		if werr != nil {
			return llm.Attachment{}, fmt.Errorf("не удалось сохранить вложение: %v", werr)
		}
		return llm.Attachment{ID: id, Name: name, MIME: sniff, Size: int64(len(raw)), Kind: "image"}, nil
	}
	if len(raw) > maxAttachmentTextBytes {
		return llm.Attachment{}, errors.New("Текстовый файл слишком большой: максимум 200 КБ.")
	}
	text, ok := decodeAttachmentText(raw)
	if !ok {
		return llm.Attachment{}, errors.New("Этот тип файла не поддерживается. Прикрепите изображение (PNG, JPEG, WebP, GIF) или текстовый файл.")
	}
	text = truncateAttachmentText(text)
	if mime == "" {
		switch {
		case attachmentTextExtMIME[strings.ToLower(filepath.Ext(name))] != "":
			mime = attachmentTextExtMIME[strings.ToLower(filepath.Ext(name))]
		case strings.HasPrefix(sniff, "text/"):
			mime = sniff
		default:
			mime = "text/plain"
		}
	}
	id, werr := b.writeAttachment([]byte(text))
	if werr != nil {
		return llm.Attachment{}, fmt.Errorf("не удалось сохранить вложение: %v", werr)
	}
	return llm.Attachment{ID: id, Name: name, MIME: mime, Size: int64(len(raw)), Kind: "text"}, nil
}

func (b *Backend) writeAttachment(payload []byte) (string, error) {
	dir := b.attachmentsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	id := store.NewID("att")
	if err := os.WriteFile(filepath.Join(dir, id), payload, 0o644); err != nil {
		return "", err
	}
	return id, nil
}

func (b *Backend) rpcAttachmentsAdd(payload json.RawMessage) (any, error) {
	var in struct {
		Name string `json:"name"`
		MIME string `json:"mime"`
		Data string `json:"data"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	att, err := b.storeAttachment(in.Name, in.MIME, in.Data)
	if err != nil {
		return nil, err
	}
	return map[string]any{"attachment": att}, nil
}

// rpcAttachmentsData returns the stored payload of an attachment for previews:
// images come back as a data: URL, text files as plain text.
func (b *Backend) rpcAttachmentsData(payload json.RawMessage) (any, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if !attachmentIDRe.MatchString(in.ID) {
		return nil, errors.New("вложение не найдено")
	}
	raw, err := os.ReadFile(filepath.Join(b.attachmentsDir(), in.ID))
	if err != nil {
		return nil, errors.New("вложение не найдено")
	}
	mime := cleanMIME(http.DetectContentType(raw))
	if attachmentImageMIMESet[mime] {
		return map[string]any{"id": in.ID, "data_url": "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw)}, nil
	}
	return map[string]any{"id": in.ID, "text": string(raw)}, nil
}

// sanitizeAttachments keeps only metadata for attachments that really exist on
// disk. Payload fields (data/text) sent by the client are ignored so session
// files never embed raw images or long file contents.
func (b *Backend) sanitizeAttachments(list []llm.Attachment) ([]llm.Attachment, error) {
	if len(list) == 0 {
		return nil, nil
	}
	if len(list) > maxAttachmentsPerMessage {
		return nil, fmt.Errorf("Слишком много вложений: максимум %d за одно сообщение.", maxAttachmentsPerMessage)
	}
	dir := b.attachmentsDir()
	seen := map[string]bool{}
	out := make([]llm.Attachment, 0, len(list))
	for _, a := range list {
		id := strings.TrimSpace(a.ID)
		if !attachmentIDRe.MatchString(id) || seen[id] {
			return nil, errors.New("Вложение не найдено — прикрепите файл заново.")
		}
		path := filepath.Join(dir, id)
		info, err := os.Stat(path)
		if err != nil || info.IsDir() || info.Size() == 0 {
			return nil, errors.New("Вложение не найдено — прикрепите файл заново.")
		}
		// The stored bytes decide whether this is an image or text, not the client.
		kind := "text"
		mime := cleanMIME(a.MIME)
		if f, ferr := os.Open(path); ferr == nil {
			buf := make([]byte, 512)
			n, _ := f.Read(buf)
			_ = f.Close()
			if sniff := cleanMIME(http.DetectContentType(buf[:n])); attachmentImageMIMESet[sniff] {
				kind = "image"
				mime = sniff
			}
		}
		if kind == "text" && mime == "" {
			mime = "text/plain"
		}
		size := a.Size
		if size <= 0 {
			size = info.Size()
		}
		seen[id] = true
		out = append(out, llm.Attachment{
			ID:   id,
			Name: cleanAttachmentName(a.Name),
			MIME: mime,
			Size: size,
			Kind: kind,
		})
	}
	return out, nil
}
