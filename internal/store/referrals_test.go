package store

import (
	"testing"
	"time"
)

// TestReferralEnrollmentAndPreservation verifies referred_by persists on new boxes for active
// referrers, drops self-referrals, unknown or disabled referrers, and stays intact across
// re-enrollments.
func TestReferralEnrollmentAndPreservation(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	t0 := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)

	must(t, s.InsertBox(ctx, Box{Name: "kk-box", OwnerKeyID: "owner-kk", CreatedAt: t0}))
	must(t, s.InsertBox(ctx, Box{Name: "disabled-box", OwnerKeyID: "owner-dis", CreatedAt: t0, Disabled: true}))

	confirm := func(code, box, referredBy, proof string, now time.Time) {
		t.Helper()
		inv := "inv-" + code
		must(t, s.InsertInvite(ctx, inv, ""))
		must(t, s.InsertEnrollment(ctx, Enrollment{
			Code:       code,
			Box:        box,
			State:      "waiting",
			ExpiresAt:  now.Add(10 * time.Minute),
			Invite:     inv,
			Proof:      proof,
			ReferredBy: referredBy,
		}))
		must(t, s.RedeemEnrollment(ctx, code, "rs-"+code, "ch-"+code, `{"hostname":"h"}`, proof, now))
		_, _, err := s.ConfirmEnrollment(ctx, Confirm{
			Code:       code,
			MachineID:  "m-" + code,
			OwnerKey:   Key{ID: "owner-" + code, Hash: "h-" + code, CreatedAt: now},
			TokenUntil: now.Add(10 * time.Minute),
			Now:        now,
		})
		must(t, err)
	}

	// Valid referrer persists on initial enrollment.
	confirm("c-pal", "pal-box", "kk-box", "", t0.Add(time.Minute))
	pal, err := s.GetBox(ctx, "pal-box")
	must(t, err)
	if pal.ReferredBy != "kk-box" {
		t.Fatalf("pal-box referred_by = %q, want kk-box", pal.ReferredBy)
	}

	// Re-enrolling pal-box with an empty or different referrer preserves kk-box.
	confirm("c-pal-re1", "pal-box", "", pal.OwnerKeyID, t0.Add(2*time.Minute))
	pal, err = s.GetBox(ctx, "pal-box")
	must(t, err)
	if pal.ReferredBy != "kk-box" {
		t.Fatalf("pal-box referred_by after empty re-enroll = %q, want kk-box", pal.ReferredBy)
	}

	must(t, s.InsertBox(ctx, Box{Name: "other-box", OwnerKeyID: "owner-other", CreatedAt: t0}))
	confirm("c-pal-re2", "pal-box", "other-box", pal.OwnerKeyID, t0.Add(3*time.Minute))
	pal, err = s.GetBox(ctx, "pal-box")
	must(t, err)
	if pal.ReferredBy != "kk-box" {
		t.Fatalf("pal-box referred_by after changed re-enroll = %q, want kk-box", pal.ReferredBy)
	}

	// Self-referral, unknown referrer, and disabled referrer are ignored cleanly.
	for _, tc := range []struct {
		code, box, ref string
	}{
		{"c-self", "self-box", "self-box"},
		{"c-unknown", "unk-box", "nobody-box"},
		{"c-disabled", "dis-ref-box", "disabled-box"},
	} {
		confirm(tc.code, tc.box, tc.ref, "", t0.Add(4*time.Minute))
		got, err := s.GetBox(ctx, tc.box)
		must(t, err)
		if got.ReferredBy != "" {
			t.Errorf("%s (ref %q) persisted referred_by = %q, want empty", tc.box, tc.ref, got.ReferredBy)
		}
	}
}

