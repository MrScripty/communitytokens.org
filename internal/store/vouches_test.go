package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestVouchesLifecycleAndDisabledVoucherExclusion(t *testing.T) {
	ctx := t.Context()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "ct.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	now := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
	for _, name := range []string{"alice", "bob", "carol"} {
		if err := st.InsertBox(ctx, Box{Name: name, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.InsertKey(ctx, Key{ID: "key_bob", Label: "abc123", Hash: "h1", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertKey(ctx, Key{ID: "key_dup1", Label: "dup999", Hash: "h2", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertKey(ctx, Key{ID: "key_dup2", Label: "dup999", Hash: "h3", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}

	// ResolveKeyRef finds by id and by unique label, and returns ErrAmbiguousKey on label collision.
	if k, err := st.ResolveKeyRef(ctx, "abc123"); err != nil || k.ID != "key_bob" {
		t.Fatalf("ResolveKeyRef by label: %+v %v", k, err)
	}
	if _, err := st.ResolveKeyRef(ctx, "dup999"); !errors.Is(err, ErrAmbiguousKey) {
		t.Fatalf("ResolveKeyRef ambiguous: got %v, want ErrAmbiguousKey", err)
	}

	// Add peer vouches for a box and a consumer key.
	if err := st.AddVouch(ctx, VouchSubjectBox, "carol", "alice", now); err != nil {
		t.Fatal(err)
	}
	if err := st.AddVouch(ctx, VouchSubjectBox, "carol", "bob", now); err != nil {
		t.Fatal(err)
	}
	if err := st.AddVouch(ctx, VouchSubjectBox, "carol", VoucherSteward, now); err != nil {
		t.Fatal(err)
	}
	if err := st.AddVouch(ctx, VouchSubjectKey, "key_bob", "alice", now); err != nil {
		t.Fatal(err)
	}

	vs, err := st.ActiveVouchers(ctx, VouchSubjectBox, "carol")
	if err != nil || !slices.Equal(vs, []string{"alice", "bob", VoucherSteward}) {
		t.Fatalf("ActiveVouchers: %v %v", vs, err)
	}
	all, err := st.BoxVouchCountsAll(ctx)
	if err != nil || all["carol"] != 3 {
		t.Fatalf("BoxVouchCountsAll: %v %v", all, err)
	}

	// Disabling bob invalidates bob's vouch automatically without deleting the audit row.
	if err := st.DisableBox(ctx, "bob"); err != nil {
		t.Fatal(err)
	}
	n, err := st.CountActiveVouches(ctx, VouchSubjectBox, "carol")
	if err != nil || n != 2 {
		t.Fatalf("after disabling bob: count=%d err=%v, want 2", n, err)
	}

	// Revoke alice's vouch on the consumer key; revoking again returns ErrNoRows.
	if err := st.RevokeVouch(ctx, VouchSubjectKey, "key_bob", "alice", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeVouch(ctx, VouchSubjectKey, "key_bob", "alice", now.Add(2*time.Minute)); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("second revoke: got %v, want ErrNoRows", err)
	}
	kn, err := st.CountActiveVouches(ctx, VouchSubjectKey, "key_bob")
	if err != nil || kn != 0 {
		t.Fatalf("revoked key vouch count=%d err=%v, want 0", kn, err)
	}

	// Re-vouching restores the vouch cleanly.
	if err := st.AddVouch(ctx, VouchSubjectKey, "key_bob", "alice", now.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if kn, err = st.CountActiveVouches(ctx, VouchSubjectKey, "key_bob"); err != nil || kn != 1 {
		t.Fatalf("restored key vouch count=%d err=%v, want 1", kn, err)
	}

	// ReleaseBox atomically revokes vouches for and by the released box.
	if err := st.ReleaseBox(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	if kn, err = st.CountActiveVouches(ctx, VouchSubjectKey, "key_bob"); err != nil || kn != 0 {
		t.Fatalf("after ReleaseBox: count=%d err=%v, want 0", kn, err)
	}
	if cn, err := st.CountActiveVouches(ctx, VouchSubjectBox, "carol"); err != nil || cn != 1 {
		t.Fatalf("carol after releasing alice (bob disabled, steward remains): count=%d err=%v, want 1", cn, err)
	}
}

// TestVouchesFromDisabledOwnerKey: a vouch counts only while its voucher box is enabled and the
// box's owner key, when it has one, is enabled too. Re-enabling the key restores its vouches.
func TestVouchesFromDisabledOwnerKey(t *testing.T) {
	ctx := t.Context()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "ct.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	now := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
	for _, b := range []Box{
		{Name: "alice", OwnerKeyID: "key_alice", CreatedAt: now},
		{Name: "bob", CreatedAt: now}, // no owner key
		{Name: "carol", CreatedAt: now},
	} {
		if err := st.InsertBox(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range []Key{
		{ID: "key_alice", Label: "ali123", Hash: "h1", OwnerBox: "alice", CreatedAt: now},
		{ID: "key_friend", Label: "fr1234", Hash: "h2", CreatedAt: now},
	} {
		if err := st.InsertKey(ctx, k); err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range []struct{ typ, id, by string }{
		{VouchSubjectKey, "key_friend", "alice"},
		{VouchSubjectBox, "carol", "alice"},
		{VouchSubjectBox, "carol", "bob"},
	} {
		if err := st.AddVouch(ctx, v.typ, v.id, v.by, now); err != nil {
			t.Fatal(err)
		}
	}

	check := func(when string, keyN int, carolVouchers []string) {
		t.Helper()
		if n, err := st.CountActiveVouches(ctx, VouchSubjectKey, "key_friend"); err != nil || n != keyN {
			t.Errorf("%s: key_friend count %d %v, want %d", when, n, err, keyN)
		}
		// VoucherCounts applies the same rule to a voucher on its own: alice counts while her owner
		// key is enabled; bob, with no owner key, and the steward always count; a missing box never does.
		for voucher, want := range map[string]bool{"alice": keyN == 1, "bob": true, VoucherSteward: true, "nobody": false} {
			if ok, err := st.VoucherCounts(ctx, voucher); err != nil || ok != want {
				t.Errorf("%s: VoucherCounts(%s) %v %v, want %v", when, voucher, ok, err, want)
			}
		}
		if vs, err := st.ActiveVouchers(ctx, VouchSubjectBox, "carol"); err != nil || !slices.Equal(vs, carolVouchers) {
			t.Errorf("%s: carol vouchers %v %v, want %v", when, vs, err, carolVouchers)
		}
		if n, err := st.CountActiveVouches(ctx, VouchSubjectBox, "carol"); err != nil || n != len(carolVouchers) {
			t.Errorf("%s: carol count %d %v, want %d", when, n, err, len(carolVouchers))
		}
		if all, err := st.BoxVouchCountsAll(ctx); err != nil || all["carol"] != len(carolVouchers) {
			t.Errorf("%s: BoxVouchCountsAll %v %v, want carol %d", when, all, err, len(carolVouchers))
		}
	}
	check("before", 1, []string{"alice", "bob"})

	if _, err := st.DisableKey(ctx, "key_alice"); err != nil {
		t.Fatal(err)
	}
	check("owner key disabled", 0, []string{"bob"})

	if _, err := st.db.ExecContext(ctx, `UPDATE keys SET disabled=0 WHERE id=?`, "key_alice"); err != nil {
		t.Fatal(err)
	}
	check("owner key enabled again", 1, []string{"alice", "bob"})
}

// TestKeyVouchesGiven: a voucher's count holds its key vouches that are not revoked, and leaves out
// box vouches, node vouches, revoked vouches and other vouchers' vouches.
func TestKeyVouchesGiven(t *testing.T) {
	ctx := t.Context()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "ct.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	now := time.Date(2026, 12, 15, 18, 0, 0, 0, time.UTC)
	count := func(voucher string) int {
		t.Helper()
		n, err := st.KeyVouchesGiven(ctx, voucher)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count("alice"); n != 0 {
		t.Fatalf("no vouches: count %d, want 0", n)
	}
	for _, v := range []struct{ typ, id, by string }{
		{VouchSubjectKey, "key_a", "alice"},
		{VouchSubjectKey, "key_b", "alice"},
		{VouchSubjectKey, "key_a", "bob"},
		{VouchSubjectBox, "carol", "alice"},
		{VouchSubjectNode, "n1", "alice"},
	} {
		if err := st.AddVouch(ctx, v.typ, v.id, v.by, now); err != nil {
			t.Fatal(err)
		}
	}
	if n := count("alice"); n != 2 {
		t.Fatalf("two key vouches among others: count %d, want 2", n)
	}
	if err := st.RevokeVouch(ctx, VouchSubjectKey, "key_b", "alice", now); err != nil {
		t.Fatal(err)
	}
	if n := count("alice"); n != 1 {
		t.Fatalf("after a revoke: count %d, want 1", n)
	}
	if err := st.AddVouch(ctx, VouchSubjectKey, "key_b", "alice", now); err != nil {
		t.Fatal(err)
	}
	if n := count("alice"); n != 2 {
		t.Fatalf("after vouching again: count %d, want 2", n)
	}
}

// TestAddKeyVouchCapped: 25 concurrent key vouches from one box leave exactly 20 that stand, the
// refused ones answer ErrVouchCap, a vouch already given passes at the cap, a revoke frees one, a
// box vouch is outside the count, and a different voucher has a cap of its own.
const day = 24 * time.Hour

func TestAddKeyVouchCapped(t *testing.T) {
	ctx := t.Context()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "ct.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	now := time.Date(2026, 12, 15, 18, 0, 0, 0, time.UTC)
	const limit = 20
	var wg sync.WaitGroup
	errs := make([]error, 25)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = st.AddKeyVouchCapped(ctx, fmt.Sprintf("key_%d", i), "alice", now, limit, day)
		}()
	}
	wg.Wait()
	refused := 0
	for _, err := range errs {
		switch {
		case errors.Is(err, ErrVouchCap):
			refused++
		case err != nil:
			t.Fatal(err)
		}
	}
	if n, err := st.KeyVouchesGiven(ctx, "alice"); err != nil || n != limit || refused != 5 {
		t.Fatalf("after 25 concurrent vouches: %d stand (%v), %d refused; want %d and 5", n, err, refused, limit)
	}
	var given string
	for i := range 25 {
		if errs[i] == nil {
			given = fmt.Sprintf("key_%d", i)
			break
		}
	}
	if err := st.AddKeyVouchCapped(ctx, given, "alice", now, limit, day); err != nil {
		t.Fatalf("vouching again for a vouched key at the cap: %v", err)
	}
	if err := st.AddVouch(ctx, VouchSubjectBox, "bob", "alice", now); err != nil {
		t.Fatal(err)
	}
	if err := st.AddKeyVouchCapped(ctx, "key_new", "alice", now, limit, day); !errors.Is(err, ErrVouchCap) {
		t.Fatalf("21st key vouch: %v, want ErrVouchCap", err)
	}
	if err := st.AddKeyVouchCapped(ctx, "key_new", "carol", now, limit, day); err != nil {
		t.Fatalf("another voucher: %v", err)
	}
	if err := st.RevokeVouch(ctx, VouchSubjectKey, given, "alice", now); err != nil {
		t.Fatal(err)
	}
	if err := st.AddKeyVouchCapped(ctx, "key_new", "alice", now, limit, day); !errors.Is(err, ErrVouchDayCap) {
		t.Fatalf("a revoke the same day: %v, want ErrVouchDayCap", err)
	}
	later := now.Add(25 * time.Hour)
	if err := st.AddKeyVouchCapped(ctx, "key_new", "alice", later, limit, day); err != nil {
		t.Fatalf("after a revoke and the 24 hours: %v", err)
	}
	if err := st.AddKeyVouchCapped(ctx, given, "alice", later, limit, day); !errors.Is(err, ErrVouchCap) {
		t.Fatalf("giving a revoked vouch again at the cap: %v, want ErrVouchCap", err)
	}
}
