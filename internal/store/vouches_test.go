package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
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
