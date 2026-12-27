package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func BenchmarkObservationQueries(b *testing.B) {
	for _, size := range []int{1000, 10000} {
		b.Run(fmt.Sprintf("records_%d", size), func(b *testing.B) {
			ctx := context.Background()
			s, err := New(testStoreConfig(b, b.TempDir()))
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() {
				if err := s.Close(); err != nil { b.Error(err) }
			})
			fields := map[string]protocol.ExtensionField{
				"quantity": {Kind: protocol.FieldInteger, Indexed: true},
				"status": {Kind: protocol.FieldString, Indexed: true},
			}
			if err := s.InstallExtensionSchemas(ctx, []protocol.ExtensionSchema{
				{Namespace: "inventory", Version: 1, Fields: fields},
				{Namespace: "inventory", Version: 2, Fields: fields},
			}); err != nil { b.Fatal(err) }
			const project = "benchmark-project"
			const session = "benchmark-session"
			// Seed through the production persistence methods in one transaction;
			// setup and fixture writes are excluded from read measurements.
			if err := s.withTx(context.Background(), func(tx *sql.Tx) error {
				writer := *s
				writer.activeTx = tx
				writer.q = s.q.WithTx(tx)
				if err := writer.createSessionTx(context.Background(), tx, session, project, b.TempDir(), ProvenanceInput{}); err != nil {
					return err
				}
				for i := 0; i < size; i++ {
					status := "closed"
					if i%4 < 2 { status = "open" }
					_, err := writer.AddObservation(context.Background(), AddObservationParams{
						Strict: true, SessionID: session, Project: project, Type: "asset",
						Title: fmt.Sprintf("Item %d", i), Content: "benchmarktoken inventory record",
						Extensions: protocol.Extensions{"inventory": {Version: int64(i%2+1), Fields: map[string]json.RawMessage{
							"quantity": json.RawMessage(fmt.Sprint(i)), "status": json.RawMessage(fmt.Sprintf("%q", status)),
						}}},
					})
					if err != nil { return err }
				}
				return nil
			}); err != nil { b.Fatal(err) }
			filters := []protocol.ExtensionFilter{
				{Namespace: "inventory", Field: "quantity", Operator: protocol.FilterGreaterEqual, Value: json.RawMessage(fmt.Sprint(size/2))},
				{Namespace: "inventory", Field: "status", Value: json.RawMessage(`"open"`)},
			}
			input := protocol.ObservationListInput{ProjectID: project, Type: "asset", ExtensionFilters: filters, Limit: 20}
			first, err := s.ListObservationPage(ctx, input)
			if err != nil || first.TotalCount != int64(size/4) || len(first.Observations) != 20 || first.NextCursor == "" {
				b.Fatalf("unexpected fixture page: total=%d count=%d %v", first.TotalCount, len(first.Observations), err)
			}
			continuation := input
			continuation.Cursor = first.NextCursor
			for _, query := range []struct{name string; input protocol.ObservationListInput}{
				{"first_page", input}, {"next_page", continuation},
			} {
				b.Run(query.name, func(b *testing.B) {
					b.ReportAllocs()
					for i := 0; i < b.N; i++ {
						page, err := s.ListObservationPage(ctx, query.input)
						if err != nil || page.TotalCount != int64(size/4) || len(page.Observations) != 20 {
							b.Fatalf("invalid page: %+v %v", page, err)
						}
					}
				})
			}
			for _, query := range []struct{name, text string}{{"filter_search", ""}, {"fts_search", "benchmarktoken"}} {
				b.Run(query.name, func(b *testing.B) {
					b.ReportAllocs()
					for i := 0; i < b.N; i++ {
						matches, err := s.Search(context.Background(), query.text, SearchOptions{
							Project: project, Type: "asset", ExtensionFilters: filters, Limit: 20,
						})
						if err != nil || len(matches) != 20 {
							b.Fatalf("invalid search: count=%d %v", len(matches), err)
						}
					}
				})
			}
		})
	}
}
