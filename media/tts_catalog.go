package media

import (
	"archive/tar"
	"compress/bzip2"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type TTSVoiceEntry struct {
	ID          string
	DisplayName string
	Desc        string
	ArchiveURL  string
	Installed   bool
}

var builtinRussianTTSVoices = []TTSVoiceEntry{
	{
		ID:          "vits-piper-ru_RU-irina-medium",
		DisplayName: "Ирина (ж)",
		Desc:        "Женский голос, ровный и чёткий (Piper)",
		ArchiveURL:  "https://github.com/k2-fsa/sherpa-onnx/releases/download/tts-models/vits-piper-ru_RU-irina-medium.tar.bz2",
	},
	{
		ID:          "vits-piper-ru_RU-dmitri-medium",
		DisplayName: "Дмитрий (м)",
		Desc:        "Мужской голос, дикторский (Piper)",
		ArchiveURL:  "https://github.com/k2-fsa/sherpa-onnx/releases/download/tts-models/vits-piper-ru_RU-dmitri-medium.tar.bz2",
	},
	{
		ID:          "vits-piper-ru_RU-denis-medium",
		DisplayName: "Денис (м)",
		Desc:        "Мужской голос, спокойный и мягкий (Piper)",
		ArchiveURL:  "https://github.com/k2-fsa/sherpa-onnx/releases/download/tts-models/vits-piper-ru_RU-denis-medium.tar.bz2",
	},
	{
		ID:          "vits-piper-ru_RU-ruslan-medium",
		DisplayName: "Руслан (м)",
		Desc:        "Мужской голос, глубокий и выразительный (Piper)",
		ArchiveURL:  "https://github.com/k2-fsa/sherpa-onnx/releases/download/tts-models/vits-piper-ru_RU-ruslan-medium.tar.bz2",
	},
}

func TTSModelDisplayName(id string) string {
	for _, v := range builtinRussianTTSVoices {
		if v.ID == id {
			return v.DisplayName
		}
	}
	return id
}

// ListTTSCatalog возвращает встроенные русские голоса (с флагом установки) и любые сторонние модели из bin/sherpa/models.
func ListTTSCatalog() []TTSVoiceEntry {
	installedList := ListTTSModels()
	installedMap := make(map[string]bool, len(installedList))
	for _, m := range installedList {
		installedMap[m] = true
	}

	out := make([]TTSVoiceEntry, 0, len(builtinRussianTTSVoices)+len(installedList))
	seen := make(map[string]bool)

	for _, v := range builtinRussianTTSVoices {
		entry := v
		entry.Installed = installedMap[v.ID]
		out = append(out, entry)
		seen[v.ID] = true
	}

	for _, m := range installedList {
		if seen[m] {
			continue
		}
		out = append(out, TTSVoiceEntry{
			ID:          m,
			DisplayName: m,
			Desc:        "Пользовательская модель Sherpa-ONNX",
			Installed:   true,
		})
	}
	return out
}

type progressReader struct {
	r          io.Reader
	total      int64
	read       int64
	lastPct    int
	onProgress func(int)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.read += int64(n)
		if p.onProgress != nil && p.total > 0 {
			pct := int(p.read * 95 / p.total)
			if pct > 95 {
				pct = 95
			}
			if pct != p.lastPct {
				p.lastPct = pct
				p.onProgress(pct)
			}
		}
	}
	return n, err
}

// DownloadTTSModel скачивает и распаковывает модель из каталога в bin/sherpa/models/.
func DownloadTTSModel(id string, onProgress func(pct int)) error {
	var target *TTSVoiceEntry
	for i := range builtinRussianTTSVoices {
		if builtinRussianTTSVoices[i].ID == id {
			target = &builtinRussianTTSVoices[i]
			break
		}
	}
	if target == nil || target.ArchiveURL == "" {
		return fmt.Errorf("модель %q недоступна для автозагрузки", id)
	}

	sherpaDir := findSherpaDir()
	if sherpaDir == "" {
		return fmt.Errorf("не найдена папка bin/sherpa")
	}
	modelsDir := filepath.Join(sherpaDir, "models")
	if err := os.MkdirAll(modelsDir, 0755); err != nil {
		return err
	}

	if onProgress != nil {
		onProgress(1)
	}

	client := &http.Client{Timeout: 6 * time.Minute}
	resp, err := client.Get(target.ArchiveURL)
	if err != nil {
		return fmt.Errorf("ошибка сети: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d при загрузке модели", resp.StatusCode)
	}

	pr := &progressReader{
		r:          resp.Body,
		total:      resp.ContentLength,
		onProgress: onProgress,
	}
	bzr := bzip2.NewReader(pr)
	tr := tar.NewReader(bzr)

	baseClean := filepath.Clean(modelsDir) + string(os.PathSeparator)

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("ошибка архива: %w", err)
		}

		rel := filepath.ToSlash(strings.TrimPrefix(hdr.Name, "./"))
		rel = strings.TrimPrefix(rel, "/")
		if rel == "" || strings.Contains(rel, "..") {
			continue
		}

		// Если архив уже содержит корневую папку с именем ID — распаковываем в models/, иначе в models/<ID>/
		var dst string
		if rel == id || strings.HasPrefix(rel, id+"/") {
			dst = filepath.Join(modelsDir, filepath.FromSlash(rel))
		} else {
			dst = filepath.Join(modelsDir, id, filepath.FromSlash(rel))
		}

		dstClean := filepath.Clean(dst)
		if !strings.HasPrefix(dstClean, baseClean) && dstClean != filepath.Clean(modelsDir) {
			continue
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dstClean, 0755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(dstClean), 0755); err != nil {
				return err
			}
			f, err := os.Create(dstClean)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(f, tr)
			closeErr := f.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		}
	}

	destDir := filepath.Join(modelsDir, id)
	if findOnnxInDir(destDir) == "" {
		return fmt.Errorf("после распаковки не найден .onnx в %s", id)
	}
	if onProgress != nil {
		onProgress(100)
	}
	return nil
}

// DeleteTTSModel удаляет папку установленной модели из bin/sherpa/models/.
func DeleteTTSModel(id string) error {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" || strings.Contains(cleanID, "..") || strings.ContainsAny(cleanID, `/\`) {
		return fmt.Errorf("некорректное имя модели")
	}
	sherpaDir := findSherpaDir()
	if sherpaDir == "" {
		return fmt.Errorf("не найдена папка bin/sherpa")
	}
	modelsDir := filepath.Clean(filepath.Join(sherpaDir, "models"))
	targetDir := filepath.Clean(filepath.Join(modelsDir, cleanID))
	if !strings.HasPrefix(targetDir, modelsDir+string(os.PathSeparator)) {
		return fmt.Errorf("недопустимый путь модели")
	}
	if _, err := os.Stat(targetDir); os.IsNotExist(err) {
		return nil
	}
	if err := os.RemoveAll(targetDir); err != nil {
		return fmt.Errorf("не удалось удалить файлы модели: %w", err)
	}
	return nil
}
