package apprecommendation

import (
	dom "pulsefeed/internal/domain/recommendation"
	"testing"
	"time"
)

func TestHistoryWeight(t *testing.T) {
	at := time.Now()
	row := dom.InterestClip{PlayCount: 2, CompletedCount: 1, LastSeen: at.Add(-7 * 24 * time.Hour)}
	if historyWeight(row, at) != 2 {
		t.Fatal("expected weekly decay")
	}
	row.SkipCount = 1
	if historyWeight(row, at) != 1 {
		t.Fatal("expected skip discount")
	}
}
