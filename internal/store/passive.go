package store

import (
	"context"
	"fmt"

	"github.com/jmeiracorbal/mnemo/v2/internal/domain"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// PassiveCapture extracts learnings from text and saves them as observations.
func (s *Store) PassiveCapture(ctx context.Context, p PassiveCaptureParams) (*PassiveCaptureResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	result := &PassiveCaptureResult{}

	// Redact the complete input before parsing so multiline private
	// regions cannot become individual public learnings or suggested tags.
	publicContent, err := protocol.RedactCaptureText(p.Content)
	if err != nil {
		return nil, err
	}
	learnings := domain.ExtractLearnings(publicContent)
	result.Extracted = len(learnings)

	if len(learnings) == 0 {
		return result, nil
	}

	seenTags := make(map[string]bool)
	for _, learning := range learnings {
		suggestions, err := domain.Suggest("passive", learning, learning)
		if err != nil {
			return nil, &protocol.Error{Code: protocol.CodePrivacyRestricted, Message: err.Error()}
		}
		for _, tag := range suggestions.Tags {
			if !seenTags[tag] {
				result.SuggestedTags = append(result.SuggestedTags, tag)
				seenTags[tag] = true
			}
		}
	}

	err = s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		for _, learning := range learnings {
			if err := ctx.Err(); err != nil {
				return err
			}
			title := truncateUTF8Bytes(learning, 60, "...")

			_, duplicate, err := s.addObservationTx(ctx, tx, AddObservationParams{
				SessionID:  p.SessionID,
				Type:       "passive",
				Title:      title,
				Content:    learning,
				Project:    p.Project,
				Scope:      "project",
				ToolName:   p.Source,
				Provenance: p.Provenance,
			}, deduplicateProject)
			if err != nil {
				return fmt.Errorf("passive capture save: %w", err)
			}
			if duplicate {
				result.Duplicates++
			} else {
				result.Saved++
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return result, nil
}
