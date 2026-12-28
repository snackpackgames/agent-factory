package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/snackpackgames/agent-factory/internal/gemini"
)

// interactionCheckpoint records a paid interaction that may outlive this process.
type interactionCheckpoint struct {
	InteractionID string    `json:"interaction_id"`
	Automation    string    `json:"automation"`
	Provider      string    `json:"provider"`
	PromptSHA256  string    `json:"prompt_sha256"`
	StartedAt     time.Time `json:"started_at"`
}

// resumeInteraction rejoins the checkpointed interaction when it belongs to the same
// automation, provider, and prompt. An unreadable checkpoint or a failed lookup is an
// error rather than a fresh start, because starting again would pay twice.
func resumeInteraction(ctx context.Context, client *gemini.Client, path string, want interactionCheckpoint) (gemini.InteractionResponse, time.Time, bool, error) {
	var none gemini.InteractionResponse
	if path == "" {
		return none, time.Time{}, false, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return none, time.Time{}, false, nil
	}
	if err != nil {
		return none, time.Time{}, false, fmt.Errorf("read interaction checkpoint: %w", err)
	}
	var cp interactionCheckpoint
	if err := json.Unmarshal(raw, &cp); err != nil || cp.InteractionID == "" {
		return none, time.Time{}, false, fmt.Errorf("interaction checkpoint %s is invalid; delete it to start a new interaction", path)
	}
	if cp.Automation != want.Automation || cp.Provider != want.Provider || cp.PromptSHA256 != want.PromptSHA256 {
		fmt.Printf("Checkpointed interaction %s is for a different automation, provider, or prompt; starting a new one.\n", cp.InteractionID)
		return none, time.Time{}, false, nil
	}
	inter, err := client.GetInteraction(ctx, cp.InteractionID)
	var apiErr *gemini.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == 404 {
		fmt.Printf("Checkpointed interaction %s no longer exists; starting a new one.\n", cp.InteractionID)
		return none, time.Time{}, false, nil
	}
	if err != nil {
		return none, time.Time{}, false, fmt.Errorf("look up checkpointed interaction %s: %w", cp.InteractionID, err)
	}
	return inter, cp.StartedAt, true, nil
}

// writeInteractionCheckpoint saves the checkpoint through a rename, so an interrupted
// write cannot leave a truncated file. A failure only costs resumability.
func writeInteractionCheckpoint(path string, cp interactionCheckpoint) {
	if path == "" {
		return
	}
	b, err := json.Marshal(cp)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o755)
	}
	if err == nil {
		err = os.WriteFile(path+".tmp", b, 0o600)
	}
	if err == nil {
		err = os.Rename(path+".tmp", path)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "checkpoint warning: interaction %s will not be resumable: %v\n", cp.InteractionID, err)
	}
}

func clearInteractionCheckpoint(path string) {
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(os.Stderr, "checkpoint warning: could not remove %s: %v\n", path, err)
	}
}

// cancelInteraction keeps the checkpoint when cancellation fails, so the next run finds
// the interaction and tries to cancel it again.
func cancelInteraction(ctx context.Context, client *gemini.Client, id, path string) {
	if err := client.CancelInteraction(ctx, id); err != nil {
		fmt.Fprintf(os.Stderr, "cancel warning (%s): %v\n", id, err)
		return
	}
	clearInteractionCheckpoint(path)
}
