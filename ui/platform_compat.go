package ui

import (
	"osm/media"
	"osm/storage"
	"osm/winapi"
)

type ScreenPoint = winapi.ScreenPoint
type WindowInfo = winapi.WindowInfo
type ThermalSnapshot = winapi.ThermalSnapshot
type BatteryStatus = winapi.BatteryStatus
type gpuProcStat = winapi.GPUProcStat
type gpuTotalSnapshot = winapi.GPUTotalSnapshot
type pdhGPUReader = winapi.PDHGPUReader
type nvmlReader = winapi.NVMLReader
type wmiThermalReader = winapi.WMIThermalReader

type RecordRegion = media.RecordRegion
type RecordConfig = media.RecordConfig
type ScreenRecorder = media.ScreenRecorder
type VoiceConfig = media.VoiceConfig
type VoiceRecorder = media.VoiceRecorder
type VoicePlayer = media.VoicePlayer
type TTSConfig = media.TTSConfig
type TTSPlayer = media.TTSPlayer

const (
	WinLayerNormal  = winapi.WinLayerNormal
	WinLayerTopmost = winapi.WinLayerTopmost
	WinLayerBehind  = winapi.WinLayerBehind
)

var (
	GetGlobalCursorPos            = winapi.GetGlobalCursorPos
	GetBatteryStatusWin           = winapi.GetBatteryStatusWin
	GetPrimaryScreenSize          = winapi.GetPrimaryScreenSize
	EnableWindowTransparency      = winapi.EnableWindowTransparency
	SetWindowClickThrough         = winapi.SetWindowClickThrough
	SetWindowTopmost              = winapi.SetWindowTopmost
	OpenFileDialogWin             = winapi.OpenFileDialogWin
	GetClipboardSeqWin            = winapi.GetClipboardSeqWin
	ReadClipboardWin              = winapi.ReadClipboardWin
	SetClipboardTextWin           = winapi.SetClipboardTextWin
	CaptureScreenRectRGBA         = winapi.CaptureScreenRectRGBA
	GetProcessMetricsWin          = winapi.GetProcessMetricsWin
	GetExeDescription             = winapi.GetExeDescription
	shortGPUName                  = winapi.ShortGPUName
	GetLastInputTick              = winapi.GetLastInputTick
	GetForegroundWindowInfo       = winapi.GetForegroundWindowInfo
	SetWindowLayerWin             = winapi.SetWindowLayerWin
	IsFullscreenGameOrVideoActive = winapi.IsFullscreenGameOrVideoActive
	GetWindowTitleByHWND          = winapi.GetWindowTitleByHWND
	IsWindowAlive                 = winapi.IsWindowAlive
	IsWindowMinimized             = winapi.IsWindowMinimized
	GetWindowRectByHWND           = winapi.GetWindowRectByHWND
	ListOpenWindows               = winapi.ListOpenWindows
	BringWindowToFront            = winapi.BringWindowToFront
	CopyFileToClipboard           = winapi.CopyFileToClipboard
	MoveFileToRecycleBinWin       = winapi.MoveFileToRecycleBinWin
	RevealFileInExplorer          = winapi.RevealFileInExplorer
	OpenRecycleBinAndSelect       = winapi.OpenRecycleBinAndSelect
	newPDHGPUReader               = winapi.NewPDHGPUReader
	newNVMLReader                 = winapi.NewNVMLReader
	newWMIThermalReader           = winapi.NewWMIThermalReader
	readNvidiaSMIFallback         = winapi.ReadNvidiaSMIFallback
	NewScreenRecorder             = media.NewScreenRecorder
	OpenFileWithSystem            = media.OpenFileWithSystem
	IsVideoFile                   = media.IsVideoFile
	ExtractVideoThumbnail         = media.ExtractVideoThumbnail
	ListAudioDevices              = media.ListAudioDevices
	DefaultVoiceConfig            = media.DefaultVoiceConfig
	VoiceFormatOptions            = media.VoiceFormatOptions
	VoiceBitrateOptions           = media.VoiceBitrateOptions
	VoiceSampleRateOptions        = media.VoiceSampleRateOptions
	DefaultTTSConfig              = media.DefaultTTSConfig
	ListTTSModels                 = media.ListTTSModels
	OSMDataRoot                   = storage.OSMDataRoot
	OSMMediaRoot                  = storage.OSMMediaRoot
	HasCustomMediaDir             = storage.HasCustomMediaDir
	SetOSMMediaDir                = storage.SetOSMMediaDir
	SetOSMDataRoot                = storage.SetOSMDataRoot
	OpenFolderInExplorer          = storage.OpenFolderInExplorer
	OpenFolderDialogWin           = storage.OpenFolderDialogWin
)

func resolveOSMDataPath(filename string) string {
	return storage.ResolveOSMDataPath(filename)
}

func resolveMigratedOSMPath(path string) string {
	return storage.ResolveMigratedOSMPath(path)
}

func isManagedOSMFile(path string) bool {
	return storage.IsManagedOSMFile(path)
}

func isVoiceAudioFile(att ChatAttachment) bool {
	return media.IsVoiceAudioFile(att.Path, att.Ext)
}

func probeImageSize(path string) (int, int) {
	return media.ProbeImageSize(path)
}
