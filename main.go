package main

import (
	"context"
	"strings"
	"time"

	"osm/ai"
	"osm/ui"
)

func main() {
	var avatar *ui.OSMAvatar
	aiClient := ai.NewClient(130 * time.Second)

	avatar = ui.NewOSMAvatar(func(cmd string) {
		lower := strings.ToLower(strings.TrimSpace(cmd))
		if lower == "выход" || lower == "exit" {
			avatar.RequestExit()
			return
		}
		if lower == "настройки" || lower == "settings" {
			avatar.OpenSettings()
			return
		}
		avatar.Wake()

		// Забираем вложения текущего сообщения (если были прикреплены в хабе)
		uiAtts := avatar.Hub.TakeLastAttachments()

		if avatar.Chat.IsThinking() {
			avatar.Chat.AddMessage("Система", "Секунду, ещё обрабатываю предыдущий запрос...")
			return
		}

		// Снимаем потокобезопасный снимок состояния на главном потоке перед запуском горутины
		cfg := avatar.Hub.Core.Config
		cfg.Normalize()

		facts := append([]string(nil), avatar.Hub.Memory.Facts...)
		cpuP, ramP := avatar.Hub.Monitor.Summary()

		var pinnedNotes []string
		if avatar.Hub.Memory.SharePinsToAI {
			pinnedNotes = avatar.Hub.Pins.PinTexts()
		}

		var boardNotes []string
		if avatar.Hub.Memory.ShareBoardToAI {
			boardNotes = make([]string, 0, len(avatar.Hub.Board.Cards))
			for _, c := range avatar.Hub.Board.Cards {
				if txt := strings.TrimSpace(c.Text); txt != "" {
					boardNotes = append(boardNotes, txt)
				}
			}
		}

		hist := make([]ai.HistoryMessage, len(avatar.Chat.History))
		for i, m := range avatar.Chat.History {
			hist[i] = ai.HistoryMessage{
				Sender: m.Sender,
				Text:   m.Text,
			}
		}

		aiAtts := make([]ai.Attachment, len(uiAtts))
		for i, a := range uiAtts {
			aiAtts[i] = ai.Attachment{
				Path:    a.Path,
				Name:    a.Name,
				Ext:     a.Ext,
				Size:    a.Size,
				IsImage: a.IsImage,
			}
		}

		req := ai.Request{
			APIKey:      cfg.APIKey,
			Model:       cfg.ActiveModel(),
			LocalMode:   cfg.LocalMode,
			LocalURL:    cfg.LocalURL,
			Temperature: cfg.BuildTemperature(),
			Profile: ai.Profile{
				Name:        "ОСМ",
				Personality: cfg.BuildSystemPrompt(),
				Seed:        cfg.EncodeSeed(),
				Facts:       facts,
				PinnedNotes: pinnedNotes, // <--- добавить эту строку
				BoardNotes:  boardNotes,
				CPUPercent:  cpuP,
				RAMPercent:  ramP,
			},
			History:     hist,
			UserText:    cmd,
			Attachments: aiAtts,
		}

		avatar.Chat.SetThinking(true)
		reqTimeout := 70 * time.Second
		if cfg.LocalMode {
			reqTimeout = 125 * time.Second
		}

		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), reqTimeout)
			defer cancel()

			resp, err := aiClient.Send(ctx, req)

			avatar.Chat.Post(func() {
				avatar.Chat.SetThinking(false)
				if err != nil {
					avatar.Chat.AddMessage("Система", err.Error())
					return
				}

				avatar.Chat.AddMessage("ОСМ", resp.Text)
				for _, c := range resp.Commands {
					switch c {
					case "SCREENSHOT_FULL":
						if avatar.Hub.Sensor.OnRequestFullCapture != nil {
							avatar.Hub.Sensor.OnRequestFullCapture()
						}
					case "SCREENSHOT_AREA":
						if avatar.Hub.Sensor.OnRequestAreaCapture != nil {
							avatar.Hub.Sensor.OnRequestAreaCapture()
						}
					case "OPEN_BOARD":
						avatar.Hub.Board.OpenBoard(avatar.ScreenW, avatar.ScreenH)
					}
				}

				savedCount := 0
				for _, f := range resp.NewFacts {
					if avatar.Hub.Memory.AddFactAuto(f) {
						savedCount++
					}
				}
				if savedCount > 0 {
					avatar.Chat.AddMessage("Система", "Память обновлена (+факт).")
				}
				if len(resp.Warnings) > 0 {
					avatar.Chat.AddMessage("Система", "Вложения: "+strings.Join(resp.Warnings, "; "))
				}
			})
		}()
	})
	defer avatar.Close()

	if len(avatar.Chat.History) == 0 {
		avatar.Chat.AddMessage("ОСМ", "Ядро на связи. Вставь ключ Gemini в соте ЯДРО — и начинаем.")
	}
	avatar.Run()
}
