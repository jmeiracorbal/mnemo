package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
)

// Transaction is the common lifecycle contract. Only the transaction manager
// receives it; domain capabilities do not embed it.
type Transaction interface {
	commit() error
	rollback() error
}

// ReadTransaction exposes only generated read operations.
type ReadTransaction interface {
	queries() *readQuerySet
}

// WriteTransaction extends the common read contract with mutation capability.
type WriteTransaction interface {
	ReadTransaction
	writeQueries() *dbgen.Queries
	withSavepoint(context.Context, savepointScope, func() error) (domainErr, boundaryErr error)
}

type readQueries interface {
	CountDeliveryFailuresByClass(ctx context.Context) ([]dbgen.CountDeliveryFailuresByClassRow, error)
	CountLiveObservations(ctx context.Context) (int64, error)
	CountObservationProjectRows(ctx context.Context, projectName string) (int64, error)
	CountObservationsForSessionProject(ctx context.Context, sessionID string) (int64, error)
	CountProjectRows(ctx context.Context, id string) (int64, error)
	CountPromptProjectRows(ctx context.Context, projectName string) (int64, error)
	CountPrompts(ctx context.Context) (int64, error)
	CountSessionObservations(ctx context.Context, sessionID string) (int64, error)
	CountSessionProjectRows(ctx context.Context, projectName string) (int64, error)
	CountSessions(ctx context.Context) (int64, error)
	ExecutionProjectInactive(ctx context.Context, id string) (bool, error)
	ExecutionRetired(ctx context.Context, arg dbgen.ExecutionRetiredParams) (bool, error)
	ExportObservations(ctx context.Context) ([]dbgen.ExportObservationsRow, error)
	ExportPrompts(ctx context.Context) ([]dbgen.ExportPromptsRow, error)
	ExportSessions(ctx context.Context) ([]dbgen.ExportSessionsRow, error)
	FindUniqueExtensionField(ctx context.Context, arg dbgen.FindUniqueExtensionFieldParams) (int64, error)
	GetExtensionSchema(ctx context.Context, arg dbgen.GetExtensionSchemaParams) (string, error)
	GetLiveObservation(ctx context.Context, id int64) (dbgen.GetLiveObservationRow, error)
	GetLiveObservationBySyncID(ctx context.Context, syncID sql.NullString) (dbgen.GetLiveObservationBySyncIDRow, error)
	GetObservationBySyncIDIncludingDeleted(ctx context.Context, syncID sql.NullString) (dbgen.GetObservationBySyncIDIncludingDeletedRow, error)
	GetProjectByID(ctx context.Context, id string) (dbgen.Project, error)
	GetProjectOwner(ctx context.Context, sourceID string) (string, error)
	GetProjectPruneNamespace(ctx context.Context, namespaceID string) (dbgen.Project, error)
	GetMatchingProvenanceIDs(ctx context.Context, arg dbgen.GetMatchingProvenanceIDsParams) (string, error)
	GetProvenanceContext(ctx context.Context, id int64) (dbgen.GetProvenanceContextRow, error)
	GetSession(ctx context.Context, id string) (dbgen.GetSessionRow, error)
	GetSessionPayload(ctx context.Context, id string) (dbgen.GetSessionPayloadRow, error)
	ListDeliveryFailures(ctx context.Context, detailLimit int64) ([]dbgen.DurableDeliveryFailure, error)
	ListExtensionSchemas(ctx context.Context) ([]dbgen.ExtensionSchema, error)
	ListIntegrationSessions(ctx context.Context, arg dbgen.ListIntegrationSessionsParams) ([]string, error)
	ListInvalidExecutionBindings(ctx context.Context) ([]dbgen.ListInvalidExecutionBindingsRow, error)
	ListMemoryReviewCandidates(ctx context.Context, arg dbgen.ListMemoryReviewCandidatesParams) ([]dbgen.ListMemoryReviewCandidatesRow, error)
	ListObservationExtensionFields(ctx context.Context, observationID int64) ([]dbgen.ObservationExtensionField, error)
	ListObservationIDsByTopic(ctx context.Context, arg dbgen.ListObservationIDsByTopicParams) ([]int64, error)
	ListObservationPage(ctx context.Context, arg dbgen.ListObservationPageParams) (string, error)
	ListObservationProjects(ctx context.Context) ([]string, error)
	ListObservationTags(ctx context.Context, observationID int64) ([]string, error)
	ListOpenMCPInstanceSessions(ctx context.Context) ([]dbgen.ListOpenMCPInstanceSessionsRow, error)
	ListOrphanObservationIDs(ctx context.Context, sessionID string) ([]int64, error)
	ListOrphanPromptIDs(ctx context.Context, sessionID string) ([]int64, error)
	ListProjectPruneExecutions(ctx context.Context, namespaceID string) ([]dbgen.ExecutionSession, error)
	ListProjectPruneExtensions(ctx context.Context, namespaceID string) ([]dbgen.ObservationExtensionField, error)
	ListProjectPruneNamespaces(ctx context.Context, ownerID string) ([]string, error)
	ListProjectPruneObservationTags(ctx context.Context, namespaceID string) ([]dbgen.ObservationTag, error)
	ListProjectPruneObservations(ctx context.Context, namespaceID string) ([]dbgen.Observation, error)
	ListProjectPrunePrompts(ctx context.Context, namespaceID string) ([]dbgen.UserPrompt, error)
	ListProjectPruneRetiredExecutions(ctx context.Context, namespaceID string) ([]dbgen.RetiredExecution, error)
	ListProjectPruneReviews(ctx context.Context, namespaceID string) ([]dbgen.ObservationReview, error)
	ListProjectPruneSessionTags(ctx context.Context, namespaceID string) ([]dbgen.SessionTag, error)
	ListProjectPruneSessions(ctx context.Context, namespaceID string) ([]dbgen.Session, error)
	ListProjectSummaries(ctx context.Context) ([]dbgen.ListProjectSummariesRow, error)
	ListProjects(ctx context.Context) ([]dbgen.Project, error)
	ListRecentObservations(ctx context.Context, arg dbgen.ListRecentObservationsParams) ([]dbgen.ListRecentObservationsRow, error)
	ListRecentPrompts(ctx context.Context, arg dbgen.ListRecentPromptsParams) ([]dbgen.ListRecentPromptsRow, error)
	ListRelatedObservationTags(ctx context.Context, arg dbgen.ListRelatedObservationTagsParams) ([]dbgen.ListRelatedObservationTagsRow, error)
	ListRelatedSessionTags(ctx context.Context, arg dbgen.ListRelatedSessionTagsParams) ([]dbgen.ListRelatedSessionTagsRow, error)
	ListSessionTags(ctx context.Context, sessionID string) ([]string, error)
	ListSessions(ctx context.Context, arg dbgen.ListSessionsParams) ([]dbgen.ListSessionsRow, error)
	ListTagAggregates(ctx context.Context, project interface{}) ([]dbgen.ListTagAggregatesRow, error)
	ListTagsForObservationIDs(ctx context.Context, observationIds []int64) ([]dbgen.ListTagsForObservationIDsRow, error)
	ListTimelineAfter(ctx context.Context, arg dbgen.ListTimelineAfterParams) ([]dbgen.ListTimelineAfterRow, error)
	ListTimelineBefore(ctx context.Context, arg dbgen.ListTimelineBeforeParams) ([]dbgen.ListTimelineBeforeRow, error)
	ProjectPruned(ctx context.Context, projectID string) (bool, error)
	SearchObservationsByFilter(ctx context.Context, arg dbgen.SearchObservationsByFilterParams) ([]dbgen.SearchObservationsByFilterRow, error)
	SearchObservationsFTS(ctx context.Context, arg dbgen.SearchObservationsFTSParams) ([]dbgen.SearchObservationsFTSRow, error)
	SearchPromptsFTS(ctx context.Context, arg dbgen.SearchPromptsFTSParams) ([]dbgen.SearchPromptsFTSRow, error)
}

