package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
	"os/exec"
	"syscall"
)

const (
	DefaultModel        = "gemini-4-hydrogen"
	maxInlineBudgetByte = 17 * 1024 * 1024 // Безопасный потолок под 20 МБ REST-лимита с учётом Base64
	maxTextFileBytes    = 120 * 1024       // Лимит чтения одного текстового/кодового файла
	maxHistoryMessages  = 50               // Сколько последних реплик отправлять в контекст
)

var memTagRe = regexp.MustCompile(`\[\[MEM:\s*([^\]]+)\]\]`)
var cmdTagRe = regexp.MustCompile(`\[\[CMD:\s*([^\]]+)\]\]`)

// Attachment описывает файл или скриншот, прикреплённый к сообщению
type Attachment struct {
	Path    string
	Name    string
	Ext     string
	Size    int64
	IsImage bool
}

// HistoryMessage — одна реплика из истории чата ОСМ
type HistoryMessage struct {
	Sender string
	Text   string
}

// Profile — настройки личности и контекста из модулей ЯДРО, ПАМЯТЬ и МОН
type Profile struct {
	Name        string
	Personality string
	Seed        string
	Facts       []string
	PinnedNotes []string
	BoardNotes  []string
	CPUPercent  float64
	RAMPercent  float64
}

// Request — входные данные для одного запроса к Gemini
type Request struct {
	APIKey      string
	Model       string
	LocalMode   bool
	LocalURL    string
	Temperature float32
	Profile     Profile
	History     []HistoryMessage
	UserText    string
	Attachments []Attachment
}

// Response — результат ответа модели
type Response struct {
	Text     string
	NewFacts []string
	Commands []string
	Warnings []string
	Model    string
}

type Client struct {
	httpClient *http.Client
}

func NewClient(timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 75 * time.Second
	}
	return &Client{
		httpClient: &http.Client{Timeout: timeout},
	}
}

// --- JSON-схемы Gemini REST API ---

type geminiRequestBody struct {
	SystemInstruction *geminiContent   `json:"systemInstruction,omitempty"`
	Contents          []geminiContent  `json:"contents"`
	GenerationConfig  *geminiGenConfig `json:"generationConfig,omitempty"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text       string            `json:"text,omitempty"`
	Thought    bool              `json:"thought,omitempty"`
	InlineData *geminiInlineData `json:"inlineData,omitempty"`
}

type geminiInlineData struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

type geminiGenConfig struct {
	Temperature     float32 `json:"temperature,omitempty"`
	MaxOutputTokens int     `json:"maxOutputTokens,omitempty"`
}

type geminiResponseBody struct {
	Candidates []struct {
		Content      geminiContent `json:"content"`
		FinishReason string        `json:"finishReason"`
	} `json:"candidates"`
	PromptFeedback *struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback,omitempty"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error,omitempty"`
}

