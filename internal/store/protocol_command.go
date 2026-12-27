package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// ApplyCommand reserves the existing durable command identity before reading
// mutable domain state. The first statement is a SQLite write: competing
// commands cannot both make decisions against stale identity snapshots.
// The reservation and final response are never committed separately.
func (s *Store) ApplyCommand(ctx context.Context, identity protocol.DeliveryIdentity, payload json.RawMessage) (json.RawMessage, error) {
	meta := newDeliveryMetadata(protocol.DeliveryCommand, identity)
	var request protocol.Request
	decodeErr := json.Unmarshal(payload, &request)
	if _, ok := request.Operation.Spec(); ok {
		meta.operation = string(request.Operation)
	}
	return s.applyDelivery(ctx, meta, func(transactional *Store) (json.RawMessage, error) {
		if decodeErr != nil {
			return nil, invalidCommand(&protocol.Error{Code: protocol.CodeInvalidRequest, Message: "invalid protocol request"})
		}
		if err := request.Validate(); err != nil {
			return nil, invalidCommand(err)
		}
		spec, ok := request.Operation.Spec()
		if !ok || spec.Kind != protocol.KindCommand {
			return nil, invalidCommand(&protocol.Error{Code: protocol.CodeInvalidRequest, Message: "non-mutating operation on durable command channel"})
		}
		return transactional.applyCommand(ctx, request, payload)
	})
}

func invalidCommand(err error) error {
	return &protocol.DeliveryFault{Class: protocol.DeliveryPermanent, Reason: protocol.ReasonInvalidCommand, Cause: err}
}

func (s *Store) applyCommand(ctx context.Context, request protocol.Request, payload json.RawMessage) (json.RawMessage, error) {
	key := protocol.Version + ":" + request.RequestID
	hash := sha256.Sum256(payload)
	fingerprint := hex.EncodeToString(hash[:])
	var result json.RawMessage
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		claimed, err := q.ClaimProcessedMCPCommand(ctx, dbgen.ClaimProcessedMCPCommandParams{
			ID: key, Action: protocol.Version, RequestHash: fingerprint,
		})
		if err != nil {
			return err
		}
		if claimed == 0 {
			prior, err := q.GetProcessedMCPCommandResult(ctx, key)
			if err != nil {
				return err
			}
			if prior.Action != protocol.Version || prior.RequestHash != fingerprint {
				result, err = json.Marshal(protocol.Response{
					Version: protocol.Version, RequestID: request.RequestID,
					Error: &protocol.Error{
						Code: protocol.CodeConflict, Reason: protocol.ConflictRequestIDReuse,
						Message: "request_id already used with a different operation or payload",
					},
				})
				return err
			}
			if !json.Valid([]byte(prior.ResultJson)) {
				return fmt.Errorf("invalid committed command result")
			}
			result = json.RawMessage(prior.ResultJson)
			return nil
		}
		if claimed != 1 {
			return fmt.Errorf("unexpected command reservation count: %d", claimed)
		}

		// A savepoint separates the domain mutation from its durable outcome.
		// Domain failures undo every partial write, but the original typed
		// response is retained under the same request identity.
		if _, err := tx.ExecContext(ctx, "SAVEPOINT mnemo_command"); err != nil {
			return err
		}
		transactional := *s
		transactional.activeTx = tx
		transactional.q = q
		computed, err := transactional.ExecuteProtocolRequest(ctx, payload)
		var response protocol.Response
		if err != nil {
			var coded *protocol.Error
			if !errors.As(err, &coded) {
				return err
			}
			response = protocol.Response{Version: protocol.Version, RequestID: request.RequestID, Error: coded}
			computed, err = json.Marshal(response)
			if err != nil {
				return err
			}
		} else if err := json.Unmarshal(computed, &response); err != nil {
			return err
		}
		if response.Error != nil {
			if response.Error.Code == protocol.CodeInternal || response.Error.Code == protocol.CodeUnavailable ||
				errors.Is(response.Error, context.Canceled) || errors.Is(response.Error, context.DeadlineExceeded) {
				// Infrastructure failures have no definitive mutation outcome.
				// The outer delivery savepoint rolls back the reservation too.
				return response.Error
			}
			if _, err := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT mnemo_command"); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "RELEASE SAVEPOINT mnemo_command"); err != nil {
			return err
		}
		completed, err := q.CompleteProcessedMCPCommand(ctx, dbgen.CompleteProcessedMCPCommandParams{
			ResultJson: string(computed), ID: key,
		})
		if err != nil {
			return err
		}
		if completed != 1 {
			return fmt.Errorf("unexpected command completion count: %d", completed)
		}
		result = computed
		return nil
	})
	return result, err
}
