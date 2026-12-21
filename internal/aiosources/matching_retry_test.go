package aiosources

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestOperationStorageDetailRedactsRawMessage(t *testing.T) {
	for _, state := range []string{"40P01", "40001", "23514"} {
		t.Run(state, func(t *testing.T) {
			failure := &pgconn.PgError{Code: state, Message: "synthetic private record data"}
			detail := operationStorageDetail(failure)
			if !strings.Contains(detail, state) || strings.Contains(detail, failure.Message) {
				t.Fatalf("operation detail must contain only a safe SQLSTATE: %q", detail)
			}
		})
	}
}
