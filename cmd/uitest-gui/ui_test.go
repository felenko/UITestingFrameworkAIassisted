package main

import (
	"strings"
	"testing"
)

func TestCrawlOpenSavedUsesNativeFilePicker(t *testing.T) {
	if !strings.Contains(uiHTML, "await window.pickCrawl()") {
		t.Fatal("crawlOpenSaved must invoke the native crawl file picker")
	}
	if strings.Contains(uiHTML, "Enter a number to open") {
		t.Fatal("crawlOpenSaved still contains the prompt-and-number picker")
	}
}
