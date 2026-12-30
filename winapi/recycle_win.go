package winapi

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

type recycleFileOpStructW struct {
	hwnd                  uintptr
	wFunc                 uint32
	pFrom                 *uint16
	pTo                   *uint16
	fFlags                uint16
	fAnyOperationsAborted int32
	hNameMappings         uintptr
	lpszProgressTitle     *uint16
}

var (
	recycleShell32  = syscall.NewLazyDLL("shell32.dll")
	recycleSHFileOp = recycleShell32.NewProc("SHFileOperationW")
)

// MoveFileToRecycleBinWin перемещает файл в Корзину Windows без диалогов подтверждения.
func MoveFileToRecycleBinWin(path string) error {
	if path == "" {
		return nil
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		absPath = filepath.Clean(path)
	}

	from := utf16.Encode([]rune(absPath + "\x00\x00"))

	const (
		foDelete          = 0x0003
		fofSilent         = 0x0004
		fofNoConfirmation = 0x0010
		fofAllowUndo      = 0x0040
		fofNoErrorUI      = 0x0400
	)

	op := recycleFileOpStructW{
		wFunc:  foDelete,
		pFrom:  &from[0],
		fFlags: fofSilent | fofNoConfirmation | fofAllowUndo | fofNoErrorUI,
	}

	ret, _, _ := recycleSHFileOp.Call(uintptr(unsafe.Pointer(&op)))
	runtime.KeepAlive(from)

	if ret != 0 {
		return fmt.Errorf("SHFileOperationW код 0x%x", ret)
	}
	if op.fAnyOperationsAborted != 0 {
		return fmt.Errorf("удаление прервано системой")
	}
	return nil
}

// RevealFileInExplorer открывает папку файла в Проводнике Windows и подсвечивает сам файл.
func RevealFileInExplorer(path string) error {
	if path == "" {
		return fmt.Errorf("путь пуст")
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		absPath = filepath.Clean(path)
	}
	if _, err := os.Stat(absPath); err != nil {
		return err
	}
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine: fmt.Sprintf(`explorer.exe /select,"%s"`, absPath),
	}
	return cmd.Start()
}

// OpenRecycleBinAndSelect открывает Корзину Windows и выделяет в ней последний удалённый файл.
func OpenRecycleBinAndSelect(origPath string) error {
	absPath := ""
	if origPath != "" {
		if p, err := filepath.Abs(origPath); err == nil {
			absPath = p
		} else {
			absPath = filepath.Clean(origPath)
		}
	}

	if absPath == "" {
		return exec.Command("explorer.exe", "shell:RecycleBinFolder").Start()
	}

	const psScript = `
$target = $env:OSM_RECYCLE_TARGET
$name = [IO.Path]::GetFileName($target)
$stem = [IO.Path]::GetFileNameWithoutExtension($target)
Start-Process explorer.exe 'shell:RecycleBinFolder'
$shell = New-Object -ComObject Shell.Application
$win = $null
for ($try = 0; $try -lt 25; $try++) {
	Start-Sleep -Milliseconds 120
	foreach ($w in @($shell.Windows())) {
		try {
			$sp = $w.Document.Folder.Self.Path
			if ($sp -like '*645FF040-5081-101B-9F08-00AA002F954E*') {
				$win = $w
				break
			}
		} catch {}
	}
	if ($win) { break }
}
if (-not $win) { exit 0 }
for ($wait = 0; $wait -lt 8; $wait++) {
	$folder = $win.Document.Folder
	$items = @($folder.Items())
	if ($items.Count -gt 0) {
		$best = $null
		$bestTime = [int64]-1
		$fallback = $null
		foreach ($it in $items) {
			try {
				$p = $it.Path
				if ($p) {
					$dir = [IO.Path]::GetDirectoryName($p)
					$leaf = [IO.Path]::GetFileName($p)
					if ($leaf -and $leaf.StartsWith('$R', [StringComparison]::OrdinalIgnoreCase)) {
						$iPath = Join-Path $dir ('$I' + $leaf.Substring(2))
						if ([IO.File]::Exists($iPath)) {
							$b = [IO.File]::ReadAllBytes($iPath)
							if ($b.Length -ge 28) {
								$ver = [BitConverter]::ToInt64($b, 0)
								$delT = [BitConverter]::ToInt64($b, 16)
								$orig = ''
								if ($ver -eq 2) {
									$cLen = [BitConverter]::ToInt32($b, 24)
									if ($cLen -gt 0 -and (28 + $cLen * 2) -le $b.Length) {
										$orig = [Text.Encoding]::Unicode.GetString($b, 28, $cLen * 2).TrimEnd([char]0)
									}
								} elseif ($ver -eq 1) {
									$orig = [Text.Encoding]::Unicode.GetString($b, 24, $b.Length - 24).Split([char]0)[0]
								}
								if ($orig -ieq $target -and $delT -gt $bestTime) {
									$bestTime = $delT
									$best = $it
								}
							}
						}
					}
				}
				if (-not $fallback -and ($it.Name -ieq $name -or $it.Name -ieq $stem)) {
					$fallback = $it
				}
			} catch {}
		}
		if (-not $best) { $best = $fallback }
		if ($best) {
			$win.Document.SelectItem($best, 29)
			break
		}
	}
	Start-Sleep -Milliseconds 120
}
`
	cmd := exec.Command("powershell.exe", "-NoProfile", "-WindowStyle", "Hidden", "-Command", psScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "OSM_RECYCLE_TARGET="+absPath)
	return cmd.Start()
}
