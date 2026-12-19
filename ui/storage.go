package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type savedChatState struct {
	MainR       float32                  `json:"main_r"`
	History     []ChatMessage            `json:"history"`
	Attachments map[int][]ChatAttachment `json:"attachments,omitempty"`
}

func (h *HexagonHub) stateFilePath() string {
	return resolveOSMDataPath("chat_state.json")
}

func (h *HexagonHub) LoadState() {
	raw, err := os.ReadFile(h.stateFilePath())
	if err != nil {
		return
	}

	var st savedChatState
	if err := json.Unmarshal(raw, &st); err != nil {
		return
	}

	if st.MainR >= 165 && st.MainR <= 340 {
		h.MainR = st.MainR
	}

	if len(st.History) > 0 {
		h.Chat.History = st.History
		h.lastMRICount = len(st.History)
	}

	if len(st.Attachments) > 0 {
		h.chatAttachments = st.Attachments
	}

	h.cachedCount = -1
	h.cacheDirty = true
}

func (h *HexagonHub) SaveState() {
	const maxSavedMsgs = 200

	hist := h.Chat.History
	atts := make(map[int][]ChatAttachment)

	offset := 0
	if len(hist) > maxSavedMsgs {
		offset = len(hist) - maxSavedMsgs
		hist = hist[offset:]
	}

	for idx, list := range h.chatAttachments {
		newIdx := idx - offset
		if newIdx >= 0 && newIdx < len(hist) && len(list) > 0 {
			atts[newIdx] = list
		}
	}

	st := savedChatState{
		MainR:       h.MainR,
		History:     hist,
		Attachments: atts,
	}

	path := h.stateFilePath()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return
	}
	if raw, err := json.MarshalIndent(st, "", "  "); err == nil {
		_ = os.WriteFile(path, raw, 0644)
	}
}