package store

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/internal/domain"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// pageCursor is an opaque continuation position, not an authorization token.
type pageCursor struct {
	Query string `json:"query"`
	Created string `json:"created"`
	SyncID string `json:"sync_id"`
}

func invalidPage(message string) error {
	return &protocol.Error{Code: protocol.CodeInvalidRequest, Message: message}
}

func normalizePageTimes(from, before *string) error {
	var bounds [2]time.Time
	for i, value := range []*string{from, before} {
		if *value == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, *value)
		if err != nil {
			return invalidPage("temporal bounds must use RFC3339")
		}
		bounds[i] = t
		*value = t.UTC().Format(time.RFC3339Nano)
	}
	if *from != "" && *before != "" && !bounds[0].Before(bounds[1]) {
		return invalidPage("temporal from must precede before")
	}
	return nil
}

// ListObservationPage reads the count, identities and complete observations
// from one SQLite snapshot. The next request obtains a fresh snapshot.
func (s *readStore) ListObservationPage(ctx context.Context, input protocol.ObservationListInput) (protocol.ObservationListOutput, error) {
	var out protocol.ObservationListOutput
	provenance := input.Provenance.Value()
	if err := provenance.Validate(); err != nil {
		return out, err
	}
	if provenance == (protocol.ProvenanceFilter{}) {
		input.Provenance = nil
	}
	if input.Scope != "" && input.Scope != "project" && input.Scope != "personal" {
		return out, invalidPage("invalid observation scope")
	}
	if input.Limit < 0 || input.Limit > s.cfg.MaxSearchResults {
		return out, invalidPage(fmt.Sprintf("limit must be between 1 and %d", s.cfg.MaxSearchResults))
	}
	if input.Limit == 0 {
		input.Limit = min(10, s.cfg.MaxSearchResults)
	}
	if input.Limit < 1 {
		return out, fmt.Errorf("invalid store page limit")
	}
	if err := normalizePageTimes(&input.CreatedFrom, &input.CreatedBefore); err != nil {
		return out, err
	}
	if err := normalizePageTimes(&input.UpdatedFrom, &input.UpdatedBefore); err != nil {
		return out, err
	}
	return withReadTransaction(ctx, s, func(reader *readStore) (protocol.ObservationListOutput, error) {
		return reader.readObservationPage(ctx, input)
	})
}

func (s *readStore) readObservationPage(ctx context.Context, input protocol.ObservationListInput) (protocol.ObservationListOutput, error) {
	out := protocol.ObservationListOutput{Observations: make([]protocol.Observation, 0)}
	owner, err := projectOwner(ctx, s.q, input.ProjectID)
	if err != nil {
		return out, err
	}
	filters, err := extensionFilterJSON(ctx, s.q, SearchOptions{Project: owner, ExtensionFilters: input.ExtensionFilters})
	if err != nil {
		return out, err
	}
	cursorToken := input.Cursor
	input.Cursor = ""
	input.Tags = domain.NormalizeTagList(input.Tags)
	input.ExtensionFilters = nil
	queryJSON, err := json.Marshal(struct {
		Input protocol.ObservationListInput `json:"input"`
		Filters string `json:"filters"`
		Owner string `json:"owner"`
		Order string `json:"order"`
	}{Input: input, Filters: filters, Owner: owner, Order: "created_at_desc_sync_id_desc_v1"})
	if err != nil {
		return out, err
	}
	digest := sha256.Sum256(queryJSON)
	query := hex.EncodeToString(digest[:])
	var cursor pageCursor
	if cursorToken != "" {
		if len(cursorToken) > 2048 {
			return out, invalidPage("invalid cursor")
		}
		raw, err := base64.RawURLEncoding.Strict().DecodeString(cursorToken)
		if err != nil || json.Unmarshal(raw, &cursor) != nil || cursor.Query != query || cursor.Created == "" || cursor.SyncID == "" {
			return out, invalidPage("invalid cursor or cursor belongs to a different query")
		}
	}
	provenance := input.Provenance.Value()
	pageJSON, err := s.q.ListObservationPage(ctx, dbgen.ListObservationPageParams{
		AgentID: provenance.AgentID, SourceKindID: provenance.SourceKindID, ToolID: provenance.ToolID,
		ModelID: provenance.ModelID, McpClientID: provenance.MCPClientID,
		Project: owner, Type: input.Type, Scope: input.Scope, TopicKey: input.TopicKey,
		CreatedFrom: input.CreatedFrom, CreatedBefore: input.CreatedBefore,
		UpdatedFrom: input.UpdatedFrom, UpdatedBefore: input.UpdatedBefore,
		TagCount: len(input.Tags), TagsJson: jsonStrings(input.Tags),
		ExtensionFiltersJson: filters, CursorCreated: cursor.Created, CursorSync: sqlNullString(cursor.SyncID),
		ResultLimit: int64(input.Limit + 1),
	})
	if err != nil {
		return out, err
	}
	var page struct {
		IDs []int64 `json:"ids"`
		TotalCount int64 `json:"total_count"`
	}
	if err := json.Unmarshal([]byte(pageJSON), &page); err != nil {
		return out, err
	}
	out.TotalCount = page.TotalCount
	hasMore := len(page.IDs) > input.Limit
	if hasMore {
		page.IDs = page.IDs[:input.Limit]
	}
	for _, id := range page.IDs {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		item, err := s.GetObservation(ctx, id)
		if err != nil {
			return out, err
		}
		if item.Project == nil {
			return out, fmt.Errorf("observation without project")
		}
		namespace := *item.Project
		if input.ProjectID != "" {
			namespace = input.ProjectID
		}
		ref, err := protocol.NewObservationRef(namespace, item.SyncID)
		if err != nil {
			return out, err
		}
		out.Observations = append(out.Observations, projectObservation(ref, item))
		if hasMore && len(out.Observations) == len(page.IDs) {
			raw, err := json.Marshal(pageCursor{Query: query, Created: item.CreatedAt, SyncID: item.SyncID})
			if err != nil {
				return out, err
			}
			out.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
		}
	}
	return out, nil
}
