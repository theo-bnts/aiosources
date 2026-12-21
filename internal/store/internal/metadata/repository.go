// Package metadata persists imported works and metadata recovery checkpoints.
package metadata

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/theo-bnts/aiosources/internal/store/internal/settings"
)

// Repositories separates import checkpoints and writes by media type. They
// share the store's pools but have no access to each other's operations.
type Repositories struct {
	Automation Automation
	Videos     Videos
	Books      Books
	Games      Games
	Music      Music
	Software   Software
}

type repository struct {
	pool    *pgxpool.Pool
	worker  *pgxpool.Pool
	runtime *settings.Runtime
}

type Automation struct{ repository }
type Videos struct{ repository }
type Books struct{ repository }
type Games struct{ repository }
type Music struct{ repository }
type Software struct{ repository }

func New(pool, worker *pgxpool.Pool, runtime *settings.Runtime) Repositories {
	db := repository{pool: pool, worker: worker, runtime: runtime}
	return Repositories{
		Automation: Automation{db},
		Videos:     Videos{db},
		Books:      Books{db},
		Games:      Games{db},
		Music:      Music{db},
		Software:   Software{db},
	}
}
