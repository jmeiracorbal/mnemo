package store

import (
	"context"
	"errors"
	"testing"
)

func TestTransactionOwnerRetainsCompletionAndSavepoints(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	sessionID := newTestSession(t, s, "transaction-owner", "project")

	owner, reader, err := s.source.beginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := any(reader).(Transaction); ok {
		t.Fatal("read capability exposes transaction completion")
	}
	if _, ok := any(reader).(WriteTransaction); ok {
		t.Fatal("read capability exposes writes")
	}
	if err := owner.rollback(); err != nil {
		t.Fatal(err)
	}

	add := func(writer *Store, title string) error {
		_, err := writer.AddObservation(ctx, AddObservationParams{
			SessionID: sessionID, Project: "project", Type: "note",
			Title: title, Content: title, Strict: true,
		})
		return err
	}
	rejected := errors.New("reject nested mutation")
	err = s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		writer := s.transactionStore(tx)
		if err := add(writer, "before savepoint"); err != nil {
			return err
		}
		failure, boundaryErr := tx.withSavepoint(ctx, deliverySavepoint, func() error {
			if err := add(writer, "outer delivery"); err != nil {
				return err
			}
			innerFailure, innerBoundary := tx.withSavepoint(ctx, commandSavepoint, func() error {
				if err := add(writer, "rejected command"); err != nil {
					return err
				}
				return rejected
			})
			if innerBoundary != nil {
				return innerBoundary
			}
			if !errors.Is(innerFailure, rejected) {
				t.Fatalf("unexpected nested outcome: %v", innerFailure)
			}
			return add(writer, "after rejected command")
		})
		if boundaryErr != nil {
			return boundaryErr
		}
		if failure != nil {
			return failure
		}
		return add(writer, "after savepoint")
	})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := s.SessionObservations(ctx, sessionID, 10)
	if err != nil || len(rows) != 4 {
		t.Fatalf("unexpected committed rows: %+v (%v)", rows, err)
	}
	for _, row := range rows {
		if row.Title == "rejected command" {
			t.Fatal("rejected savepoint write committed")
		}
	}
}
