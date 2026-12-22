package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/past5/communitytokens.org/internal/badges"
	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

// Rule badges are decided in one place, checkBadges, from what the gateway records: the ledger,
// the box's card and enrollments, and its connection history. It runs when one of those changes
// for a box: after a served call (the proxy), when a card arrives and when a connection closes
// (the hub), after Confirm (enrollment), and for every box in the sweep, once when the gateway
// starts and every 10 minutes after. An award carries the time its rule was first met as far as
// the records show, else the time it was found. Admin badges are granted only over SSH (Admin).

// badgeSweepEvery is how often the sweep checks every box: an open connection's time online grows
// with nothing else to check it at.
const badgeSweepEvery = 10 * time.Minute

// rule reports whether box b meets a rule badge's rule, given the badge's parameters p, and since
// when. now is the hub's clock.
type rule func(ctx context.Context, g *Gateway, b store.Box, p map[string]int, now time.Time) (time.Time, bool, error)

// rules holds the rule of every rule badge in the manifest, by badge id.
var rules = map[string]rule{
	"compute-provider":    callsRule,
	"genesis-member":      genesisRule,
	"gpu-contributor":     gpuRule,
	"network-node":        onlineRule,
	"public-ai-supporter": callsRule,
	"friend-bringer":      referralRule,
}

// checkBadges awards box every rule badge whose rule its records now meet. It skips a badge the box
// has a row for, revoked ones included, so a revoke sticks. A box that no longer exists has none.
// When box was referred by another box, it also checks that referrer's rule badges so Friend
// Bringer lands as soon as the referred box serves its first counted call.
func (g *Gateway) checkBadges(ctx context.Context, box string) {
	ref, err := g.awardRules(ctx, box)
	if err != nil {
		log.Printf("box %s: badges: %v", box, err) //nolint:gosec // G706: box is an enrolled box's name, which passed boxNameRule (lowercase letters, digits and hyphens), or passed validBoxName in the proxy; err comes from the store
		return
	}
	if ref != "" && ref != box {
		if _, err := g.awardRules(ctx, ref); err != nil {
			log.Printf("box %s: badges: %v", ref, err) //nolint:gosec // G706: ref is an enrolled box's name from boxes.referred_by; err comes from the store
		}
	}
}

func (g *Gateway) awardRules(ctx context.Context, name string) (string, error) {
	b, err := g.st.GetBox(ctx, name)
	if errors.Is(err, store.ErrNoRows) {
		return "", nil // released since
	}
	if err != nil {
		return "", err
	}
	rows, err := g.st.AwardRows(ctx, name)
	if err != nil {
		return "", err
	}
	held := map[string]bool{}
	for _, a := range rows {
		held[a.Badge] = true
	}
	now := g.now()
	for _, bd := range badges.All() {
		r := rules[bd.ID]
		if bd.Kind != badges.KindRule || r == nil || held[bd.ID] {
			continue
		}
		at, met, err := r(ctx, g, b, bd.Params, now)
		if err != nil {
			return "", fmt.Errorf("%s: %w", bd.ID, err)
		}
		if !met {
			continue
		}
		added, err := g.st.Award(ctx, store.Award{Box: name, Badge: bd.ID, AwardedAt: at, Source: store.SourceRule})
		if err != nil {
			return "", fmt.Errorf("%s: %w", bd.ID, err)
		}
		if added {
			log.Printf("box %s: earned %s", name, bd.ID) //nolint:gosec // G706: name is an enrolled box's name, which passed boxNameRule (lowercase letters, digits and hyphens); bd.ID is from the compiled-in manifest
		}
	}
	return b.ReferredBy, nil
}

// callsRule: the box has answered p["calls"] counted calls, since the moment the last of those
// finished.
func callsRule(ctx context.Context, g *Gateway, b store.Box, p map[string]int, _ time.Time) (time.Time, bool, error) {
	_, nth, _, err := g.st.CountedCalls(ctx, b.Name, p["calls"])
	if err != nil || nth == nil {
		return time.Time{}, false, err
	}
	return *nth, true, nil
}

// genesisRule: the box was enrolled by the end of the date in p, Vancouver time; since it was
// enrolled.
func genesisRule(_ context.Context, _ *Gateway, b store.Box, p map[string]int, _ time.Time) (time.Time, bool, error) {
	return b.CreatedAt, b.CreatedAt.Before(dayAfter(p)), nil
}

// dayAfter is the start of the day after the date in p (year, month, day) in Vancouver, as the
// gateway's embedded zone gives it.
func dayAfter(p map[string]int) time.Time {
	return time.Date(p["year"], time.Month(p["month"]), p["day"]+1, 0, 0, 0, 0, vancouver)
}

// gpuRule: the box's card reports a GPU, by name or by its cores, that does a shared model's work
// (proto.Card.ServesOnGPU, ADR 0043): a box whose every model runs on the CPU earns none. It dates from the Confirm of the
// first enrollment since the box was created whose card reported one; else from now, when the card
// that reports it arrived.
func gpuRule(ctx context.Context, g *Gateway, b store.Box, _ map[string]int, now time.Time) (time.Time, bool, error) {
	if !reportsGPU(b.CardJSON) {
		return time.Time{}, false, nil
	}
	es, err := g.st.ConfirmedEnrollments(ctx, b.Name)
	if err != nil {
		return time.Time{}, false, err
	}
	for _, e := range es {
		confirmed := e.ExpiresAt.Add(-enrollTTL) // Confirm opens a box token window of enrollTTL
		if !confirmed.Before(b.CreatedAt) && reportsGPU(e.MachineJSON) {
			return confirmed, true, nil
		}
	}
	return now, true, nil
}

func reportsGPU(cardJSON string) bool {
	var c proto.Card
	if cardJSON == "" || json.Unmarshal([]byte(cardJSON), &c) != nil {
		return false
	}
	return c.ServesOnGPU()
}

// onlineRule: the box's connections add up to p["hours"], an open one counted up to now; since the
// moment the total reached it.
func onlineRule(ctx context.Context, g *Gateway, b store.Box, p map[string]int, now time.Time) (time.Time, bool, error) {
	_, at, err := g.st.OnlineSeconds(ctx, b.Name, time.Duration(p["hours"])*time.Hour, now)
	if err != nil || at == nil {
		return time.Time{}, false, err
	}
	return *at, true, nil
}

// referralRule: at least p["referrals"] boxes enrolled through b's invite link have answered a
// counted call, since the moment the p["referrals"]-th such box finished its first counted call.
func referralRule(ctx context.Context, g *Gateway, b store.Box, p map[string]int, _ time.Time) (time.Time, bool, error) {
	_, nth, err := g.st.ActivatedReferrals(ctx, b.Name, p["referrals"])
	if err != nil || nth == nil {
		return time.Time{}, false, err
	}
	return *nth, true, nil
}