// TestActivatedReferrals checks that ActivatedReferrals counts only enabled, non-test referred
// boxes created at or after the referrer that answered at least one counted (2xx, non-test,
// non-owner) call, ordered by each referred box's first counted call finish time.
func TestActivatedReferrals(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	t0 := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)

	must(t, s.InsertBox(ctx, Box{Name: "kk-box", OwnerKeyID: "owner-kk", CreatedAt: t0}))
	must(t, s.InsertBox(ctx, Box{Name: "pal-one", OwnerKeyID: "owner-p1", CreatedAt: t0.Add(time.Minute), ReferredBy: "kk-box"}))
	must(t, s.InsertBox(ctx, Box{Name: "pal-two", OwnerKeyID: "owner-p2", CreatedAt: t0.Add(2 * time.Minute), ReferredBy: "kk-box"}))
	must(t, s.InsertBox(ctx, Box{Name: "test-pal", OwnerKeyID: "owner-tp", CreatedAt: t0.Add(2 * time.Minute), ReferredBy: "kk-box"}))
	must(t, s.InsertBox(ctx, Box{Name: "old-pal", OwnerKeyID: "owner-old", CreatedAt: t0.Add(-time.Hour), ReferredBy: "kk-box"}))
	must(t, s.InsertBox(ctx, Box{Name: "off-pal", OwnerKeyID: "owner-off", CreatedAt: t0.Add(time.Minute), ReferredBy: "kk-box", Disabled: true}))

	// Calls that must not activate a referral: owner call, error call, test call, test box,
	// disabled referred box, and box predating the referrer.
	for _, u := range []Usage{
		{ID: "u-own", TS: t0.Add(5 * time.Minute), Box: "pal-one", KeyID: "owner-p1", DurationMS: 200, Status: 200},
		{ID: "u-err", TS: t0.Add(6 * time.Minute), Box: "pal-one", KeyID: "k-consumer", DurationMS: 200, Status: 503},
		{ID: "u-test", TS: t0.Add(7 * time.Minute), Box: "pal-one", KeyID: "k-consumer", DurationMS: 200, Status: 200, Test: true},
		{ID: "u-testbox", TS: t0.Add(8 * time.Minute), Box: "test-pal", KeyID: "k-consumer", DurationMS: 200, Status: 200},
		{ID: "u-old", TS: t0.Add(9 * time.Minute), Box: "old-pal", KeyID: "k-consumer", DurationMS: 200, Status: 200},
		{ID: "u-off", TS: t0.Add(10 * time.Minute), Box: "off-pal", KeyID: "k-consumer", DurationMS: 200, Status: 200},
	} {
		must(t, s.InsertUsage(ctx, u))
	}
	if n, nth, err := s.ActivatedReferrals(ctx, "kk-box", 1); err != nil || n != 0 || nth != nil {
		t.Fatalf("before consumer call: (%d, %v, %v), want (0, nil, nil)", n, nth, err)
	}

	// pal-two finishes its first consumer call at t0+20m+350ms; pal-one finishes later at t0+25m+100ms.
	p2TS := t0.Add(20 * time.Minute)
	p1TS := t0.Add(25 * time.Minute)
	must(t, s.InsertUsage(ctx, Usage{ID: "u-p2-1", TS: p2TS, Box: "pal-two", KeyID: "k-consumer", DurationMS: 350, Status: 200}))
	must(t, s.InsertUsage(ctx, Usage{ID: "u-p2-2", TS: p2TS.Add(time.Minute), Box: "pal-two", KeyID: "k-consumer", DurationMS: 100, Status: 200}))
	must(t, s.InsertUsage(ctx, Usage{ID: "u-p1-1", TS: p1TS, Box: "pal-one", KeyID: "k-consumer", DurationMS: 100, Status: 200}))

	wantFirst := p2TS.Add(350 * time.Millisecond)
	wantSecond := p1TS.Add(100 * time.Millisecond)
	if n, nth, err := s.ActivatedReferrals(ctx, "kk-box", 1); err != nil || n != 2 || nth == nil || !nth.Equal(wantFirst) {
		t.Fatalf("1st activated referral: (%d, %v, %v), want (2, %v, nil)", n, nth, err, wantFirst)
	}
	if n, nth, err := s.ActivatedReferrals(ctx, "kk-box", 2); err != nil || n != 2 || nth == nil || !nth.Equal(wantSecond) {
		t.Fatalf("2nd activated referral: (%d, %v, %v), want (2, %v, nil)", n, nth, err, wantSecond)
	}
	if n, nth, err := s.ActivatedReferrals(ctx, "kk-box", 3); err != nil || n != 2 || nth != nil {
		t.Fatalf("3rd activated referral: (%d, %v, %v), want (2, nil, nil)", n, nth, err)
	}
}
