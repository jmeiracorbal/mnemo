package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// deliveryMetadata contains no payload, filesystem path, or native session ID.
type deliveryMetadata struct {
	kind protocol.DeliveryKind
	id, fingerprint, operation, project, execution string
}

func diagnosticToken(value string) string {
	if len(value) > 0 && len(value) <= 256 {
		valid := true
		for _, c := range value {
			switch {
			case c >= 'a' && c <= 'z':
			case c >= 'A' && c <= 'Z':
			case c >= '0' && c <= '9':
			case c == '-', c == '_', c == '.':
			default:
				valid = false
			}
			if !valid {
				break
			}
		}
		if valid {
			return value
		}
	}
	if value == "" {
		return ""
	}
	return "sha256:" + protocol.NewDeliveryIdentity("", []byte(value)).Fingerprint
}

func newDeliveryMetadata(kind protocol.DeliveryKind, identity protocol.DeliveryIdentity) deliveryMetadata {
	return deliveryMetadata{kind: kind, id: diagnosticToken(identity.ID), fingerprint: identity.Fingerprint}
}

// RecordRejectedDelivery records an invalid outer envelope even when there is
// no valid project or logical request ID. The original delivery stays in the
// broker's history. A successful return authorizes its acknowledgment.
func (s *Store) RecordRejectedDelivery(ctx context.Context, kind protocol.DeliveryKind, identity protocol.DeliveryIdentity, reason protocol.DeliveryReason) (json.RawMessage, error) {
	return s.applyDelivery(ctx, newDeliveryMetadata(kind, identity), func(_ *Store) (json.RawMessage, error) {
		return nil, &protocol.DeliveryFault{Class: protocol.DeliveryPermanent, Reason: reason,
			Cause: &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "invalid durable envelope"}}
	})
}

func rejectedDeliveryResponse(kind protocol.DeliveryKind, code, reason string) json.RawMessage {
	if kind != protocol.DeliveryCommand {
		return nil
	}
	return protocolFailure(protocol.ErrorCode(code), "durable delivery rejected: "+reason)
}

// applyDelivery uses one write transaction for the diagnostic, domain effect,
// and outcome. A savepoint rolls back partial domain changes on failures. A
// permanent rejection is committed before returning nil to the subscriber;
// dependencies and infrastructure failures remain unacknowledged. If even
// the diagnostic cannot commit, the original message must be redelivered.
func (s *Store) applyDelivery(ctx context.Context, meta deliveryMetadata, apply func(*Store) (json.RawMessage, error)) (json.RawMessage, error) {
	if meta.id == "" || len(meta.fingerprint) != 64 {
		return nil, fmt.Errorf("invalid durable delivery identity")
	}
	var result json.RawMessage
	var retry error
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		claimed, err := q.ClaimDeliveryFailure(ctx, dbgen.ClaimDeliveryFailureParams{
			Kind: string(meta.kind), DeliveryID: meta.id, Fingerprint: meta.fingerprint,
			Operation: meta.operation, ProjectID: meta.project, ExecutionKey: meta.execution,
		})
		if err != nil {
			return err
		}
		if claimed == 0 {
			prior, err := q.GetDeliveryFailure(ctx, dbgen.GetDeliveryFailureParams{
				Kind: string(meta.kind), DeliveryID: meta.id, Fingerprint: meta.fingerprint,
			})
			if err != nil {
				return err
			}
			if prior.Classification != string(protocol.DeliveryPermanent) {
				return fmt.Errorf("unexpected durable rejection state")
			}
			result = rejectedDeliveryResponse(meta.kind, prior.ErrorCode, prior.Reason)
			return nil
		}
		if claimed != 1 {
			return fmt.Errorf("unexpected durable delivery reservation count: %d", claimed)
		}

		if _, err := tx.ExecContext(ctx, "SAVEPOINT mnemo_delivery"); err != nil {
			return err
		}
		transactional := *s
		transactional.activeTx = tx
		transactional.q = q
		computed, failure := apply(&transactional)
		if failure != nil {
			if _, err := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT mnemo_delivery"); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "RELEASE SAVEPOINT mnemo_delivery"); err != nil {
			return err
		}

		if failure == nil {
			deleted, err := q.DeleteDeliveryFailure(ctx, dbgen.DeleteDeliveryFailureParams{
				Kind: string(meta.kind), DeliveryID: meta.id, Fingerprint: meta.fingerprint,
			})
			if err != nil {
				return err
			}
			if deleted != 1 {
				return fmt.Errorf("unexpected durable delivery cleanup count: %d", deleted)
			}
			result = computed
			return nil
		}

		var fault *protocol.DeliveryFault
		if !errors.As(failure, &fault) {
			// An unclassified failure has no proven permanent disposition.
			// Keep it pending; never turn unknown errors into data loss.
			fault = &protocol.DeliveryFault{Class: protocol.DeliveryTransient, Reason: protocol.ReasonProcessingFailed, Cause: failure}
		}
		code := protocol.CodeInternal
		var coded *protocol.Error
		if errors.As(fault, &coded) {
			code = coded.Code
		}
		completed, err := q.CompleteDeliveryFailure(ctx, dbgen.CompleteDeliveryFailureParams{
			Classification: string(fault.Class), Reason: string(fault.Reason), ErrorCode: string(code),
			Kind: string(meta.kind), DeliveryID: meta.id, Fingerprint: meta.fingerprint,
		})
		if err != nil {
			return err
		}
		if completed != 1 {
			return fmt.Errorf("unexpected durable delivery outcome count: %d", completed)
		}
		if fault.Class == protocol.DeliveryPermanent {
			result = rejectedDeliveryResponse(meta.kind, string(code), string(fault.Reason))
		} else {
			retry = fault
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, retry
}
