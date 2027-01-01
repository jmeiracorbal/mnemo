package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/internal/domain"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// observationDeduplication describes the domain identity policy independently
// of the component that submits a write.
type observationDeduplication uint8

const (
	preserveDistinct observationDeduplication = iota + 1
	deduplicateRecent
	deduplicateProject
)

func (s *Store) AddObservation(ctx context.Context, p AddObservationParams) (int64, error) {
	var observationID int64
	err := s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		var err error
		policy := deduplicateRecent
		if p.Strict || p.WriteMode == protocol.WriteExact || len(p.Extensions) != 0 {
			policy = preserveDistinct
		}
		observationID, _, err = s.addObservationTx(ctx, tx, p, policy)
		return err
	})
	if err != nil {
		return 0, err
	}
	return observationID, nil
}

func (s *Store) addObservationTx(ctx context.Context, tx WriteTransaction, p AddObservationParams, policy observationDeduplication) (int64, bool, error) {
	if policy != preserveDistinct && policy != deduplicateRecent && policy != deduplicateProject {
		return 0, false, fmt.Errorf("invalid observation deduplication policy")
	}
	prepared, err := s.prepareObservationWrite(p.WriteMode, p.ContentFormat, &p.Title, &p.Content)
	if err != nil {
		return 0, false, err
	}
	title, content := *prepared.title, *prepared.content
	scope := normalizeScope(p.Scope)
	normHash := hashNormalized(content)
	topicKey := domain.NormalizeTopicKey(p.TopicKey)

	q := tx.writeQueries()
	sessionProject, err := s.sessionProjectTx(ctx, tx, p.SessionID)
	if err != nil {
		return 0, false, err
	}
	owner, err := projectOwner(ctx, tx.writeQueries(), p.Project)
	if err != nil {
		return 0, false, err
	}
	if err := validateSessionProjectMatch(sessionProject, owner); err != nil {
		return 0, false, err
	}
	// Project-wide identity compares prepared content before any mutation.
	if policy == deduplicateProject {
		existingID, err := q.FindObservationByHashAndProject(ctx, dbgen.FindObservationByHashAndProjectParams{
			NormalizedHash: sqlNullString(normHash), Project: sessionProject,
		})
		if err == nil {
			return existingID, true, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, false, fmt.Errorf("project content duplicate lookup: %w", err)
		}
	}
	provenanceID, err := s.optionalProvenanceTx(ctx, tx, p.Provenance)
	if err != nil {
		return 0, false, err
	}
	if topicKey != "" {
		existingID, err := q.FindObservationByTopic(ctx, dbgen.FindObservationByTopicParams{
			TopicKey: sqlNullString(topicKey), Project: sessionProject, Scope: scope,
		})
		if err == nil {
			if p.Strict {
				return 0, false, &protocol.Error{Code: protocol.CodeConflict, Reason: protocol.ConflictIdentityExists, Message: "observation topic identity already exists"}
			}
			if err := q.UpdateObservationByTopic(ctx, dbgen.UpdateObservationByTopicParams{
				Type: p.Type, Title: title, Content: content, ToolName: sqlNullString(p.ToolName),
				TopicKey: sqlNullString(topicKey), NormalizedHash: sqlNullString(normHash), ID: existingID,
				ProvenanceID: provenanceID,
			}); err != nil {
				return 0, false, err
			}
			if p.Extensions != nil {
				if err := replaceExtensions(ctx, q, existingID, sessionProject, p.Extensions, false); err != nil {
					return 0, false, err
				}
			}
			if len(p.Tags) > 0 {
				if err := s.setTagsForObservationTx(ctx, tx, existingID, p.Tags); err != nil {
					return 0, false, err
				}
			}
			return existingID, false, nil
		}
		if err != sql.ErrNoRows {
			return 0, false, err
		}
	}

	if policy == deduplicateRecent {
		window := dedupeWindowExpression(s.cfg.DedupeWindow)
		existingID, err := q.FindDuplicateObservation(ctx, dbgen.FindDuplicateObservationParams{
			NormalizedHash: sqlNullString(normHash), Project: sessionProject, Scope: scope,
			Type: p.Type, Title: title, Window: window,
		})
		if err == nil {
			if err := q.TouchDuplicateObservation(ctx, existingID); err != nil {
				return 0, false, err
			}
			return existingID, true, nil
		}
		if err != sql.ErrNoRows {
			return 0, false, err
		}
	}
	syncID, err := newSyncID(s.entropy, "obs")
	if err != nil {
		return 0, false, err
	}
	observationID, err := q.InsertObservation(ctx, dbgen.InsertObservationParams{
		SyncID: sqlNullString(syncID), SessionID: p.SessionID, Type: p.Type, Title: title, Content: content,
		ToolName: sqlNullString(p.ToolName), Scope: scope,
		TopicKey: sqlNullString(topicKey), NormalizedHash: sqlNullString(normHash), ProvenanceID: provenanceID,
	})
	if err != nil {
		return 0, false, err
	}
	if p.Extensions != nil {
		if err := replaceExtensions(ctx, q, observationID, sessionProject, p.Extensions, false); err != nil {
			return 0, false, err
		}
	}
	if len(p.Tags) > 0 {
		if err := s.setTagsForObservationTx(ctx, tx, observationID, p.Tags); err != nil {
			return 0, false, err
		}
	}
	return observationID, false, nil
}