// Send отправляет мультимодальный запрос в Gemini API и возвращает очищенный ответ + новые факты памяти
func (c *Client) Send(ctx context.Context, req Request) (Response, error) {
	if req.LocalMode {
		return c.sendLocal(ctx, req)
	}
	apiKey := strings.TrimSpace(req.APIKey)
	if apiKey == "" {
		apiKey = strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
	}
	if apiKey == "" {
		return Response{}, fmt.Errorf("не указан API-ключ Gemini (добавь его в модуле ЯДРО или в GEMINI_API_KEY)")
	}

	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = DefaultModel
	}
	model = strings.TrimPrefix(model, "models/")

	// 1. Подготавливаем вложения (адаптивное сжатие скриншотов + чтение файлов)
	imgCount := 0
	for _, a := range req.Attachments {
		if a.IsImage {
			imgCount++
		}
	}
	maxSide, jpegQuality := adaptiveImageParams(imgCount)

	var attParts []geminiPart
	var warnings []string
	usedBytes := 0

	for _, att := range req.Attachments {
		if att.IsImage {
			part, encodedLen, err := prepareImagePart(att.Path, maxSide, jpegQuality)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("скрин %s пропущен (%v)", att.Name, err))
				continue
			}
			if usedBytes+encodedLen > maxInlineBudgetByte {
				warnings = append(warnings, fmt.Sprintf("%s пропущен (лимит размера запроса)", att.Name))
				continue
			}
			usedBytes += encodedLen
			attParts = append(attParts, *part)
			continue
		}

		part, used, warn := prepareFilePart(att, maxInlineBudgetByte-usedBytes)
		if warn != "" {
			warnings = append(warnings, warn)
		}
		if part != nil {
			usedBytes += used
			attParts = append(attParts, *part)
		}
	}

	// 2. Собираем системную инструкцию и историю диалога
	sysPrompt := buildSystemPrompt(req.Profile)
	contents := buildContents(req.History, req.UserText, attParts, warnings)

	temp := req.Temperature
	if temp <= 0 {
		temp = 0.75
	}

	payload := geminiRequestBody{
		SystemInstruction: &geminiContent{
			Parts: []geminiPart{{Text: sysPrompt}},
		},
		Contents: contents,
		GenerationConfig: &geminiGenConfig{
			Temperature:     temp,
			MaxOutputTokens: 2048,
		},
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return Response{}, fmt.Errorf("ошибка сборки JSON: %w", err)
	}

	endpoint := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent", model)
	var respBytes []byte
	var statusCode int
	var lastErr error

	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(attempt) * time.Second
			select {
			case <-ctx.Done():
				return Response{}, fmt.Errorf("запрос отменён: %w", ctx.Err())
			case <-time.After(backoff):
			}
		}

		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return Response{}, fmt.Errorf("ошибка создания запроса: %w", err)
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("x-goog-api-key", apiKey)

		resp, err := c.httpClient.Do(httpReq)
		if err != nil {
			lastErr = fmt.Errorf("нет связи с Gemini API: %w", err)
			continue
		}

		rawBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
		resp.Body.Close()
		if readErr != nil {
			lastErr = fmt.Errorf("ошибка чтения ответа: %w", readErr)
			continue
		}

		statusCode = resp.StatusCode
		respBytes = rawBody
		lastErr = nil

		if statusCode == http.StatusServiceUnavailable || statusCode == http.StatusTooManyRequests {
			continue
		}
		break
	}

	if lastErr != nil {
		return Response{}, lastErr
	}

	var parsed geminiResponseBody
	_ = json.Unmarshal(respBytes, &parsed)

	if statusCode != http.StatusOK {
		apiMsg := ""
		if parsed.Error != nil && parsed.Error.Message != "" {
			apiMsg = parsed.Error.Message
		} else {
			apiMsg = strings.TrimSpace(string(respBytes))
			if len(apiMsg) > 220 {
				apiMsg = apiMsg[:220]
			}
		}
		return Response{}, formatAPIError(statusCode, model, apiMsg)
	}

	if len(parsed.Candidates) == 0 {
		if parsed.PromptFeedback != nil && parsed.PromptFeedback.BlockReason != "" {
			return Response{}, fmt.Errorf("ответ заблокирован фильтром API (%s)", parsed.PromptFeedback.BlockReason)
		}
		return Response{}, fmt.Errorf("модель %s вернула пустой ответ", model)
	}

	var sb strings.Builder
	for _, p := range parsed.Candidates[0].Content.Parts {
		if p.Thought || p.Text == "" {
			continue
		}
		if sb.Len() > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString(p.Text)
	}

	cleanText, newFacts := extractMemoryTags(sb.String())
	cleanText, commands := extractCommandTags(cleanText)
	if cleanText == "" {
		cleanText = "(выполнено)"
	}

	return Response{
		Text:     cleanText,
		NewFacts: newFacts,
		Commands: commands,
		Warnings: warnings,
		Model:    model,
	}, nil
}

func formatAPIError(status int, model, msg string) error {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("ключ Gemini отклонён (%d): проверь API-ключ в ЯДРО. %s", status, msg)
	case http.StatusNotFound:
		return fmt.Errorf("модель «%s» не найдена (404): попробуй gemini-4-hydrogen или gemini-3.8-flash", model)
	case http.StatusTooManyRequests:
		return fmt.Errorf("превышен лимит запросов (429): подожди немного или переключись на gemini-3.5-flash-lite")
	default:
		return fmt.Errorf("ошибка Gemini API (%d): %s", status, msg)
	}
}

