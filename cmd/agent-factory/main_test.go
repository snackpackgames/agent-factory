package main

import (
	"testing"

	"github.com/snackpackgames/agent-factory/internal/gemini"
)

func TestShouldCancelForTokenCap(t *testing.T) {
	tests := []struct {
		name          string
		status        string
		usage         *gemini.InteractionUsage
		maxCumulative int64
		want          bool
	}{
		{
			name:          "cancels in_progress interaction over cap",
			status:        "in_progress",
			usage:         &gemini.InteractionUsage{TotalTokens: 3_000_000},
			maxCumulative: 2_500_000,
			want:          true,
		},
		{
			name:          "does not cancel completed interaction over cap",
			status:        "completed",
			usage:         &gemini.InteractionUsage{TotalTokens: 7_478_822},
			maxCumulative: 2_500_000,
			want:          false,
		},
		{
			name:          "does not cancel failed interaction over cap",
			status:        "failed",
			usage:         &gemini.InteractionUsage{TotalTokens: 3_000_000},
			maxCumulative: 2_500_000,
			want:          false,
		},
		{
			name:          "does not cancel when under cap",
			status:        "in_progress",
			usage:         &gemini.InteractionUsage{TotalTokens: 2_500_000},
			maxCumulative: 2_500_000,
			want:          false,
		},
		{
			name:          "does not cancel when cap disabled",
			status:        "in_progress",
			usage:         &gemini.InteractionUsage{TotalTokens: 9_000_000},
			maxCumulative: 0,
			want:          false,
		},
		{
			name:          "does not cancel when usage is nil",
			status:        "in_progress",
			usage:         nil,
			maxCumulative: 2_500_000,
			want:          false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			inter := gemini.InteractionResponse{
				Status: tc.status,
				Usage:  tc.usage,
			}
			if got := shouldCancelForTokenCap(inter, tc.maxCumulative); got != tc.want {
				t.Fatalf("shouldCancelForTokenCap(%q, %+v, %d) = %v, want %v",
					tc.status, tc.usage, tc.maxCumulative, got, tc.want)
			}
		})
	}
}