// The dynamic query capability is restricted too, not just its static type.
type readQuerySet struct {
	readQueries
}

type transactionLifecycle struct {
	tx *sql.Tx
	finish func(*sql.Tx) error
}

func (t transactionLifecycle) commit() error { return t.finish(t.tx) }
func (t transactionLifecycle) rollback() error { return t.tx.Rollback() }

// Rollback closes any unfinished transaction. ErrTxDone is the expected
// result after commit or context-driven rollback; other cleanup failures
// must remain visible alongside the original error.
func rollbackTransaction(transaction Transaction, outcome *error) {
	if err := transaction.rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		*outcome = errors.Join(*outcome, fmt.Errorf("rollback transaction: %w", err))
	}
}

type readTransaction struct {
	q *readQuerySet
}

func (t *readTransaction) queries() *readQuerySet { return t.q }

type writeTransaction struct {
	readTransaction
	q *dbgen.Queries
	tx *sql.Tx
}

func (t *writeTransaction) writeQueries() *dbgen.Queries { return t.q }
// Savepoint scopes are fixed by the durable transaction boundary. No
// arbitrary SQL or enclosing transaction completion is exposed to callers.
type savepointScope uint8

const (
	deliverySavepoint savepointScope = iota + 1
	commandSavepoint
)

// withSavepoint separates the domain outcome from failures of transaction
// control. A failed rollback or release must never authorize a durable
// rejection or success; the enclosing transaction must abort instead.
func (t *writeTransaction) withSavepoint(ctx context.Context, scope savepointScope, apply func() error) (domainErr, boundaryErr error) {
	var begin, undo, release string
	switch scope {
	case deliverySavepoint:
		begin = "SAVEPOINT mnemo_delivery"
		undo = "ROLLBACK TO SAVEPOINT mnemo_delivery"
		release = "RELEASE SAVEPOINT mnemo_delivery"
	case commandSavepoint:
		begin = "SAVEPOINT mnemo_command"
		undo = "ROLLBACK TO SAVEPOINT mnemo_command"
		release = "RELEASE SAVEPOINT mnemo_command"
	default:
		return nil, errors.New("mnemo: invalid savepoint scope")
	}
	if _, err := t.tx.ExecContext(ctx, begin); err != nil {
		return nil, err
	}
	domainErr = apply()
	if domainErr != nil {
		if _, err := t.tx.ExecContext(ctx, undo); err != nil {
			return domainErr, fmt.Errorf("rollback savepoint: %w", err)
		}
	}
	if _, err := t.tx.ExecContext(ctx, release); err != nil {
		return domainErr, fmt.Errorf("release savepoint: %w", err)
	}
	return domainErr, nil
}

