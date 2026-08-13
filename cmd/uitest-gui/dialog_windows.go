//go:build windows

package main

import (
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	comdlg32             = windows.NewLazySystemDLL("comdlg32.dll")
	procGetOpenFileNameW = comdlg32.NewProc("GetOpenFileNameW")
	procGetSaveFileNameW = comdlg32.NewProc("GetSaveFileNameW")
)

// openFilenameW mirrors Win32 OPENFILENAMEW.
type openFilenameW struct {
	lStructSize       uint32
	hwndOwner         uintptr
	hInstance         uintptr
	lpstrFilter       *uint16
	lpstrCustomFilter *uint16
	nMaxCustFilter    uint32
	nFilterIndex      uint32
	lpstrFile         *uint16
	nMaxFile          uint32
	lpstrFileTitle    *uint16
	nMaxFileTitle     uint32
	lpstrInitialDir   *uint16
	lpstrTitle        *uint16
	flags             uint32
	nFileOffset       uint16
	nFileExtension    uint16
	lpstrDefExt       *uint16
	lCustData         uintptr
	lpfnHook          uintptr
	lpTemplateName    *uint16
	pvReserved        uintptr
	dwReserved        uint32
	flagsEx           uint32
}

const (
	ofnFileMustExist = 0x00001000
	ofnPathMustExist = 0x00000800
	ofnExplorer      = 0x00080000
)

// openFileDialog shows a native "Open" dialog filtered to YAML files.
func openFileDialog() (string, error) {
	return openFileDialogFiltered("Open Test Session", "Test sessions (*.yaml;*.yml)", "*.yaml;*.yml")
}

// openResultsDialog shows a native "Open" dialog filtered to results.json files.
func openResultsDialog() (string, error) {
	return openFileDialogFiltered("Open Test Results", "Result files (results.json)", "results.json;*.json")
}

// openImageDialog shows a native "Open" dialog filtered to image files, for
// attaching manual-retest evidence screenshots.
func openImageDialog() (string, error) {
	return openFileDialogFiltered("Attach Screenshot", "Images (*.png;*.jpg;*.jpeg)", "*.png;*.jpg;*.jpeg")
}

// openCrawlDialog shows a native "Open" dialog for saved crawl JSON and
// starts in the same per-user directory used by Crawl -> Open saved.
func openCrawlDialog() (string, error) {
	return openFileDialogFilteredAt(
		"Open Saved Crawl",
		"UI test crawl files (*.json)",
		"*.json",
		filepath.Join(crawlStoreDir(), "crawls"),
	)
}

// openFileDialogFiltered shows a native "Open" dialog with a single custom
// filter (plus an "All files" fallback entry).
func openFileDialogFiltered(title, filterLabel, filterPattern string) (string, error) {
	return openFileDialogFilteredAt(title, filterLabel, filterPattern, "")
}

func openFileDialogFilteredAt(title, filterLabel, filterPattern, initialDir string) (string, error) {
	buf := make([]uint16, 4096)
	// Filter: "<label>\0<pattern>\0All files\0*.*\0\0"
	filter := utf16z(filterLabel)
	filter = append(filter, utf16z(filterPattern)...)
	filter = append(filter, utf16z("All files (*.*)")...)
	filter = append(filter, utf16z("*.*")...)
	filter = append(filter, 0) // double-null terminator

	titlePtr, _ := syscall.UTF16PtrFromString(title)
	var initialDirPtr *uint16
	if initialDir != "" {
		initialDirPtr, _ = syscall.UTF16PtrFromString(initialDir)
	}

	ofn := openFilenameW{
		lStructSize:     uint32(unsafe.Sizeof(openFilenameW{})),
		lpstrFilter:     &filter[0],
		nFilterIndex:    1,
		lpstrFile:       &buf[0],
		nMaxFile:        uint32(len(buf)),
		lpstrTitle:      titlePtr,
		lpstrInitialDir: initialDirPtr,
		flags:           ofnFileMustExist | ofnPathMustExist | ofnExplorer,
	}

	r, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if r == 0 {
		// User cancelled or error: return empty (not an error).
		return "", nil
	}
	return syscall.UTF16ToString(buf), nil
}

// saveFileDialog shows a native "Save As" dialog filtered to YAML files.
// defaultName pre-fills the filename field (base name only, e.g. "session.yaml").
func saveFileDialog(defaultName string) (string, error) {
	return saveFileDialogFiltered("Save Test Session As", defaultName, "Test sessions (*.yaml;*.yml)", "*.yaml;*.yml", "yaml")
}

// savePackagedReportDialog shows a native "Save As" dialog filtered to a
// single HTML file, for exporting the Review Results report as one
// self-contained, shareable file (screenshots/CSS/JS all inlined).
func savePackagedReportDialog(defaultName string) (string, error) {
	return saveFileDialogFiltered("Save Packaged Report", defaultName, "HTML report (*.html)", "*.html", "html")
}

// saveFileDialogFiltered shows a native "Save As" dialog with a single
// custom filter (plus an "All files" fallback entry) and a default
// extension. defaultName pre-fills the filename field (base name only).
func saveFileDialogFiltered(title, defaultName, filterLabel, filterPattern, defExt string) (string, error) {
	buf := make([]uint16, 4096)
	if defaultName != "" {
		dn := utf16FromString(defaultName)
		copy(buf, dn)
	}
	filter := utf16z(filterLabel)
	filter = append(filter, utf16z(filterPattern)...)
	filter = append(filter, utf16z("All files (*.*)")...)
	filter = append(filter, utf16z("*.*")...)
	filter = append(filter, 0) // double-null terminator

	titlePtr, _ := syscall.UTF16PtrFromString(title)
	defExtPtr, _ := syscall.UTF16PtrFromString(defExt)

	const ofnOverwritePrompt = 0x00000002
	ofn := openFilenameW{
		lStructSize:  uint32(unsafe.Sizeof(openFilenameW{})),
		lpstrFilter:  &filter[0],
		nFilterIndex: 1,
		lpstrFile:    &buf[0],
		nMaxFile:     uint32(len(buf)),
		lpstrTitle:   titlePtr,
		lpstrDefExt:  defExtPtr,
		flags:        ofnExplorer | ofnOverwritePrompt,
	}

	r, _, _ := procGetSaveFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if r == 0 {
		return "", nil
	}
	return syscall.UTF16ToString(buf), nil
}

// utf16z encodes a string to UTF-16 with a trailing null (one segment of a
// double-null-terminated filter list).
func utf16z(s string) []uint16 {
	u := utf16FromString(s)
	return append(u, 0)
}

func utf16FromString(s string) []uint16 {
	u, err := syscall.UTF16FromString(s)
	if err != nil {
		return []uint16{0}
	}
	// UTF16FromString already adds a trailing null; strip it so callers control it.
	if len(u) > 0 && u[len(u)-1] == 0 {
		u = u[:len(u)-1]
	}
	return u
}
