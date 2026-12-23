package integration

import (
	"testing"

	"github.com/theo-bnts/aiosources/internal/testutil"
)

func TestMain(m *testing.M) {
	defer testutil.DropTemplate()
	m.Run()
}
