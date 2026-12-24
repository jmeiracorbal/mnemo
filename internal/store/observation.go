package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func (s *Store) AddObservation(p AddObservationParams) (int64, error) {
	prepared, err := s.prepareObservationWrite(p.WriteMode, p.ContentFormat, &p.Title, &p.Content)
	if err != nil {
		return 0, err
	}
	title, content := *prepared.title, *prepared.content
	scope := normalizeScope(p.Scope)
	normHash := hashNormalized(content)
	topicKey := normalizeTopicKey(p.TopicKey)

	var observationID int64
	err = s.withTx(func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		sessionProject, err := s.sessionProjectTx(tx, p.SessionID)
		if err != nil {
			return err
		}
		if err := validateSessionProjectMatch(sessionProject, p.Project); err != nil {
			return err
		}
		provenanceID, err := s.optionalProvenanceTx(tx, p.Provenance)
		if err != nil {
			return err
		}
		if topicKey != "" {
			existingID, err := q.FindObservationByTopic(context.Background(), dbgen.FindObservationByTopicParams{
				TopicKey: sqlNullString(topicKey), Project: sessionProject, Scope: scope,
			})
			if err == nil {
				if p.Strict {
					return &protocol.Error{Code: protocol.CodeConflict, Reason: protocol.ConflictIdentityExists, Message: "observation topic identity already exists"}
				}
				if err := q.UpdateObservationByTopic(context.Background(), dbgen.UpdateObservationByTopicParams{
					Type: p.Type, Title: title, Content: content, ToolName: sqlNullString(p.ToolName),
					TopicKey: sqlNullString(topicKey), NormalizedHash: sqlNullString(normHash), ID: existingID,
					ProvenanceID: provenanceID,
				}); err != nil {
					return err
				}
				observationID = existingID
				if p.Extensions!=nil {
					if err:=replaceExtensions(context.Background(),q,existingID,sessionProject,p.Extensions,false);err!=nil { return err }
				}
				if len(p.Tags) > 0 {
					if err := s.setTagsForObservationTx(tx, existingID, p.Tags); err != nil {
						return err
					}
				}
				return nil
			}
			if err != sql.ErrNoRows {
				return err
			}
		}

		if !p.Strict && p.WriteMode != protocol.WriteExact && len(p.Extensions)==0 {
		window := dedupeWindowExpression(s.cfg.DedupeWindow)
		existingID, err := q.FindDuplicateObservation(context.Background(), dbgen.FindDuplicateObservationParams{
			NormalizedHash: sqlNullString(normHash), Project: sessionProject, Scope: scope,
			Type: p.Type, Title: title, Window: window,
		})
		if err == nil {
			if err := q.TouchDuplicateObservation(context.Background(), existingID); err != nil {
				return err
			}
			observationID = existingID
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}

		}
		syncID := newSyncID("obs")
		observationID, err = q.InsertObservation(context.Background(), dbgen.InsertObservationParams{
			SyncID: sqlNullString(syncID), SessionID: p.SessionID, Type: p.Type, Title: title, Content: content,
			ToolName: sqlNullString(p.ToolName), Scope: scope,
			TopicKey: sqlNullString(topicKey), NormalizedHash: sqlNullString(normHash), ProvenanceID: provenanceID,
		})
		if err != nil {
			return err
		}
		if p.Extensions!=nil {
			if err:=replaceExtensions(context.Background(),q,observationID,sessionProject,p.Extensions,false);err!=nil { return err }
		}
		if len(p.Tags) > 0 {
			if err := s.setTagsForObservationTx(tx, observationID, p.Tags); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return observationID, nil
}

func (s *Store) RecentObservations(project, scope string, limit int, tags ...string) ([]Observation, error) {
	return s.recentObservations(project, scope, limit, ContextOptions{Tags: tags})
}

func (s *Store) RecentObservationsOpts(project, scope string, limit int, opts ContextOptions) ([]Observation, error) {
	return s.recentObservations(project, scope, limit, opts)
}

func (s *Store) recentObservations(project, scope string, limit int, opts ContextOptions) ([]Observation, error) {
	if limit <= 0 {
		limit = s.cfg.MaxContextResults
	}
	tags := normalizeTagList(opts.Tags)
	preferTags := normalizeTagList(opts.PreferTags)
	rows, err := s.q.ListRecentObservations(context.Background(), dbgen.ListRecentObservationsParams{
		TopicKey: strings.TrimSpace(opts.TopicKey), PreferTagsJson: jsonStrings(preferTags),
		Project: project, Scope: normalizeOptionalScope(scope), TagCount: len(tags),
		TagsJson: jsonStrings(tags), ResultLimit: int64(limit),
	})
	if err != nil {
		return nil, err
	}
	results := make([]Observation, 0, len(rows))
	provenanceIDs := make([]sql.NullInt64, 0, len(rows))
	for _, row := range rows {
		results = append(results, observationFromRecentRow(row))
		provenanceIDs = append(provenanceIDs, row.ProvenanceID)
	}
	if err := s.attachObservationsProvenance(results, provenanceIDs); err != nil {
		return nil, err
	}
	if err := s.loadTagsForObservations(results); err != nil { return nil,err }
	for i:=range results {
		results[i].Extensions,err=readExtensions(context.Background(),s.q,results[i].ID,derefString(results[i].Project))
		if err!=nil { return nil,err }
	}
	return results,nil
}

func (s *Store) GetObservation(id int64) (*Observation, error) {
	row, err := s.q.GetLiveObservation(context.Background(), id)
	if err != nil {
		return nil, err
	}
	o := observationFromDB(row.ID, row.SyncID, row.SessionID, row.Type, row.Title, row.Content,
		row.ToolName, sqlNullString(row.Project), row.Scope, row.TopicKey, row.RevisionCount, row.DuplicateCount,
		row.LastSeenAt, row.CreatedAt, row.UpdatedAt, row.IsDeleted)
	if err := s.attachObservationProvenance(&o, row.ProvenanceID); err != nil {
		return nil, err
	}
	if err := s.loadTagsForObservation(&o); err != nil { return nil,err }
	o.Extensions,err=readExtensions(context.Background(),s.q,o.ID,derefString(o.Project))
	if err!=nil { return nil,err }
	return &o,nil
}

func (s *Store) UpdateObservation(id int64, p UpdateObservationParams) (*Observation, error) {
	prepared, err := s.prepareObservationWrite(p.WriteMode, p.ContentFormat, p.Title, p.Content)
	if err != nil {
		return nil, err
	}
	var updated *Observation
	err = s.withTx(func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		obs, err := s.getObservationTx(tx, id)
		if err != nil {
			return err
		}

		if p.ExpectedRevision != nil {
			if *p.ExpectedRevision < 1 {
				return &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "expected_revision must be positive"}
			}
			if obs.RevisionCount != *p.ExpectedRevision {
				return &protocol.Error{Code: protocol.CodeConflict, Reason: protocol.ConflictStaleRevision, Message: "observation revision does not match"}
			}
		}
		typ := obs.Type
		title := obs.Title
		content := obs.Content
		project := derefString(obs.Project)
		scope := obs.Scope
		topicKey := derefString(obs.TopicKey)

		if p.Type != nil {
			typ = *p.Type
		}
		if prepared.title != nil {
			title = *prepared.title
		}
		if prepared.content != nil {
			content = *prepared.content
		}
		if p.Project != nil {
			if err := validateSessionProjectMatch(project, *p.Project); err != nil {
				return err
			}
		}
		if p.Scope != nil {
			scope = normalizeScope(*p.Scope)
		}
		if p.TopicKey != nil {
			topicKey = normalizeTopicKey(*p.TopicKey)
		}

		if err := q.UpdateObservationFields(context.Background(), dbgen.UpdateObservationFieldsParams{
			Type: typ, Title: title, Content: content,
			Scope: scope, TopicKey: sqlNullString(topicKey), NormalizedHash: sqlNullString(hashNormalized(content)), ID: id,
		}); err != nil {
			return err
		}

		if p.Extensions!=nil {
			if err:=replaceExtensions(context.Background(),q,id,project,*p.Extensions,false);err!=nil { return err }
		}
		if p.Tags != nil {
			if err := s.setTagsForObservationTx(tx, id, *p.Tags); err != nil {
				return err
			}
		}
		updated, err = s.getObservationTx(tx, id)
		if err != nil {
			return err
		}
		updated.Extensions, err = readExtensions(context.Background(), q, updated.ID, derefString(updated.Project))
		return err
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

func (s *Store) DeleteObservation(id int64) error {
	return s.withTx(func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.SoftDeleteObservation(context.Background(), id); err != nil {
			return err
		}
		return nil
	})
}

func (s *Store) Timeline(observationID int64, before, after int) (*TimelineResult, error) {
	if before <= 0 {
		before = 5
	}
	if after <= 0 {
		after = 5
	}

	focus, err := s.GetObservation(observationID)
	if err != nil {
		return nil, fmt.Errorf("timeline: observation #%d not found: %w", observationID, err)
	}

	session, err := s.GetSession(focus.SessionID)
	if err != nil {
		session = nil
	}

	beforeRows, err := s.q.ListTimelineBefore(context.Background(), dbgen.ListTimelineBeforeParams{
		SessionID: focus.SessionID, ObservationID: observationID, ResultLimit: int64(before),
	})
	if err != nil {
		return nil, fmt.Errorf("timeline: before query: %w", err)
	}
	beforeEntries := make([]TimelineEntry, 0, len(beforeRows))
	for _, row := range beforeRows {
		entry := TimelineEntry{
			ID: row.ID, SessionID: row.SessionID, Type: row.Type, Title: row.Title, Content: row.Content,
			ToolName: nullablePtr(row.ToolName), Project: nullablePtr(sqlNullString(row.Project)), Scope: row.Scope,
			TopicKey: nullablePtr(row.TopicKey), RevisionCount: int(row.RevisionCount),
			DuplicateCount: int(row.DuplicateCount), LastSeenAt: nullablePtr(row.LastSeenAt),
			CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, IsDeleted: int64ToBool(row.IsDeleted),
		}
		if err := s.attachTimelineEntryProvenance(&entry, row.ProvenanceID); err != nil {
			return nil, fmt.Errorf("timeline: before provenance: %w", err)
		}
		entry.Extensions,err=readExtensions(context.Background(),s.q,entry.ID,derefString(entry.Project))
		if err!=nil { return nil,err }
		beforeEntries = append(beforeEntries, entry)
	}
	for i, j := 0, len(beforeEntries)-1; i < j; i, j = i+1, j-1 {
		beforeEntries[i], beforeEntries[j] = beforeEntries[j], beforeEntries[i]
	}

	afterRows, err := s.q.ListTimelineAfter(context.Background(), dbgen.ListTimelineAfterParams{
		SessionID: focus.SessionID, ObservationID: observationID, ResultLimit: int64(after),
	})
	if err != nil {
		return nil, fmt.Errorf("timeline: after query: %w", err)
	}
	afterEntries := make([]TimelineEntry, 0, len(afterRows))
	for _, row := range afterRows {
		entry := TimelineEntry{
			ID: row.ID, SessionID: row.SessionID, Type: row.Type, Title: row.Title, Content: row.Content,
			ToolName: nullablePtr(row.ToolName), Project: nullablePtr(sqlNullString(row.Project)), Scope: row.Scope,
			TopicKey: nullablePtr(row.TopicKey), RevisionCount: int(row.RevisionCount),
			DuplicateCount: int(row.DuplicateCount), LastSeenAt: nullablePtr(row.LastSeenAt),
			CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, IsDeleted: int64ToBool(row.IsDeleted),
		}
		if err := s.attachTimelineEntryProvenance(&entry, row.ProvenanceID); err != nil {
			return nil, fmt.Errorf("timeline: after provenance: %w", err)
		}
		entry.Extensions,err=readExtensions(context.Background(),s.q,entry.ID,derefString(entry.Project))
		if err!=nil { return nil,err }
		afterEntries = append(afterEntries, entry)
	}

	totalInRange, _ := s.q.CountSessionObservations(context.Background(), focus.SessionID)

	return &TimelineResult{
		Focus:        *focus,
		Before:       beforeEntries,
		After:        afterEntries,
		SessionInfo:  session,
		TotalInRange: int(totalInRange),
	}, nil
}

func (s *Store) Search(query string, opts SearchOptions) ([]SearchResult, error) {
	limit := opts.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > s.cfg.MaxSearchResults {
		limit = s.cfg.MaxSearchResults
	}

	if strings.TrimSpace(query) == "" {
		return s.searchByFilter(opts, limit)
	}
	return s.searchFTS(query, opts, limit)
}

func (s *Store) searchByFilter(opts SearchOptions, limit int) ([]SearchResult, error) {
	filters,err:=extensionFilterJSON(context.Background(),s.q,opts)
	if err!=nil { return nil,err }
	tags := normalizeTagList(opts.Tags)
	rows, err := s.q.SearchObservationsByFilter(context.Background(), dbgen.SearchObservationsByFilterParams{
		PreferTagsJson: jsonStrings(normalizeTagList(opts.PreferTags)),
		Type:           opts.Type, Project: opts.Project, Scope: normalizeOptionalScope(opts.Scope),
		TopicKey: opts.TopicKey, TagCount: len(tags), TagsJson: jsonStrings(tags),
		ExtensionFiltersJson:filters, ResultLimit: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	results := make([]SearchResult, 0, len(rows))
	provenanceIDs := make([]sql.NullInt64, 0, len(rows))
	for _, row := range rows {
		results = append(results, searchResultFromFilterRow(row))
		provenanceIDs = append(provenanceIDs, row.ProvenanceID)
	}
	if err := s.attachSearchResultsProvenance(results, provenanceIDs); err != nil {
		return nil, err
	}
	if err := s.loadTagsForSearchResults(results); err != nil {
		return nil, err
	}
	for i:=range results {
		results[i].Extensions,err=readExtensions(context.Background(),s.q,results[i].ID,derefString(results[i].Project))
		if err!=nil { return nil,err }
	}
	return results,nil
}

func (s *Store) searchFTS(query string, opts SearchOptions, limit int) ([]SearchResult, error) {
	filters,err:=extensionFilterJSON(context.Background(),s.q,opts)
	if err!=nil { return nil,err }
	ftsQuery := sanitizeFTS(query)
	tags := normalizeTagList(opts.Tags)
	rows, err := s.q.SearchObservationsFTS(context.Background(), dbgen.SearchObservationsFTSParams{
		PreferTagsJson: jsonStrings(normalizeTagList(opts.PreferTags)), FtsQuery: ftsQuery,
		Type: opts.Type, Project: opts.Project, Scope: normalizeOptionalScope(opts.Scope),
		TopicKey: opts.TopicKey, TagCount: len(tags), TagsJson: jsonStrings(tags),
		ExtensionFiltersJson:filters, ResultLimit: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	results := make([]SearchResult, 0, len(rows))
	provenanceIDs := make([]sql.NullInt64, 0, len(rows))
	for _, row := range rows {
		results = append(results, searchResultFromFTSRow(row))
		provenanceIDs = append(provenanceIDs, row.ProvenanceID)
	}
	if err := s.attachSearchResultsProvenance(results, provenanceIDs); err != nil {
		return nil, err
	}
	if err := s.loadTagsForSearchResults(results); err != nil {
		return nil, err
	}
	for i:=range results {
		results[i].Extensions,err=readExtensions(context.Background(),s.q,results[i].ID,derefString(results[i].Project))
		if err!=nil { return nil,err }
	}
	return results,nil
}

func (s *Store) AddPrompt(p AddPromptParams) (int64, error) {
	content := stripPrivateTags(p.Content)
	if len(content) > s.cfg.MaxObservationLength {
		content = content[:s.cfg.MaxObservationLength] + "... [truncated]"
	}

	var promptID int64
	err := s.withTx(func(tx *sql.Tx) error {
		sessionProject, err := s.sessionProjectTx(tx, p.SessionID)
		if err != nil {
			return err
		}
		if err := validateSessionProjectMatch(sessionProject, p.Project); err != nil {
			return err
		}
		syncID := newSyncID("prompt")
		provenanceID, err := s.optionalProvenanceTx(tx, p.Provenance)
		if err != nil {
			return err
		}
		promptID, err = s.q.WithTx(tx).InsertPrompt(context.Background(), dbgen.InsertPromptParams{
			SyncID: sqlNullString(syncID), SessionID: p.SessionID, Content: content,
			IsDeleted: 0, ProvenanceID: provenanceID,
		})
		if err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return promptID, nil
}

func (s *Store) RecentPrompts(project string, limit int) ([]Prompt, error) {
	if limit <= 0 {
		limit = 20
	}

	rows, err := s.q.ListRecentPrompts(context.Background(), dbgen.ListRecentPromptsParams{
		Project: project, ResultLimit: int64(limit),
	})
	if err != nil {
		return nil, err
	}
	results := make([]Prompt, 0, len(rows))
	provenanceIDs := make([]sql.NullInt64, 0, len(rows))
	for _, row := range rows {
		results = append(results, Prompt{
			ID: row.ID, SyncID: dbString(row.SyncID), SessionID: row.SessionID,
			Content: row.Content, Project: dbString(row.Project), CreatedAt: row.CreatedAt,
		})
		provenanceIDs = append(provenanceIDs, row.ProvenanceID)
	}
	if err := s.attachPromptsProvenance(results, provenanceIDs); err != nil {
		return nil, err
	}
	return results, nil
}

func (s *Store) SearchPrompts(query string, project string, limit int) ([]Prompt, error) {
	if limit <= 0 {
		limit = 10
	}

	rows, err := s.q.SearchPromptsFTS(context.Background(), dbgen.SearchPromptsFTSParams{
		FtsQuery: sanitizeFTS(query), Project: project, ResultLimit: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("search prompts: %w", err)
	}
	results := make([]Prompt, 0, len(rows))
	provenanceIDs := make([]sql.NullInt64, 0, len(rows))
	for _, row := range rows {
		results = append(results, Prompt{
			ID: row.ID, SyncID: dbString(row.SyncID), SessionID: row.SessionID,
			Content: row.Content, Project: dbString(row.Project), CreatedAt: row.CreatedAt,
		})
		provenanceIDs = append(provenanceIDs, row.ProvenanceID)
	}
	if err := s.attachPromptsProvenance(results, provenanceIDs); err != nil {
		return nil, err
	}
	return results, nil
}

func (s *Store) sessionProjectTx(tx *sql.Tx, sessionID string) (string, error) {
	payload, err := s.q.WithTx(tx).GetSessionPayload(context.Background(), sessionID)
	if err != nil {
		return "", err
	}
	if payload.IsDeleted != 0 {
		return "", &protocol.Error{Code: protocol.CodeNotFound, Message: "session is deleted"}
	}
	project := strings.TrimSpace(payload.Project)
	if project == "" {
		return "", fmt.Errorf("session %q has empty project", sessionID)
	}
	return project, nil
}

func validateSessionProjectMatch(sessionProject, providedProject string) error {
	providedProject = strings.TrimSpace(providedProject)
	if providedProject == "" || providedProject == sessionProject {
		return nil
	}
	return fmt.Errorf("project %q does not match session project %q", providedProject, sessionProject)
}

func validateSessionProjectPtrMatch(sessionProject string, providedProject *string) error {
	if providedProject == nil {
		return nil
	}
	return validateSessionProjectMatch(sessionProject, *providedProject)
}

func normalizeTagList(raw []string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, r := range raw {
		if n := normalizeTag(r); n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

func (s *Store) getObservationTx(tx *sql.Tx, id int64) (*Observation, error) {
	q := s.q.WithTx(tx)
	row, err := q.GetLiveObservation(context.Background(), id)
	if err != nil {
		return nil, err
	}
	o := observationFromDB(row.ID, row.SyncID, row.SessionID, row.Type, row.Title, row.Content,
		row.ToolName, sqlNullString(row.Project), row.Scope, row.TopicKey, row.RevisionCount, row.DuplicateCount,
		row.LastSeenAt, row.CreatedAt, row.UpdatedAt, row.IsDeleted)
	if err := attachObservationProvenanceTx(q, &o, row.ProvenanceID); err != nil {
		return nil, err
	}
	if err := s.loadTagsForObservationTx(tx, &o); err != nil {
		return nil, err
	}
	return &o, nil
}