func buildSystemPrompt(p Profile) string {
	var sb strings.Builder

	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = "ОСМ"
	}
	sb.WriteString(fmt.Sprintf("Ты — %s, настольный ИИ-ассистент, живущий поверх рабочего стола Windows.\n", name))
	sb.WriteString("Отвечай по делу, живо и естественно, преимущественно на русском языке (если не попросят другой). Избегай громоздких Markdown-таблиц — твой чат компактный, шестигранный.\n")

	if pers := strings.TrimSpace(p.Personality); pers != "" {
		sb.WriteString("\n[ХАРАКТЕР И РОЛЬ]\n")
		sb.WriteString(pers)
		sb.WriteString("\n")
	}

	if seed := strings.TrimSpace(p.Seed); seed != "" {
		sb.WriteString(fmt.Sprintf("\n[СИД ЛИЧНОСТИ]: %s\n", seed))
	}

	if len(p.Facts) > 0 {
		sb.WriteString("\n[ДОЛГОСРОЧНАЯ ПАМЯТЬ О ПОЛЬЗОВАТЕЛЕ]\n")
		for _, f := range p.Facts {
			f = strings.TrimSpace(f)
			if f != "" {
				sb.WriteString("- " + f + "\n")
			}
		}
	}

	seenNotes := make(map[string]bool)

	if len(p.PinnedNotes) > 0 {
		var pinLines []string
		for _, raw := range p.PinnedNotes {
			n := strings.TrimSpace(raw)
			if n == "" {
				continue
			}
			key := strings.ToLower(n)
			if seenNotes[key] {
				continue
			}
			seenNotes[key] = true
			pinLines = append(pinLines, n)
			if len(pinLines) >= 12 {
				break
			}
		}
		if len(pinLines) > 0 {
			sb.WriteString("\n[ЗАКРЕПЛЁННЫЕ ПИНЫ]\n")
			for _, n := range pinLines {
				sb.WriteString("- " + n + "\n")
			}
		}
	}

	if len(p.BoardNotes) > 0 {
		var boardLines []string
		for _, raw := range p.BoardNotes {
			n := strings.TrimSpace(raw)
			if n == "" {
				continue
			}
			key := strings.ToLower(n)
			if seenNotes[key] {
				continue
			}
			seenNotes[key] = true
			boardLines = append(boardLines, n)
			if len(boardLines) >= 12 {
				break
			}
		}
		if len(boardLines) > 0 {
			sb.WriteString("\n[ЗАМЕТКИ НА ДОСКЕ]\n")
			for _, n := range boardLines {
				sb.WriteString("- " + n + "\n")
			}
		}
	}


	if p.CPUPercent > 0 || p.RAMPercent > 0 {
		sb.WriteString(fmt.Sprintf("\n[ТЕЛЕМЕТРИЯ ПК]: CPU %.0f%%, RAM %.0f%%\n", p.CPUPercent, p.RAMPercent))
	}

	sb.WriteString(fmt.Sprintf("\n[ТЕКУЩЕЕ ВРЕМЯ НА ПК]: %s\n", time.Now().Format("02.01.2006 15:04 (MST)")))

	sb.WriteString("\n[АВТО-ПАМЯТЬ]\n")
	sb.WriteString("Если пользователь явно просит запомнить важный факт о себе, своих проектах или предпочтениях (или сообщает долгосрочный факт, которого нет в памяти), добавь в самом конце ответа строку формата [[MEM: краткий факт]]. Не дублируй уже известное и не добавляй тег без причины.\n")
	sb.WriteString("\n[КОМАНДЫ СИСТЕМЫ]\n")
	sb.WriteString("Если пользователь просит выполнить действие на ПК, добавь в самый конец ответа нужный тег:\n")
	sb.WriteString("- Сделать скриншот всего экрана: [[CMD: SCREENSHOT_FULL]]\n")
	sb.WriteString("- Выделить область для скриншота: [[CMD: SCREENSHOT_AREA]]\n")
	sb.WriteString("- Открыть доску связей: [[CMD: OPEN_BOARD]]\n")

	return sb.String()
}

