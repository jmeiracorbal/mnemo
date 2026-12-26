package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// Read both the complete counters and the bounded details in one snapshot.
// This is a query only; no retry or acknowledgment is triggered.
func (s *Store) checkDeliveryFailures(ctx context.Context) (protocol.DeliveryFailuresCheckOutput, error) {
	var output protocol.DeliveryFailuresCheckOutput
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return output, err
	}
	defer tx.Rollback()
	q := s.q.WithTx(tx)
	counts, err := q.CountDeliveryFailuresByClass(ctx)
	if err != nil {
		return output, err
	}
	for _, count := range counts {
		switch protocol.DeliveryClass(count.Classification) {
		case protocol.DeliveryPermanent:
			output.Permanent = count.Count
		case protocol.DeliveryDependency:
			output.Dependency = count.Count
		case protocol.DeliveryTransient:
			output.Transient = count.Count
		default:
			return output, fmt.Errorf("unknown durable delivery classification")
		}
	}
	rows, err := q.ListDeliveryFailures(ctx, protocol.DeliveryFailureDetailLimit)
	if err != nil {
		return output, err
	}
	output.Details = make([]protocol.DeliveryFailure, 0, len(rows))
	for _, row := range rows {
		output.Details = append(output.Details, protocol.DeliveryFailure{
			Kind: protocol.DeliveryKind(row.Kind), DeliveryID: row.DeliveryID,
			Fingerprint: row.Fingerprint, Operation: row.Operation,
			ProjectID: row.ProjectID, ExecutionKey: row.ExecutionKey,
			Classification: protocol.DeliveryClass(row.Classification),
			Reason: protocol.DeliveryReason(row.Reason), ErrorCode: protocol.ErrorCode(row.ErrorCode),
			Attempts: row.Attempts, FirstSeenAt: row.FirstSeenAt, LastSeenAt: row.LastSeenAt,
		})
	}
	output.Truncated = int64(len(rows)) < output.Permanent + output.Dependency + output.Transient
	return output, nil
}