func (s *readStore) RecentObservations(ctx context.Context, project, scope string, limit int, tags ...string) ([]Observation, error) {
	return s.recentObservations(ctx, project, scope, limit, ContextOptions{Tags: tags})
}

func (s *readStore) RecentObservationsOpts(ctx context.Context, project, scope string, limit int, opts ContextOptions) ([]Observation, error) {
	return s.recentObservations(ctx, project, scope, limit, opts)
}

func (s *readStore) recentObservations(ctx context.Context, project, scope string, limit int, opts ContextOptions) ([]Observation, error) {
	if limit <= 0 {
		limit = s.cfg.MaxContextResults
	}
	tags := domain.NormalizeTagList(opts.Tags)
	preferTags := domain.NormalizeTagList(opts.PreferTags)
	rows, err := s.q.ListRecentObservations(ctx, dbgen.ListRecentObservationsParams{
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
	if err := s.attachObservationsProvenance(ctx, results, provenanceIDs); err != nil {
		return nil, err
	}
	if err := s.loadTagsForObservations(ctx, results); err != nil { return nil,err }
	for i:=range results {
		results[i].Extensions,err=readExtensions(ctx,s.q,results[i].ID,derefString(results[i].Project))
		if err!=nil { return nil,err }
	}
	return results,nil
}

func (s *readStore) GetObservation(ctx context.Context, id int64) (*Observation, error) {
	row, err := s.q.GetLiveObservation(ctx, id)
	if err != nil {
		return nil, err
	}
	o := observationFromDB(row.ID, row.SyncID, row.SessionID, row.Type, row.Title, row.Content,
		row.ToolName, sqlNullString(row.Project), row.Scope, row.TopicKey, row.RevisionCount, row.DuplicateCount,
		row.LastSeenAt, row.CreatedAt, row.UpdatedAt, row.IsDeleted)
	if err := s.attachObservationProvenance(ctx, &o, row.ProvenanceID); err != nil {
		return nil, err
	}
	if err := s.loadTagsForObservation(ctx, &o); err != nil { return nil,err }
	o.Extensions,err=readExtensions(ctx,s.q,o.ID,derefString(o.Project))
	if err!=nil { return nil,err }
	return &o,nil
}

func (s *Store) UpdateObservation(ctx context.Context, id int64, p UpdateObservationParams) (*Observation, error) {
	prepared, err := s.prepareObservationWrite(p.WriteMode, p.ContentFormat, p.Title, p.Content)
	if err != nil {
		return nil, err
	}
	var updated *Observation
	err = s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		q := tx.writeQueries()
		obs, err := s.getObservationTx(ctx, tx, id)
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
			topicKey = domain.NormalizeTopicKey(*p.TopicKey)
		}

		if err := q.UpdateObservationFields(ctx, dbgen.UpdateObservationFieldsParams{
			Type: typ, Title: title, Content: content,
			Scope: scope, TopicKey: sqlNullString(topicKey), NormalizedHash: sqlNullString(hashNormalized(content)), ID: id,
		}); err != nil {
			return err
		}

		if p.Extensions!=nil {
			if err:=replaceExtensions(ctx,q,id,project,*p.Extensions,false);err!=nil { return err }
		}
		if p.Tags != nil {
			if err := s.setTagsForObservationTx(ctx, tx, id, *p.Tags); err != nil {
				return err
			}
		}
		updated, err = s.getObservationTx(ctx, tx, id)
		if err != nil {
			return err
		}
		updated.Extensions, err = readExtensions(ctx, q, updated.ID, derefString(updated.Project))
		return err
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

func (s *Store) DeleteObservation(ctx context.Context, id int64) error {
	return s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		q := tx.writeQueries()
		if err := q.SoftDeleteObservation(ctx, id); err != nil {
			return err
		}
		return nil
	})
}

