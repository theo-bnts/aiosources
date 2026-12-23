package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestTrustedSessionCapacityIsAtomicPerAccountAndSupportsReplacement(t *testing.T) {
	ctx, dsn, db := activityDatabase(t)
	peer, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	user, err := db.SaveTrustedUser(ctx, model.TrustedUser{Email: "reader@example.invalid", Enabled: true}, "opaque-hash")
	if err != nil {
		t.Fatal(err)
	}
	other, err := db.SaveTrustedUser(ctx, model.TrustedUser{Email: "other@example.invalid", Enabled: true}, "opaque-hash")
	if err != nil {
		t.Fatal(err)
	}
	policy, _ := db.Runtime.RuntimeSection(ctx, "trusted_security")
	policy.Values["session_limit"] = 3
	if err = db.Runtime.UpdateRuntimeSection(ctx, "trusted_security", policy); err != nil {
		t.Fatal(err)
	}
	grant := model.TrustedGrant{UserID: user.ID, Generation: user.Generation}
	var wg sync.WaitGroup
	for n := range 16 {
		wg.Go(func() {
			store := db
			if n%2 == 1 {
				store = peer
			}
			hash := sha256.Sum256([]byte{byte(n)})
			if _, _, err := store.CreateTrustedSession(ctx, grant, hash[:], time.Hour); err != nil {
				t.Error("session limit refused a sign-in", err)
			}
		})
	}
	wg.Wait()
	active := func(userID string) (hashes [][]byte) {
		t.Helper()
		if err := db.pool.QueryRow(ctx, `SELECT array_agg(token_hash ORDER BY created_at,id) FROM aiosources.trusted_sessions WHERE user_id=$1`, userID).Scan(&hashes); err != nil {
			t.Fatal(err)
		}
		return hashes
	}
	before := active(user.ID)
	if len(before) != 3 {
		t.Fatal("concurrent sessions exceeded or undershot cap", len(before))
	}
	replacement := sha256.Sum256([]byte("replacement"))
	if _, _, err = db.CreateTrustedSession(ctx, grant, replacement[:], time.Hour, SessionReplacements{Trusted: before[2]}); err != nil {
		t.Fatal(err)
	}
	if after := active(user.ID); len(after) != 3 || !bytes.Equal(after[0], before[0]) || !bytes.Equal(after[1], before[1]) || !bytes.Equal(after[2], replacement[:]) {
		t.Fatal("replacing this browser's session closed another one")
	}
	otherHash := sha256.Sum256([]byte("other account"))
	if _, _, err = db.CreateTrustedSession(ctx, model.TrustedGrant{UserID: other.ID, Generation: other.Generation}, otherHash[:], time.Hour); err != nil {
		t.Fatal(err)
	}
	next := sha256.Sum256([]byte("extra"))
	if _, _, err = db.CreateTrustedSession(ctx, grant, next[:], time.Hour); err != nil {
		t.Fatal(err)
	}
	if after := active(user.ID); len(after) != 3 || !bytes.Equal(after[0], before[1]) || !bytes.Equal(after[2], next[:]) {
		t.Fatal("the session opened first was not the one closed")
	}
	if len(active(other.ID)) != 1 {
		t.Fatal("one account closed another account's session")
	}
	policy, _ = db.Runtime.RuntimeSection(ctx, "trusted_security")
	policy.Values["session_limit"] = 1
	if err = db.Runtime.UpdateRuntimeSection(ctx, "trusted_security", policy); err != nil {
		t.Fatal(err)
	}
	if len(active(user.ID)) != 3 {
		t.Fatal("lowering the limit closed sessions by itself")
	}
	last := sha256.Sum256([]byte("last"))
	if _, _, err = db.CreateTrustedSession(ctx, grant, last[:], time.Hour); err != nil {
		t.Fatal(err)
	}
	if after := active(user.ID); len(after) != 1 || !bytes.Equal(after[0], last[:]) {
		t.Fatal("the next sign-in did not apply the lower limit", len(after))
	}
}

