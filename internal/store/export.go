package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/jmeiracorbal/mnemo/v2/internal/domain"
	"github.com/jmeiracorbal/mnemo/v2/protocol"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
)

func (s *readStore) Export(ctx context.Context) (*ExportData, error) {
	data := &ExportData{
		Version:    "0.1.0",
		ExportedAt: Now(),
	}

	rows, err := s.q.ExportSessions(ctx)
	if err != nil {
		return nil, fmt.Errorf("export sessions: %w", err)
	}
	data.ExtensionSchemas, err = listExtensionSchemas(ctx, s.q)
	if err != nil {
		return nil, fmt.Errorf("export extension schemas: %w", err)
	}
	for _, row := range rows {
		sess := Session{
			ID: row.ID, Project: row.Project, Directory: row.Directory, StartedAt: row.StartedAt,
			EndedAt: nullablePtr(row.EndedAt), Summary: nullablePtr(row.Summary),
		}
		if row.ProvenanceID.Valid {
			if provenance, err := readProvenance(ctx, s.q, row.ProvenanceID.Int64); err == nil {
				sess.Provenance = provenance
			} else {
				return nil, fmt.Errorf("export session provenance: %w", err)
			}
		}
		if err := s.loadTagsForSession(ctx, &sess); err != nil {
			return nil, fmt.Errorf("export sessions: load tags: %w", err)
		}
		data.Sessions = append(data.Sessions, sess)
	}

	obsRows, err := s.q.ExportObservations(ctx)
	if err != nil {
		return nil, fmt.Errorf("export observations: %w", err)
	}
	for _, row := range obsRows {
		o := observationFromDB(row.ID, row.SyncID, row.SessionID, row.Type, row.Title, row.Content,
			row.ToolName, sqlNullString(row.Project), row.Scope, row.TopicKey, row.RevisionCount, row.DuplicateCount,
			row.LastSeenAt, row.CreatedAt, row.UpdatedAt, row.IsDeleted)
		if err := s.attachObservationProvenance(ctx, &o, row.ProvenanceID); err != nil {
			return nil, fmt.Errorf("export observation provenance: %w", err)
		}
		o.Extensions,err=readExtensions(ctx,s.q,o.ID,derefString(o.Project))
		if err!=nil { return nil,err }
		data.Observations = append(data.Observations, o)
	}
	if err := s.loadTagsForObservations(ctx, data.Observations); err != nil {
		return nil, fmt.Errorf("export observations: load tags: %w", err)
	}

	promptRows, err := s.q.ExportPrompts(ctx)
	if err != nil {
		return nil, fmt.Errorf("export prompts: %w", err)
	}
	for _, row := range promptRows {
		data.Prompts = append(data.Prompts, Prompt{
			ID: row.ID, SyncID: dbString(row.SyncID), SessionID: row.SessionID,
			Content: row.Content, Project: dbString(row.Project), CreatedAt: row.CreatedAt,
			IsDeleted: int64ToBool(row.IsDeleted),
		})
		if row.ProvenanceID.Valid {
			provenance, err := readProvenance(ctx, s.q, row.ProvenanceID.Int64)
			if err != nil {
				return nil, fmt.Errorf("export prompt provenance: %w", err)
			}
			data.Prompts[len(data.Prompts)-1].Provenance = provenance
		}
	}

	return data, nil
}

