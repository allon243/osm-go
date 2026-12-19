package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

var reThinkBlock = regexp.MustCompile(`(?s)<think>.*?</think>`)

type localMsg struct {
	Role    string
	Text    string
	Images  []string // сырой base64 JPEG (без data:image/...)
}

// --- Ollama /api/chat ---

type ollamaChatReq struct {
	Model    string          `json:"model"`
	Messages []ollamaChatMsg `json:"messages"`
	Stream   bool            `json:"stream"`
	Options  ollamaOptions   `json:"options,omitempty"`
}

type ollamaChatMsg struct {
	Role    string   `json:"role"`
	Content string   `json:"content"`
	Images  []string `json:"images,omitempty"`
}

type ollamaOptions struct {
	Temperature float32 `json:"temperature,omitempty"`
}

type ollamaChatResp struct {
	Message struct {
		Content string `json:"content"`
	} `json:"message"`
	Error string `json:"error"`
}

// --- OpenAI-совместимый /v1/chat/completions (LM Studio, llama.cpp и др.) ---

type openAIChatReq struct {
	Model       string          `json:"model"`
	Messages    []openAIChatMsg `json:"messages"`
	Temperature float32         `json:"temperature,omitempty"`
	MaxTokens   int             `json:"max_tokens,omitempty"`
	Stream      bool            `json:"stream"`
}

type openAIChatMsg struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type openAIChatResp struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (c *Client) sendLocal(ctx context.Context, req Request) (Response, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(req.LocalURL), "/")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:11434"
	}

	model := strings.TrimSpace(req.Model)
	if model == "" {
		return Response{}, fmt.Errorf("не выбрана локальная модель (открой соту ЯДРО и нажми ОБН)")
	}

	// 1. Готовим вложения: картинки (base64 JPEG) и текстовые/кодовые файлы
	imgCount := 0
	for _, a := range req.Attachments {
		if a.IsImage {
			imgCount++
		}
	}
	maxSide, jpegQuality := adaptiveImageParams(imgCount)

	var images []string
	var fileBlocks []string
	var warnings []string

	for _, att := range req.Attachments {
		if att.IsImage {
			part, _, err := prepareImagePart(att.Path, maxSide, jpegQuality)
			if err != nil || part == nil || part.InlineData == nil {
				warnings = append(warnings, fmt.Sprintf("скрин %s пропущен", att.Name))
				continue
			}
			images = append(images, part.InlineData.Data)
			continue
		}

		name := att.Name
		if name == "" {
			name = filepath.Base(att.Path)
		}
		ext := strings.ToLower(filepath.Ext(att.Path))
		if isTextFileExt(ext) {
			raw, truncated, err := readLimitedFile(att.Path, maxTextFileBytes)
			if err == nil && utf8.Valid(raw) {
				block := fmt.Sprintf("--- Файл: %s ---\n%s", name, string(raw))
				if truncated {
					block += "\n... [файл обрезан по лимиту 120 КБ]"
				}
				fileBlocks = append(fileBlocks, block)
				continue
			}
		} else if raw, truncated, err := readLimitedFile(att.Path, 64*1024); err == nil && len(raw) > 0 && utf8.Valid(raw) && !bytes.ContainsRune(raw, 0) {
			block := fmt.Sprintf("--- Файл: %s ---\n%s", name, string(raw))
			if truncated {
				block += "\n... [файл обрезан]"
			}
			fileBlocks = append(fileBlocks, block)
			continue
		}

		warnings = append(warnings, fmt.Sprintf("%s не поддерживается локальным сервером", name))
	}

	// 2. Собираем системный промпт и историю сообщений
	sysPrompt := buildSystemPrompt(req.Profile)
	msgs := buildLocalMessages(sysPrompt, req.History, req.UserText, fileBlocks, images, warnings)

	temp := req.Temperature
	if temp <= 0 {
		temp = 0.75
	}

	// 3. Отправляем: если URL оканчивается на /v1 — сразу OpenAI API, иначе пробуем Ollama с авто-откатом на /v1
	var rawReply string
	var err error

	if strings.HasSuffix(baseURL, "/v1") {
		rawReply, err = c.postOpenAICompat(ctx, baseURL+"/chat/completions", model, temp, msgs)
	} else {
		var status int
		rawReply, status, err = c.postOllama(ctx, baseURL+"/api/chat", model, temp, msgs)
		if err != nil && (status == http.StatusNotFound || status == http.StatusMethodNotAllowed) {
			rawReply, err = c.postOpenAICompat(ctx, baseURL+"/v1/chat/completions", model, temp, msgs)
		}
	}
	if err != nil {
		return Response{}, err
	}

	cleaned := strings.TrimSpace(reThinkBlock.ReplaceAllString(rawReply, ""))
	cleanText, newFacts := extractMemoryTags(cleaned)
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

