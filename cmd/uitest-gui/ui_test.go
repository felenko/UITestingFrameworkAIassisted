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

// The Live tab's case list filters the Assertions and Log panes; clearing the
// filter must not require scrolling back up, hence the sticky "Current Session"
// row pinned to the top of the list.
func TestLiveCaseFilter(t *testing.T) {
	for _, want := range []string{
		`all.onclick=()=>selectCase('')`,    // sticky row clears the filter
		`.caselist .ci-all{position:sticky`, // ...without scrolling
		`d.onclick=()=>selectCase(id)`,      // case rows select
		`function logline(s,caseId)`,        // log lines are case-tagged
		`logline('['+e.level+'] '+e.message,e.caseId)`,
		`if(e.caseId)d.dataset.case=e.caseId`, // assertions are case-tagged
	} {
		if !strings.Contains(uiHTML, want) {
			t.Fatalf("ui.html missing %q", want)
		}
	}
}