func (s *readStore) Timeline(ctx context.Context, observationID int64, before, after int) (*TimelineResult, error) {
	if before <= 0 {
		before = 5
	}
	if after <= 0 {
		after = 5
	}

	focus, err := s.GetObservation(ctx, observationID)
	if err != nil {
		return nil, fmt.Errorf("timeline: observation #%d not found: %w", observationID, err)
	}

	session, err := s.GetSession(ctx, focus.SessionID)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("timeline: session lookup: %w", err)
		}
		session = nil
	}

	beforeRows, err := s.q.ListTimelineBefore(ctx, dbgen.ListTimelineBeforeParams{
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
		if err := s.attachTimelineEntryProvenance(ctx, &entry, row.ProvenanceID); err != nil {
			return nil, fmt.Errorf("timeline: before provenance: %w", err)
		}
		entry.Extensions,err=readExtensions(ctx,s.q,entry.ID,derefString(entry.Project))
		if err!=nil { return nil,err }
		beforeEntries = append(beforeEntries, entry)
	}
	for i, j := 0, len(beforeEntries)-1; i < j; i, j = i+1, j-1 {
		beforeEntries[i], beforeEntries[j] = beforeEntries[j], beforeEntries[i]
	}

	afterRows, err := s.q.ListTimelineAfter(ctx, dbgen.ListTimelineAfterParams{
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
		if err := s.attachTimelineEntryProvenance(ctx, &entry, row.ProvenanceID); err != nil {
			return nil, fmt.Errorf("timeline: after provenance: %w", err)
		}
		entry.Extensions,err=readExtensions(ctx,s.q,entry.ID,derefString(entry.Project))
		if err!=nil { return nil,err }
		afterEntries = append(afterEntries, entry)
	}

	totalInRange, err := s.q.CountSessionObservations(ctx, focus.SessionID)
	if err != nil {
		return nil, fmt.Errorf("timeline: count session observations: %w", err)
	}

	return &TimelineResult{
		Focus:        *focus,
		Before:       beforeEntries,
		After:        afterEntries,
		SessionInfo:  session,
		TotalInRange: int(totalInRange),
	}, nil
}

func (s *readStore) Search(ctx context.Context, query string, opts SearchOptions) ([]SearchResult, error) {
	if err := opts.Provenance.Validate(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > s.cfg.MaxSearchResults {
		limit = s.cfg.MaxSearchResults
	}

	return withReadTransaction(ctx, s, func(reader *readStore) ([]SearchResult, error) {
		provenanceIDs, err := matchingProvenanceIDs(ctx, reader.q, opts.Provenance)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(query) == "" {
			return reader.searchByFilter(ctx, opts, limit, provenanceIDs)
		}
		return reader.searchFTS(ctx, query, opts, limit, provenanceIDs)
	})
}

func (s *readStore) searchByFilter(ctx context.Context, opts SearchOptions, limit int, provenanceIDsJSON string) ([]SearchResult, error) {
	filters,err:=extensionFilterJSON(ctx,s.q,opts)
	if err!=nil { return nil,err }
	tags := domain.NormalizeTagList(opts.Tags)
	rows, err := s.q.SearchObservationsByFilter(ctx, dbgen.SearchObservationsByFilterParams{
		PreferTagsJson: jsonStrings(domain.NormalizeTagList(opts.PreferTags)),
		Type:           opts.Type, Project: opts.Project, Scope: normalizeOptionalScope(opts.Scope),
		TopicKey: opts.TopicKey, TagCount: len(tags), TagsJson: jsonStrings(tags),
		ExtensionFiltersJson:filters, ResultLimit: int64(limit),
		ProvenanceIdsJson: provenanceIDsJSON,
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
	if err := s.attachSearchResultsProvenance(ctx, results, provenanceIDs); err != nil {
		return nil, err
	}
	if err := s.loadTagsForSearchResults(ctx, results); err != nil {
		return nil, err
	}
	for i:=range results {
		results[i].Extensions,err=readExtensions(ctx,s.q,results[i].ID,derefString(results[i].Project))
		if err!=nil { return nil,err }
	}
	return results,nil
}

func (s *readStore) searchFTS(ctx context.Context, query string, opts SearchOptions, limit int, provenanceIDsJSON string) ([]SearchResult, error) {
	filters,err:=extensionFilterJSON(ctx,s.q,opts)
	if err!=nil { return nil,err }
	ftsQuery := sanitizeFTS(query)
	tags := domain.NormalizeTagList(opts.Tags)
	rows, err := s.q.SearchObservationsFTS(ctx, dbgen.SearchObservationsFTSParams{
		PreferTagsJson: jsonStrings(domain.NormalizeTagList(opts.PreferTags)), FtsQuery: ftsQuery,
		Type: opts.Type, Project: opts.Project, Scope: normalizeOptionalScope(opts.Scope),
		TopicKey: opts.TopicKey, TagCount: len(tags), TagsJson: jsonStrings(tags),
		ExtensionFiltersJson:filters, ResultLimit: int64(limit),
		ProvenanceIdsJson: provenanceIDsJSON,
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
	if err := s.attachSearchResultsProvenance(ctx, results, provenanceIDs); err != nil {
		return nil, err
	}
	if err := s.loadTagsForSearchResults(ctx, results); err != nil {
		return nil, err
	}
	for i:=range results {
		results[i].Extensions,err=readExtensions(ctx,s.q,results[i].ID,derefString(results[i].Project))
		if err!=nil { return nil,err }
	}
	return results,nil
}

func (s *Store) AddPrompt(ctx context.Context, p AddPromptParams) (int64, error) {
	prepared, err := s.prepareObservationWrite(protocol.WriteCapture, "", nil, &p.Content)
	if err != nil {
		return 0, err
	}
	content := *prepared.content

	var promptID int64
	err = s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		sessionProject, err := s.sessionProjectTx(ctx, tx, p.SessionID)
		if err != nil {
			return err
		}
		owner, err := projectOwner(ctx, tx.writeQueries(), p.Project)
		if err != nil {
			return err
		}
		if err := validateSessionProjectMatch(sessionProject, owner); err != nil {
			return err
		}
		syncID, err := newSyncID(s.entropy, "prompt")
		if err != nil {
			return err
		}
		provenanceID, err := s.optionalProvenanceTx(ctx, tx, p.Provenance)
		if err != nil {
			return err
		}
		promptID, err = tx.writeQueries().InsertPrompt(ctx, dbgen.InsertPromptParams{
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

func (s *readStore) RecentPrompts(ctx context.Context, project string, limit int) ([]Prompt, error) {
	if limit <= 0 {
		limit = 20
	}

	rows, err := s.q.ListRecentPrompts(ctx, dbgen.ListRecentPromptsParams{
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
	if err := s.attachPromptsProvenance(ctx, results, provenanceIDs); err != nil {
		return nil, err
	}
	return results, nil
}

func (s *readStore) SearchPrompts(ctx context.Context, query string, project string, limit int) ([]Prompt, error) {
	if limit <= 0 {
		limit = 10
	}

	rows, err := s.q.SearchPromptsFTS(ctx, dbgen.SearchPromptsFTSParams{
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
	if err := s.attachPromptsProvenance(ctx, results, provenanceIDs); err != nil {
		return nil, err
	}
	return results, nil
}

func (s *Store) sessionProjectTx(ctx context.Context, tx WriteTransaction, sessionID string) (string, error) {
	payload, err := tx.writeQueries().GetSessionPayload(ctx, sessionID)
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
	if err := requireActiveExecutionProject(ctx, tx.writeQueries(), project); err != nil {
		return "", err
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


func (s *Store) getObservationTx(ctx context.Context, tx WriteTransaction, id int64) (*Observation, error) {
	q := tx.writeQueries()
	row, err := q.GetLiveObservation(ctx, id)
	if err != nil {
		return nil, err
	}
	o := observationFromDB(row.ID, row.SyncID, row.SessionID, row.Type, row.Title, row.Content,
		row.ToolName, sqlNullString(row.Project), row.Scope, row.TopicKey, row.RevisionCount, row.DuplicateCount,
		row.LastSeenAt, row.CreatedAt, row.UpdatedAt, row.IsDeleted)
	if err := attachObservationProvenanceTx(ctx, q, &o, row.ProvenanceID); err != nil {
		return nil, err
	}
	if err := s.loadTagsForObservationTx(ctx, tx, &o); err != nil {
		return nil, err
	}
	return &o, nil
}