func TestSignInAdmissionPoliciesAreIndependentBetweenRoles(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	admin, _ := db.Runtime.RuntimeSection(ctx, "security")
	admin.Values["login_per_minute"], admin.Values["login_global_per_minute"] = 1, 1
	trusted, _ := db.Runtime.RuntimeSection(ctx, "trusted_security")
	trusted.Values["login_per_minute"], trusted.Values["login_account_per_minute"], trusted.Values["login_global_per_minute"] = 2, 1, 2
	if err := db.Runtime.UpdateRuntimeSection(ctx, "security", admin); err != nil {
		t.Fatal(err)
	}
	if err := db.Runtime.UpdateRuntimeSection(ctx, "trusted_security", trusted); err != nil {
		t.Fatal(err)
	}
	for n := range 2 {
		allowed, err := db.AllowSecurityAttempt(ctx, "synthetic-address")
		if err != nil || allowed != (n == 0) {
			t.Fatal("administrator admission", n, allowed, err)
		}
	}
	for n := range 3 {
		allowed, err := db.AllowTrustedSecurityAttempt(ctx, "synthetic-address", fmt.Sprintf("account-%d", n))
		if err != nil || allowed != (n < 2) {
			t.Fatal("trusted admission charged to administrator policy", n, allowed, err)
		}
	}
	trusted, _ = db.Runtime.RuntimeSection(ctx, "trusted_security")
	trusted.Values["login_global_per_minute"] = 100
	if err := db.Runtime.UpdateRuntimeSection(ctx, "trusted_security", trusted); err != nil {
		t.Fatal(err)
	}
	for n, want := range []bool{true, false} {
		allowed, err := db.AllowTrustedSecurityAttempt(ctx, "another-address", "synthetic-account")
		if err != nil || allowed != want {
			t.Fatal("per-account limit not applied", n, allowed, err)
		}
	}
	trusted.Values["login_account_per_minute"] = 101
	if trusted.Valid("trusted_security") {
		t.Fatal("account limit exceeds global capacity")
	}
}

func TestTrustedSessionExpiryCleanupIsGlobalBoundedAndSkipsLockedRows(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	user, err := db.SaveTrustedUser(ctx, model.TrustedUser{Email: "active@example.invalid", Enabled: true}, "opaque-hash")
	if err != nil {
		t.Fatal(err)
	}
	other, err := db.SaveTrustedUser(ctx, model.TrustedUser{Email: "inactive@example.invalid", Enabled: true}, "opaque-hash")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.pool.Exec(ctx, `INSERT INTO aiosources.trusted_sessions(id,token_hash,user_id,generation,expires_at)
 SELECT 'expired-'||n,decode(lpad(to_hex(n),64,'0'),'hex'),$1,1,now()-interval '1 day' FROM generate_series(1,1200) n`, other.ID); err != nil {
		t.Fatal(err)
	}
	locked, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer locked.Rollback(ctx)
	if _, err = locked.Exec(ctx, `SELECT id FROM aiosources.trusted_sessions WHERE id='expired-1' FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	grant := model.TrustedGrant{UserID: user.ID, Generation: user.Generation}
	token := sha256.Sum256([]byte("bounded-expiry-first"))
	deadline, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if _, _, err = db.CreateTrustedSession(deadline, grant, token[:], time.Hour); err != nil {
		t.Fatal("an unrelated locked session blocked sign-in", err)
	}
	var remaining int
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.trusted_sessions WHERE user_id=$1`, other.ID).Scan(&remaining); err != nil || remaining != 200 {
		t.Fatal("expiry cleanup was not bounded", remaining, err)
	}
	if err = locked.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	second := sha256.Sum256([]byte("bounded-expiry-second"))
	if _, _, err = db.CreateTrustedSession(ctx, grant, second[:], time.Hour); err != nil {
		t.Fatal(err)
	}
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.trusted_sessions WHERE user_id=$1`, other.ID).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatal("inactive account retained expired sessions", remaining, err)
	}
	if _, _, _, err = db.TrustedSession(ctx, token[:]); err != nil {
		t.Fatal("cleanup revoked an active session", err)
	}
}