func buildContents(history []HistoryMessage, userText string, attParts []geminiPart, warnings []string) []geminiContent {
	var contents []geminiContent

	start := 0
	if len(history) > maxHistoryMessages {
		start = len(history) - maxHistoryMessages
	}

	for _, m := range history[start:] {
		txt := strings.TrimSpace(m.Text)
		if txt == "" || m.Sender == "Система" {
			continue
		}
		role := "model"
		if m.Sender == "Создатель" {
			role = "user"
		}
		if len(contents) == 0 && role != "user" {
			continue
		}
		if len(contents) > 0 && contents[len(contents)-1].Role == role {
			last := &contents[len(contents)-1]
			last.Parts[0].Text += "\n" + txt
			continue
		}
		contents = append(contents, geminiContent{
			Role:  role,
			Parts: []geminiPart{{Text: txt}},
		})
	}

	var curParts []geminiPart
	prompt := strings.TrimSpace(userText)
	if len(warnings) > 0 {
		note := "[Примечание системы: " + strings.Join(warnings, "; ") + "]"
		if prompt != "" {
			prompt += "\n" + note
		} else {
			prompt = note
		}
	}
	if prompt == "" && len(attParts) > 0 {
		prompt = "Проанализируй прикреплённые материалы."
	}
	if prompt != "" {
		curParts = append(curParts, geminiPart{Text: prompt})
	}
	curParts = append(curParts, attParts...)

	if len(contents) > 0 && contents[len(contents)-1].Role == "user" {
		if strings.TrimSpace(contents[len(contents)-1].Parts[0].Text) == strings.TrimSpace(userText) {
			contents[len(contents)-1].Parts = curParts
			return contents
		}
		contents[len(contents)-1].Parts = append(contents[len(contents)-1].Parts, curParts...)
		return contents
	}

	contents = append(contents, geminiContent{
		Role:  "user",
		Parts: curParts,
	})
	return contents
}

func extractMemoryTags(raw string) (clean string, facts []string) {
	matches := memTagRe.FindAllStringSubmatch(raw, -1)
	seen := make(map[string]bool)
	for _, m := range matches {
		if len(m) >= 2 {
			f := strings.TrimSpace(m[1])
			low := strings.ToLower(f)
			if f != "" && !seen[low] {
				seen[low] = true
				facts = append(facts, f)
			}
		}
	}
	clean = strings.TrimSpace(memTagRe.ReplaceAllString(raw, ""))
	return clean, facts
}

func extractCommandTags(raw string) (clean string, cmds []string) {
	matches := cmdTagRe.FindAllStringSubmatch(raw, -1)
	for _, m := range matches {
		if len(m) >= 2 {
			c := strings.ToUpper(strings.TrimSpace(m[1]))
			if c != "" {
				cmds = append(cmds, c)
			}
		}
	}
	clean = strings.TrimSpace(cmdTagRe.ReplaceAllString(raw, ""))
	return clean, cmds
}

// --- Адаптивное сжатие скриншотов и чтение файлов ---

func adaptiveImageParams(imgCount int) (maxSide, quality int) {
	switch {
	case imgCount >= 7:
		return 800, 70
	case imgCount >= 4:
		return 1024, 76
	default:
		return 1400, 82
	}
}

func prepareImagePart(path string, maxSide, quality int) (*geminiPart, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()

	src, _, err := image.Decode(f)
	if err != nil {
		return nil, 0, err
	}

	resized := resizeImageRGBA(src, maxSide)
	if resized == nil {
		return nil, 0, fmt.Errorf("пустое изображение")
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, resized, &jpeg.Options{Quality: quality}); err != nil {
		return nil, 0, err
	}

	b64 := base64.StdEncoding.EncodeToString(buf.Bytes())
	return &geminiPart{
		InlineData: &geminiInlineData{
			MimeType: "image/jpeg",
			Data:     b64,
		},
	}, len(b64), nil
}

