package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/jmeiracorbal/mnemo/v2/protocol"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
)

func (s *Store) Export() (*ExportData, error) {
	data := &ExportData{
		Version:    "0.1.0",
		ExportedAt: Now(),
	}

	rows, err := s.q.ExportSessions(context.Background())
	if err != nil {
		return nil, fmt.Errorf("export sessions: %w", err)
	}
	data.ExtensionSchemas, err = listExtensionSchemas(context.Background(), s.q)
	if err != nil {
		return nil, fmt.Errorf("export extension schemas: %w", err)
	}
	for _, row := range rows {
		sess := Session{
			ID: row.ID, Project: row.Project, Directory: row.Directory, StartedAt: row.StartedAt,
			EndedAt: nullablePtr(row.EndedAt), Summary: nullablePtr(row.Summary),
		}
		if row.ProvenanceID.Valid {
			if provenance, err := s.getProvenance(context.Background(), row.ProvenanceID.Int64); err == nil {
				sess.Provenance = provenance
			} else {
				return nil, fmt.Errorf("export session provenance: %w", err)
			}
		}
		if err := s.loadTagsForSession(context.Background(), &sess); err != nil {
			return nil, fmt.Errorf("export sessions: load tags: %w", err)
		}
		data.Sessions = append(data.Sessions, sess)
	}

	obsRows, err := s.q.ExportObservations(context.Background())
	if err != nil {
		return nil, fmt.Errorf("export observations: %w", err)
	}
	for _, row := range obsRows {
		o := observationFromDB(row.ID, row.SyncID, row.SessionID, row.Type, row.Title, row.Content,
			row.ToolName, sqlNullString(row.Project), row.Scope, row.TopicKey, row.RevisionCount, row.DuplicateCount,
			row.LastSeenAt, row.CreatedAt, row.UpdatedAt, row.IsDeleted)
		if err := s.attachObservationProvenance(context.Background(), &o, row.ProvenanceID); err != nil {
			return nil, fmt.Errorf("export observation provenance: %w", err)
		}
		o.Extensions,err=readExtensions(context.Background(),s.q,o.ID,derefString(o.Project))
		if err!=nil { return nil,err }
		data.Observations = append(data.Observations, o)
	}
	if err := s.loadTagsForObservations(context.Background(), data.Observations); err != nil {
		return nil, fmt.Errorf("export observations: load tags: %w", err)
	}

	promptRows, err := s.q.ExportPrompts(context.Background())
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
			provenance, err := s.getProvenance(context.Background(), row.ProvenanceID.Int64)
			if err != nil {
				return nil, fmt.Errorf("export prompt provenance: %w", err)
			}
			data.Prompts[len(data.Prompts)-1].Provenance = provenance
		}
	}

	return data, nil
}

func (s *Store) Import(data *ExportData) (*ImportResult, error) {
	if data == nil {
		return nil, fmt.Errorf("import: nil export data")
	}
	var result *ImportResult
	if err := s.withTx(func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		r := &ImportResult{}
		ctx:=context.Background()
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
			provenanceID, err := s.optionalProvenanceTx(ctx, tx, provenanceInputFromStored(
				sess.Provenance,
				ProvenanceInput{AgentID: AgentCLI, SourceKindID: SourceImport, ToolID: ToolMnemoImport},
			))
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
			if n > 0 && sess.Tags != nil {
				if err := s.setTagsForSessionTx(ctx, tx, sess.ID, sess.Tags); err != nil {
					return fmt.Errorf("import session %s: tags: %w", sess.ID, err)
				}
			}
			r.SessionsImported += int(n)
		}

		for _, obs := range data.Observations {
			if obs.SyncID != "" {
				existing, err := q.GetObservationBySyncIDIncludingDeleted(ctx, sqlNullString(obs.SyncID))
				if err == nil {
					if existing.Project!=derefString(obs.Project) {
						return &protocol.Error{Code:protocol.CodeProjectMismatch,Message:"archive observation project mismatch"}
					}
					stored,err:=readExtensions(ctx,q,existing.ID,existing.Project)
					if err!=nil { return err }
					if len(stored)!=0||len(obs.Extensions)!=0 {
						left,err:=json.Marshal(stored);if err!=nil { return err }
						right,err:=json.Marshal(obs.Extensions);if err!=nil { return err }
						if string(left)!=string(right) { return extensionConflict("archive extension values conflict with existing observation") }
					}
					continue
				}
				if err != sql.ErrNoRows {
					return fmt.Errorf("import observation check %d: %w", obs.ID, err)
				}
			} else {
				if len(obs.Extensions)!=0 {
					return &protocol.Error{Code:protocol.CodeInvalidReference,Message:"archive extended observation requires a stable reference"}
				}
				count, err := q.CountObservationsByHash(context.Background(), sqlNullString(hashNormalized(obs.Content)))
				if err != nil {
					return fmt.Errorf("import observation check %d: %w", obs.ID, err)
				}
				if count > 0 {
					continue
				}
			}
			if err := s.validateImportedSessionProjectTx(tx, obs.SessionID, obs.Project); err != nil {
				return fmt.Errorf("import observation %d project: %w", obs.ID, err)
			}
			hash := hashNormalized(obs.Content)
			provenanceID, err := s.optionalProvenanceTx(ctx, tx, provenanceInputFromStored(
				obs.Provenance,
				ProvenanceInput{AgentID: AgentCLI, SourceKindID: SourceImport, ToolID: ToolMnemoImport},
			))
			if err != nil {
				return fmt.Errorf("import observation %d provenance: %w", obs.ID, err)
			}
			newID, err := q.ImportObservation(ctx, dbgen.ImportObservationParams{
				SyncID:    sqlNullString(normalizeExistingSyncID(obs.SyncID, "obs")),
				SessionID: obs.SessionID, Type: obs.Type, Title: obs.Title, Content: obs.Content,
				ToolName: sqlNullStringPtr(obs.ToolName),
				Scope:    normalizeScope(obs.Scope), TopicKey: sqlNullString(normalizeTopicKey(derefString(obs.TopicKey))),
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
			if err := s.validateImportedSessionProjectTx(tx, p.SessionID, nullableString(p.Project)); err != nil {
				return fmt.Errorf("import prompt %d project: %w", p.ID, err)
			}
			provenanceID, err := s.optionalProvenanceTx(ctx, tx, provenanceInputFromStored(
				p.Provenance,
				ProvenanceInput{AgentID: AgentCLI, SourceKindID: SourceImport, ToolID: ToolMnemoImport},
			))
			if err != nil {
				return fmt.Errorf("import prompt %d provenance: %w", p.ID, err)
			}
			err = q.ImportPrompt(context.Background(), dbgen.ImportPromptParams{
				SyncID:    sqlNullString(normalizeExistingSyncID(p.SyncID, "prompt")),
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

func (s *Store) validateImportedSessionProjectTx(tx *sql.Tx, sessionID string, project *string) error {
	sessionProject, err := s.sessionProjectTx(context.Background(), tx, sessionID)
	if err != nil {
		return err
	}
	return validateSessionProjectPtrMatch(sessionProject, project)
}
