//go:build windows

package main

import (
	"os"
	"path/filepath"
)

// chromiumCandidates: the standard Windows install locations. Edge ships with
// Windows 10/11, so the PDF export path is effectively always available here.
func chromiumCandidates() []string {
	roots := []string{
		os.Getenv("ProgramFiles"),      // C:\Program Files
		os.Getenv("ProgramFiles(x86)"), // C:\Program Files (x86)
		os.Getenv("LOCALAPPDATA"),      // per-user Chrome installs
	}
	rel := []string{
		filepath.Join("Google", "Chrome", "Application", "chrome.exe"),
		filepath.Join("Chromium", "Application", "chrome.exe"),
		filepath.Join("Microsoft", "Edge", "Application", "msedge.exe"),
		filepath.Join("BraveSoftware", "Brave-Browser", "Application", "brave.exe"),
	}
	var out []string
	for _, r := range roots {
		if r == "" {
			continue
		}
		for _, b := range rel {
			out = append(out, filepath.Join(r, b))
		}
	}
	return out
}