func prepareFilePart(att Attachment, remainingBytes int) (*geminiPart, int, string) {
	name := att.Name
	if name == "" {
		name = filepath.Base(att.Path)
	}
	ext := strings.ToLower(filepath.Ext(att.Path))

	if isTextFileExt(ext) {
		raw, truncated, err := readLimitedFile(att.Path, maxTextFileBytes)
		if err != nil {
			return nil, 0, fmt.Sprintf("не удалось прочитать %s", name)
		}
		if !utf8.Valid(raw) {
			return nil, 0, fmt.Sprintf("%s не является UTF-8 текстом", name)
		}
		textBlock := fmt.Sprintf("--- Файл: %s ---\n%s", name, string(raw))
		if truncated {
			textBlock += "\n... [файл обрезан по лимиту 120 КБ]"
		}
		return &geminiPart{Text: textBlock}, len(textBlock), ""
	}

	if mime := nativeInlineMIME(ext); mime != "" {
		info, err := os.Stat(att.Path)
		if err != nil {
			return nil, 0, fmt.Sprintf("файл %s недоступен", name)
		}
		estB64 := int(info.Size())*4/3 + 64
		if estB64 > remainingBytes {
			return nil, 0, fmt.Sprintf("%s слишком большой для одного запроса", name)
		}
		raw, err := os.ReadFile(att.Path)
		if err != nil {
			return nil, 0, fmt.Sprintf("ошибка чтения %s", name)
		}
		b64 := base64.StdEncoding.EncodeToString(raw)
		return &geminiPart{
			InlineData: &geminiInlineData{
				MimeType: mime,
				Data:     b64,
			},
		}, len(b64), ""
	}

	if raw, truncated, err := readLimitedFile(att.Path, 64*1024); err == nil && len(raw) > 0 && utf8.Valid(raw) && !bytes.ContainsRune(raw, 0) {
		textBlock := fmt.Sprintf("--- Файл: %s ---\n%s", name, string(raw))
		if truncated {
			textBlock += "\n... [файл обрезан]"
		}
		return &geminiPart{Text: textBlock}, len(textBlock), ""
	}

	if raw, mime, ok := transcodeForGemini(att.Path, ext); ok {
		b64 := base64.StdEncoding.EncodeToString(raw)
		if len(b64) <= remainingBytes {
			return &geminiPart{
				InlineData: &geminiInlineData{
					MimeType: mime,
					Data:     b64,
				},
			}, len(b64), ""
		}
		return nil, 0, fmt.Sprintf("%s слишком большой даже после сжатия", name)
	}

	return nil, 0, fmt.Sprintf("формат %s (%s) пока не поддерживается напрямую", ext, name)
}

func readLimitedFile(path string, maxBytes int64) ([]byte, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(data)) > maxBytes {
		return data[:maxBytes], true, nil
	}
	return data, false, nil
}

func isTextFileExt(ext string) bool {
	switch ext {
	case ".txt", ".md", ".go", ".py", ".js", ".ts", ".jsx", ".tsx", ".rs",
		".c", ".cpp", ".cc", ".h", ".hpp", ".cs", ".java", ".kt", ".lua",
		".json", ".yaml", ".yml", ".toml", ".ini", ".cfg", ".conf", ".env",
		".csv", ".tsv", ".xml", ".html", ".htm", ".css", ".scss", ".sql",
		".log", ".sh", ".bat", ".ps1", ".mod", ".sum", ".gitignore":
		return true
	}
	return false
}

func nativeInlineMIME(ext string) string {
	switch ext {
	case ".pdf":
		return "application/pdf"
	case ".webp":
		return "image/webp"
	case ".mp3":
		return "audio/mp3"
	case ".wav":
		return "audio/wav"
	case ".ogg":
		return "audio/ogg"
	case ".flac":
		return "audio/flac"
	case ".m4a":
		return "audio/mp4"
	}
	return ""
}

