package metadata

// Books, games, software and music keep the same retry clock. An attempt counts
// as soon as it starts, so a process killed during an update still waits before
// the next.
const (
	catalogAttemptSQL = `sync_failures=LEAST(sync_failures+1,30),retry_at=now()+interval '1 minute'`
	catalogSettledSQL = `sync_failures=0,retry_at=NULL,error=''`
	catalogFailureSQL = `error=$1,retry_at=$2,provider_retry_at=CASE WHEN $3 THEN GREATEST(provider_retry_at,$2) ELSE provider_retry_at END`
)