type readTransactionSource interface {
	beginRead(context.Context) (Transaction, ReadTransaction, error)
	ping(context.Context) error
}

type sqliteReadSource struct { db *sql.DB }

func (s sqliteReadSource) beginRead(ctx context.Context) (Transaction, ReadTransaction, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, nil, err
	}
	owner := transactionLifecycle{tx, (*sql.Tx).Commit}
	return owner, &readTransaction{q: &readQuerySet{dbgen.New(tx)}}, nil
}

func (s sqliteReadSource) ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

func newWriteTransaction(tx *sql.Tx, finish func(*sql.Tx) error) (Transaction, WriteTransaction) {
	q := dbgen.New(tx)
	owner := transactionLifecycle{tx, finish}
	return owner, &writeTransaction{
		readTransaction: readTransaction{q: &readQuerySet{q}},
		q: q,
		tx: tx,
	}
}

var _ Transaction = transactionLifecycle{}
var _ ReadTransaction = (*readTransaction)(nil)
var _ WriteTransaction = (*writeTransaction)(nil)
var _ readQueries = (*dbgen.Queries)(nil)

func (s *Store) transactionStore(tx WriteTransaction) *Store {
	writer := *s
	writer.activeTx = tx
	writer.q = tx.writeQueries()
	writer.snapshot = tx.queries()
	writer.readStore.q = writer.snapshot
	return &writer
}

// withReadTransaction owns standalone read transactions and reuses an existing
// snapshot when called within an enclosing transaction. The domain callback
// receives only the read implementation, never Store's write methods.
func withReadTransaction[T any](ctx context.Context, s *readStore, read func(*readStore) (T, error)) (value T, outcome error) {
	var zero T
	if ctx == nil {
		return zero, errors.New("mnemo: query context is required")
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if s.snapshot != nil {
		return read(s)
	}
	owner, transaction, err := s.source.beginRead(ctx)
	if err != nil {
		return zero, err
	}
	defer rollbackTransaction(owner, &outcome)
	reader := *s
	reader.snapshot = transaction.queries()
	reader.q = reader.snapshot
	result, err := read(&reader)
	if err != nil {
		return zero, err
	}
	if err := owner.commit(); err != nil {
		return zero, err
	}
	return result, nil
}