func resizeImageRGBA(src image.Image, maxSide int) *image.RGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return nil
	}

	dw, dh := sw, sh
	if sw > maxSide || sh > maxSide {
		if sw >= sh {
			dw = maxSide
			dh = int(math.Round(float64(sh) * float64(maxSide) / float64(sw)))
		} else {
			dh = maxSide
			dw = int(math.Round(float64(sw) * float64(maxSide) / float64(sh)))
		}
		if dw < 1 {
			dw = 1
		}
		if dh < 1 {
			dh = 1
		}
	}

	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	if dw == sw && dh == sh {
		for y := 0; y < dh; y++ {
			for x := 0; x < dw; x++ {
				dst.SetRGBA(x, y, flattenPixelOverWhite(src.At(b.Min.X+x, b.Min.Y+y)))
			}
		}
		return dst
	}

	scaleX := float64(sw) / float64(dw)
	scaleY := float64(sh) / float64(dh)

	for y := 0; y < dh; y++ {
		gy := (float64(y)+0.5)*scaleY - 0.5
		if gy < 0 {
			gy = 0
		}
		if gy > float64(sh-1) {
			gy = float64(sh - 1)
		}
		y0 := int(math.Floor(gy))
		y1 := y0 + 1
		if y1 >= sh {
			y1 = sh - 1
		}
		fy := gy - float64(y0)

		for x := 0; x < dw; x++ {
			gx := (float64(x)+0.5)*scaleX - 0.5
			if gx < 0 {
				gx = 0
			}
			if gx > float64(sw-1) {
				gx = float64(sw - 1)
			}
			x0 := int(math.Floor(gx))
			x1 := x0 + 1
			if x1 >= sw {
				x1 = sw - 1
			}
			fx := gx - float64(x0)

			c00 := flattenPixelOverWhite(src.At(b.Min.X+x0, b.Min.Y+y0))
			c10 := flattenPixelOverWhite(src.At(b.Min.X+x1, b.Min.Y+y0))
			c01 := flattenPixelOverWhite(src.At(b.Min.X+x0, b.Min.Y+y1))
			c11 := flattenPixelOverWhite(src.At(b.Min.X+x1, b.Min.Y+y1))

			w00 := (1 - fx) * (1 - fy)
			w10 := fx * (1 - fy)
			w01 := (1 - fx) * fy
			w11 := fx * fy

			r := uint8(clampInt(int(math.Round(float64(c00.R)*w00+float64(c10.R)*w10+float64(c01.R)*w01+float64(c11.R)*w11)), 0, 255))
			g := uint8(clampInt(int(math.Round(float64(c00.G)*w00+float64(c10.G)*w10+float64(c01.G)*w01+float64(c11.G)*w11)), 0, 255))
			bl := uint8(clampInt(int(math.Round(float64(c00.B)*w00+float64(c10.B)*w10+float64(c01.B)*w01+float64(c11.B)*w11)), 0, 255))
			dst.SetRGBA(x, y, color.RGBA{R: r, G: g, B: bl, A: 255})
		}
	}
	return dst
}

func flattenPixelOverWhite(c color.Color) color.RGBA {
	r, g, b, a := c.RGBA()
	if a == 0xFFFF {
		return color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: 255}
	}
	if a == 0 {
		return color.RGBA{R: 255, G: 255, B: 255, A: 255}
	}
	invA := 0xFFFF - a
	outR := (r + invA) >> 8
	outG := (g + invA) >> 8
	outB := (b + invA) >> 8
	return color.RGBA{
		R: uint8(clampInt(int(outR), 0, 255)),
		G: uint8(clampInt(int(outG), 0, 255)),
		B: uint8(clampInt(int(outB), 0, 255)),
		A: 255,
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func findFFmpegForAI() string {
	candidates := []string{filepath.Join("bin", "ffmpeg.exe"), "ffmpeg.exe"}
	if exePath, err := os.Executable(); err == nil {
		dir := filepath.Dir(exePath)
		candidates = append([]string{
			filepath.Join(dir, "bin", "ffmpeg.exe"),
			filepath.Join(dir, "ffmpeg.exe"),
		}, candidates...)
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p
	}
	return ""
}

func transcodeForGemini(srcPath, ext string) (data []byte, mime string, ok bool) {
	ff := findFFmpegForAI()
	if ff == "" {
		return nil, "", false
	}
	var tmp, outMime string
	var args []string
	switch ext {
	case ".wma", ".aac", ".amr", ".opus", ".aiff", ".aif", ".ac3":
		tmp = filepath.Join(os.TempDir(), fmt.Sprintf("osm_ai_%d.ogg", time.Now().UnixNano()))
		outMime = "audio/ogg"
		args = []string{"-hide_banner", "-loglevel", "error", "-i", srcPath, "-ac", "1", "-ar", "16000", "-c:a", "libopus", "-b:a", "32k", "-y", tmp}
	case ".mp4", ".mkv", ".avi", ".mov", ".webm", ".wmv", ".flv":
		tmp = filepath.Join(os.TempDir(), fmt.Sprintf("osm_ai_%d.mp4", time.Now().UnixNano()))
		outMime = "video/mp4"
		args = []string{"-hide_banner", "-loglevel", "error", "-i", srcPath, "-vf", "scale='min(960,iw)':-2", "-c:v", "libx264", "-preset", "veryfast", "-crf", "28", "-c:a", "aac", "-b:a", "64k", "-movflags", "+faststart", "-y", tmp}
	default:
		return nil, "", false
	}
	defer os.Remove(tmp)
	cmd := exec.Command(ff, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		return nil, "", false
	}
	raw, err := os.ReadFile(tmp)
	if err != nil || len(raw) == 0 {
		return nil, "", false
	}
	return raw, outMime, true
}