func buildLocalMessages(sysPrompt string, history []HistoryMessage, userText string, fileBlocks, images, warnings []string) []localMsg {
	msgs := []localMsg{{Role: "system", Text: sysPrompt}}

	start := 0
	if len(history) > maxHistoryMessages {
		start = len(history) - maxHistoryMessages
	}

	for _, m := range history[start:] {
		txt := strings.TrimSpace(m.Text)
		if txt == "" || m.Sender == "Система" {
			continue
		}
		role := "assistant"
		if m.Sender == "Создатель" {
			role = "user"
		}
		if len(msgs) == 1 && role != "user" {
			continue
		}
		if len(msgs) > 1 && msgs[len(msgs)-1].Role == role {
			msgs[len(msgs)-1].Text += "\n" + txt
			continue
		}
		msgs = append(msgs, localMsg{Role: role, Text: txt})
	}

	var cur strings.Builder
	if p := strings.TrimSpace(userText); p != "" {
		cur.WriteString(p)
	} else if len(images) > 0 || len(fileBlocks) > 0 {
		cur.WriteString("Проанализируй прикреплённые материалы.")
	}
	for _, fb := range fileBlocks {
		if cur.Len() > 0 {
			cur.WriteString("\n\n")
		}
		cur.WriteString(fb)
	}
	if len(warnings) > 0 {
		if cur.Len() > 0 {
			cur.WriteString("\n")
		}
		cur.WriteString("[Примечание системы: " + strings.Join(warnings, "; ") + "]")
	}

	finalText := cur.String()
	if len(msgs) > 1 && msgs[len(msgs)-1].Role == "user" {
		if strings.TrimSpace(msgs[len(msgs)-1].Text) == strings.TrimSpace(userText) {
			msgs[len(msgs)-1].Text = finalText
			msgs[len(msgs)-1].Images = images
			return msgs
		}
	}

	msgs = append(msgs, localMsg{
		Role:   "user",
		Text:   finalText,
		Images: images,
	})
	return msgs
}

func (c *Client) postOllama(ctx context.Context, endpoint, model string, temp float32, msgs []localMsg) (string, int, error) {
	outMsgs := make([]ollamaChatMsg, len(msgs))
	for i, m := range msgs {
		outMsgs[i] = ollamaChatMsg{
			Role:    m.Role,
			Content: m.Text,
			Images:  m.Images,
		}
	}

	bodyBytes, err := json.Marshal(ollamaChatReq{
		Model:    model,
		Messages: outMsgs,
		Stream:   false,
		Options:  ollamaOptions{Temperature: temp},
	})
	if err != nil {
		return "", 0, fmt.Errorf("ошибка сборки JSON: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", 0, err
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return "", 0, fmt.Errorf("локальный сервер не отвечает (%s). Запусти Ollama/LM Studio и нажми ОБН в ЯДРО", endpoint)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		return "", resp.StatusCode, fmt.Errorf("ошибка чтения ответа сервера: %w", err)
	}

	var parsed ollamaChatResp
	_ = json.Unmarshal(raw, &parsed)

	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(parsed.Error)
		if msg == "" {
			msg = strings.TrimSpace(string(raw))
			if len(msg) > 200 {
				msg = msg[:200]
			}
		}
		return "", resp.StatusCode, fmt.Errorf("ошибка Ollama (%d): %s", resp.StatusCode, msg)
	}
	if parsed.Error != "" {
		return "", resp.StatusCode, fmt.Errorf("ошибка Ollama: %s", parsed.Error)
	}
	return parsed.Message.Content, resp.StatusCode, nil
}

func (c *Client) postOpenAICompat(ctx context.Context, endpoint, model string, temp float32, msgs []localMsg) (string, error) {
	outMsgs := make([]openAIChatMsg, len(msgs))
	for i, m := range msgs {
		if len(m.Images) == 0 {
			outMsgs[i] = openAIChatMsg{Role: m.Role, Content: m.Text}
			continue
		}
		parts := make([]any, 0, 1+len(m.Images))
		if m.Text != "" {
			parts = append(parts, map[string]any{"type": "text", "text": m.Text})
		}
		for _, img := range m.Images {
			parts = append(parts, map[string]any{
				"type": "image_url",
				"image_url": map[string]string{
					"url": "data:image/jpeg;base64," + img,
				},
			})
		}
		outMsgs[i] = openAIChatMsg{Role: m.Role, Content: parts}
	}

	bodyBytes, err := json.Marshal(openAIChatReq{
		Model:       model,
		Messages:    outMsgs,
		Temperature: temp,
		MaxTokens:   2048,
		Stream:      false,
	})
	if err != nil {
		return "", fmt.Errorf("ошибка сборки JSON: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("локальный сервер не отвечает (%s). Запусти LM Studio/Ollama и нажми ОБН в ЯДРО", endpoint)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		return "", fmt.Errorf("ошибка чтения ответа сервера: %w", err)
	}

	var parsed openAIChatResp
	_ = json.Unmarshal(raw, &parsed)

	if resp.StatusCode != http.StatusOK {
		msg := ""
		if parsed.Error != nil && parsed.Error.Message != "" {
			msg = parsed.Error.Message
		} else {
			msg = strings.TrimSpace(string(raw))
			if len(msg) > 200 {
				msg = msg[:200]
			}
		}
		return "", fmt.Errorf("ошибка локального API (%d): %s", resp.StatusCode, msg)
	}
	if len(parsed.Choices) == 0 {
		return "", fmt.Errorf("локальная модель %s вернула пустой ответ", model)
	}
	return parsed.Choices[0].Message.Content, nil
}