func (s *Store) Import(ctx context.Context, data *ExportData) (*ImportResult, error) {
	if data == nil {
		return nil, fmt.Errorf("import: nil export data")
	}
	var result *ImportResult
	if err := s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		q := tx.writeQueries()
		r := &ImportResult{}
		registered, err := listExtensionSchemas(ctx, q)
		if err != nil { return err }
		for _, schema := range data.ExtensionSchemas {
			needed, err := extensionRegistrationRequired(schema, registered)
			if err != nil { return err }
			if needed {
				return &protocol.Error{Code: protocol.CodeInvalidRequest, Message: fmt.Sprintf("extension %s version %d must be configured before importing", schema.Namespace, schema.Version)}
			}
		}
		type importedExtensions struct {
			id int64
			project string
			fields protocol.Extensions
		}
		var pending []importedExtensions

		for _, sess := range data.Sessions {
			if err := s.ensureProjectTx(ctx, tx, sess.Project); err != nil {
				return fmt.Errorf("import session %s project: %w", sess.ID, err)
			}
			owner, err := projectOwner(ctx, q, sess.Project)
			if err != nil {
				return err
			}
			sess.Project = owner
			provenanceID, err := s.optionalProvenanceTx(ctx, tx, provenanceInputFromStored(sess.Provenance))
			if err != nil {
				return fmt.Errorf("import session %s provenance: %w", sess.ID, err)
			}
			n, err := q.ImportSession(ctx, dbgen.ImportSessionParams{
				ID: sess.ID, Project: sess.Project, Directory: sess.Directory, StartedAt: sess.StartedAt,
				EndedAt: sqlNullStringPtr(sess.EndedAt), Summary: sqlNullStringPtr(sess.Summary), ProvenanceID: provenanceID,
			})
			if err != nil {
				return fmt.Errorf("import session %s: %w", sess.ID, err)
			}
			if n == 0 {
				// Only an existing session with the same owning project is
				// an expected identity conflict, not an ignored write failure.
				existing, err := q.GetSessionPayload(ctx, sess.ID)
				if err != nil {
					return fmt.Errorf("import session %s identity: %w", sess.ID, err)
				}
				if existing.Project != sess.Project {
					return &protocol.Error{Code: protocol.CodeProjectMismatch, Message: "archive session project mismatch"}
				}
			}
			if n > 0 && sess.Tags != nil {
				if err := s.setTagsForSessionTx(ctx, tx, sess.ID, sess.Tags); err != nil {
					return fmt.Errorf("import session %s: tags: %w", sess.ID, err)
				}
			}
			r.SessionsImported += int(n)
		}

		for _, obs := range data.Observations {
			if _, err := protocol.NewObservationRef(derefString(obs.Project), obs.SyncID); err != nil {
				return fmt.Errorf("import observation %d: %w", obs.ID, err)
			}
			owner, err := projectOwner(ctx, q, derefString(obs.Project))
			if err != nil {
				return err
			}
			obs.Project = &owner
			existing, err := q.GetObservationBySyncIDIncludingDeleted(ctx, sqlNullString(obs.SyncID))
			if err == nil {
				if existing.Project!=derefString(obs.Project) {
					return &protocol.Error{Code:protocol.CodeProjectMismatch,Message:"archive observation project mismatch"}
				}
				stored,err:=q.ListObservationExtensionFields(ctx,existing.ID)
				if err!=nil { return err }
				incoming,err:=prepareExtensionFields(ctx,q,existing.ID,existing.Project,obs.Extensions,true)
				if err!=nil { return err }
				if len(stored)!=len(incoming) { return extensionConflict("archive extension values conflict with existing observation") }
				for i,field:=range incoming {
					prior:=stored[i]
					if prior.Namespace!=field.Namespace||prior.Version!=field.Version||prior.FieldName!=field.FieldName||prior.FieldValue!=field.FieldValue||prior.IsIndexed!=field.IsIndexed||prior.IsUnique!=field.IsUnique {
						return extensionConflict("archive extension values conflict with existing observation")
					}
				}
				continue
			}
			if err != sql.ErrNoRows {
				return fmt.Errorf("import observation check %d: %w", obs.ID, err)
			}
			if err := s.validateImportedSessionProjectTx(ctx, tx, obs.SessionID, obs.Project); err != nil {
				return fmt.Errorf("import observation %d project: %w", obs.ID, err)
			}
			hash := hashNormalized(obs.Content)
			provenanceID, err := s.optionalProvenanceTx(ctx, tx, provenanceInputFromStored(obs.Provenance))
			if err != nil {
				return fmt.Errorf("import observation %d provenance: %w", obs.ID, err)
			}
			newID, err := q.ImportObservation(ctx, dbgen.ImportObservationParams{
				SyncID:    sqlNullString(obs.SyncID),
				SessionID: obs.SessionID, Type: obs.Type, Title: obs.Title, Content: obs.Content,
				ToolName: sqlNullStringPtr(obs.ToolName),
				Scope:    normalizeScope(obs.Scope), TopicKey: sqlNullString(domain.NormalizeTopicKey(derefString(obs.TopicKey))),
				NormalizedHash: sqlNullString(hash), RevisionCount: int64(maxInt(obs.RevisionCount, 1)),
				DuplicateCount: int64(maxInt(obs.DuplicateCount, 1)), LastSeenAt: sqlNullStringPtr(obs.LastSeenAt),
				CreatedAt: obs.CreatedAt, UpdatedAt: obs.UpdatedAt, IsDeleted: boolToInt64(obs.IsDeleted),
				ProvenanceID: provenanceID,
			})
			if err != nil {
				return fmt.Errorf("import observation %d: %w", obs.ID, err)
			}
			if obs.Tags != nil {
				if err := s.setTagsForObservationTx(ctx, tx, newID, obs.Tags); err != nil {
					return fmt.Errorf("import observation %d: tags: %w", obs.ID, err)
				}
			}
			if len(obs.Extensions)!=0 {
				pending=append(pending,importedExtensions{id:newID,project:derefString(obs.Project),fields:obs.Extensions})
			}
			r.ObservationsImported++
		}

		// All referenced observations now exist, including forward references
		// and tombstones. A conflict rolls back the complete archive.
		for _,item:=range pending {
			if err:=replaceExtensions(ctx,q,item.id,item.project,item.fields,true);err!=nil { return err }
		}

		for _, p := range data.Prompts {
			if strings.TrimSpace(p.SyncID) == "" || strings.TrimSpace(p.Project) == "" {
				return &protocol.Error{Code: protocol.CodeInvalidReference, Message: "archive prompt requires a stable sync ID and project"}
			}
			owner, err := projectOwner(ctx, q, p.Project)
			if err != nil {
				return err
			}
			p.Project = owner
			if err := s.validateImportedSessionProjectTx(ctx, tx, p.SessionID, nullableString(p.Project)); err != nil {
				return fmt.Errorf("import prompt %d project: %w", p.ID, err)
			}
			existing, err := q.GetPromptIdentityBySyncID(ctx, sqlNullString(p.SyncID))
			if err == nil {
				if existing.Project != p.Project {
					return &protocol.Error{Code: protocol.CodeProjectMismatch, Message: "archive prompt project mismatch"}
				}
				if existing.SessionID != p.SessionID {
					return &protocol.Error{Code: protocol.CodeConflict, Reason: protocol.ConflictIdentityExists, Message: "archive prompt session mismatch"}
				}
				continue
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("import prompt %d check: %w", p.ID, err)
			}
			provenanceID, err := s.optionalProvenanceTx(ctx, tx, provenanceInputFromStored(p.Provenance))
			if err != nil {
				return fmt.Errorf("import prompt %d provenance: %w", p.ID, err)
			}
			err = q.ImportPrompt(ctx, dbgen.ImportPromptParams{
				SyncID:    sqlNullString(p.SyncID),
				SessionID: p.SessionID, Content: p.Content, CreatedAt: p.CreatedAt,
				IsDeleted: boolToInt64(p.IsDeleted), ProvenanceID: provenanceID,
			})
			if err != nil {
				return fmt.Errorf("import prompt %d: %w", p.ID, err)
			}
			r.PromptsImported++
		}

		result = r
		return nil
	}); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) validateImportedSessionProjectTx(ctx context.Context, tx WriteTransaction, sessionID string, project *string) error {
	sessionProject, err := s.sessionProjectTx(ctx, tx, sessionID)
	if err != nil {
		return err
	}
	return validateSessionProjectPtrMatch(sessionProject, project)
}
