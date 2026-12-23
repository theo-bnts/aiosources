package store

import (
	"net/url"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/testutil"
)

func TestIdleConnectionsAreReleasedUnlessTheAddressSaysOtherwise(t *testing.T) {
	ctx, endpoint := testutil.NewDatabase(t)
	db, err := Open(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	config := db.collectionPool.Config()
	db.Close()
	if config.MaxConnLifetime != 30*time.Minute || config.MaxConnIdleTime != 5*time.Minute {
		t.Fatal("import sessions keep their memory after a peak", config.MaxConnLifetime, config.MaxConnIdleTime)
	}
	address, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	query := address.Query()
	query.Set("pool_max_conn_lifetime", "2h")
	query.Set("pool_max_conn_idle_time", "45m")
	address.RawQuery = query.Encode()
	db, err = Open(ctx, address.String())
	if err != nil {
		t.Fatal(err)
	}
	config = db.collectionPool.Config()
	db.Close()
	if config.MaxConnLifetime != 2*time.Hour || config.MaxConnIdleTime != 45*time.Minute {
		t.Fatal("the administrator's settings were replaced", config.MaxConnLifetime, config.MaxConnIdleTime)
	}
}
