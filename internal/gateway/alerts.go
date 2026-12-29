package gateway

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/past5/communitytokens.org/internal/store"
	"github.com/past5/communitytokens.org/web"
)

// The mails that tell the steward what waits (ADR 0090). The gateway writes them into a folder (mailbox.go).
// When they go follows the rules of Prometheus Alertmanager, and has their names.

const (
	alertGroupWait     = 30 * time.Second // from the first new version to its mail, so that a burst makes one
	alertGroupInterval = 15 * time.Minute // from one mail to the next
	alertRepeat        = 24 * time.Hour   // until the one reminder of a version that still waits
	alertCeiling       = 12               // mails in any 24 hours
	alertNamed         = 5                // entries that a mail names; it counts the rest

	stewardEvery = 10 * time.Second // how often the gateway looks
)

// StartSteward looks after the steward's desk until the hub closes: it mails what waits, and deletes what a
// decision dropped once Undo is over, places in front that ended and sessions that are over. The last three
// it does without ShowcaseEntries too, for a gateway that took entries once.
func (g *Gateway) StartSteward(ctx context.Context) {
	if !g.hub.conns.enter() {
		return
	}
	ctx = context.WithoutCancel(ctx)
	if g.ShowcaseEntries && !(mailbox{g.AlertDir}).on() {
		g.hub.logf("showcase alerts: there is no folder for mails, so the steward gets none")
	}
	go func() {
		defer g.hub.conns.wg.Done()
		told := g.now()
		for {
			if err := g.st.PruneDesk(ctx, g.now()); err != nil {
				g.hub.logf("desk: %v; what is over stays until the next look", err)
			}
			if err := g.alertSteward(ctx); err != nil {
				g.hub.logf("showcase alerts: %v; the next look tries again", err)
			}
			if now := g.now(); now.Sub(told) >= time.Hour {
				told = now
				mailbox{g.AlertDir}.prune(now)
				if d := g.steward.made(); d != nil {
					if n := d.refused.Swap(0); n > 0 {
						g.hub.logf("desk: %d tries to open it did not pass in the last hour", n)
					}
				}
			}
			select {
			case <-g.hub.quit:
				return
			case <-g.hub.After(stewardEvery):
			}
		}
	}()
}

// alertSteward writes one mail when one is due.
func (g *Gateway) alertSteward(ctx context.Context) error {
	box, now := mailbox{g.AlertDir}, g.now()
	if !g.ShowcaseEntries || !box.on() {
		return nil // whatever waits has its mail once there is a folder
	}
	queue, err := g.st.ShowcaseQueue(ctx)
	if err != nil || len(queue) == 0 {
		return err
	}
	had, err := g.st.ShowcaseAlerts(ctx)
	if err != nil {
		return err
	}
	var fresh, late []store.ShowcaseEntry // the oldest first, as the queue is
	for _, e := range queue {
		switch a, ok := had[e.Revision]; {
		case !ok:
			fresh = append(fresh, e)
		case a.RemindedAt.IsZero() && now.Sub(a.SentAt) >= alertRepeat:
			late = append(late, e)
		}
	}
	about, reminder := fresh, false
	if len(fresh) == 0 || now.Sub(fresh[0].SentAt) < alertGroupWait {
		about, reminder = late, true
	}
	if len(about) == 0 {
		return nil
	}
	times, err := g.st.ShowcaseMailTimes(ctx, now.Add(-24*time.Hour+1))
	if err != nil {
		return err
	}
	if n := len(times); n >= alertCeiling || n > 0 && now.Sub(times[n-1]) < alertGroupInterval {
		return nil
	}
	m, err := g.alertMail(ctx, about, reminder)
	if err != nil {
		return err
	}
	if len(times) == alertCeiling-1 {
		m.Text += fmt.Sprintf("\nThis is the last mail for now: at most %d go out in 24 hours. The next can come %s.\n", alertCeiling, deskTime(times[0].Add(24*time.Hour), now))
	}
	// The mail first: when the note of it fails, or the gateway stops between the two, the next look writes the
	// same file again, and at worst a mail comes twice.
	if err := box.put(m); err != nil {
		return err
	}
	revisions := make([]string, len(about))
	for i, e := range about {
		revisions[i] = e.Revision
	}
	if err := g.st.MarkShowcaseAlerts(ctx, revisions, now, reminder); err != nil {
		return err
	}
	g.hub.logf("showcase alerts: a mail about %d of the versions that wait", len(about))
	return nil
}

// alertMail writes the mail about these versions. Our own words and links come first, and the maker's stand
// behind a mark, as mail quotes another person, with whatever could turn into a link broken.
func (g *Gateway) alertMail(ctx context.Context, about []store.ShowcaseEntry, reminder bool) (mail, error) {
	desk := g.hostURL(g.deskHost())
	var b strings.Builder
	kind, names := "new", len(about)
	if reminder {
		kind = "reminder"
	}
	m := mail{Name: kind + "-" + strings.ReplaceAll(about[0].Revision, "_", "-")}
	lives := make([]store.ShowcaseEntry, len(about))
	for i, e := range about {
		live, err := g.st.LiveShowcaseEntry(ctx, e.Name)
		if err != nil && !errors.Is(err, store.ErrNoRows) {
			return m, err
		}
		lives[i] = live
	}
	what := func(i int) string {
		if lives[i].Revision != "" {
			return "a change to a live " + web.KindOf(lives[i].Kind).Noun
		}
		return "a new " + web.KindOf(about[i].Kind).Noun
	}
	subject := ""
	switch {
	case reminder && names == 1:
		subject = "an entry still waits"
		b.WriteString("An entry has waited for your answer for a day.\n")
	case reminder:
		subject = fmt.Sprintf("%d entries still wait", names)
		fmt.Fprintf(&b, "%d entries have waited for your answer for a day.\n", names)
	case names == 1:
		subject = what(0) + " waits"
		b.WriteString(capital(what(0)) + " waits for you on the Showcase.\n")
	default:
		subject = fmt.Sprintf("%d new entries wait", names)
		fmt.Fprintf(&b, "%d new entries wait for you on the Showcase.\n", names)
	}
	m.Subject = "Community Tokens Showcase: " + subject
	for i, e := range about[:min(names, alertNamed)] {
		if names == 1 {
			b.WriteString("\nLook at it and decide:\n")
		} else {
			fmt.Fprintf(&b, "\n%d. %s:\n", i+1, capital(what(i)))
		}
		b.WriteString(desk + "/e/" + e.Revision + "\n\n")
		alertEntry(&b, e, lives[i])
	}
	if more := names - alertNamed; more > 0 {
		fmt.Fprintf(&b, "\nAnd %d more, which the desk shows. It opens at\n%s/\n", more, desk)
	}
	b.WriteString("\nOpening the link decides nothing. A device that is not signed in asks for your passkey.\n")
	m.Text = b.String()
	return m, nil
}

func alertEntry(b *strings.Builder, e, live store.ShowcaseEntry) {
	costs, pool := "It costs nothing, the maker says.", "The maker claims no community computers."
	if e.Paid {
		costs = "It costs money, the maker says."
	}
	if e.ClaimsPool {
		pool = "The maker claims community computers."
	}
	fmt.Fprintf(b, "%s %s\n", costs, pool)
	for _, c := range entryChecks(e, live) {
		b.WriteString("Check: " + defang(c.Text) + ".\n")
	}
	b.WriteString("\nWhat the maker typed. Links in it are broken on purpose:\n")
	for _, f := range [][2]string{{"Title", cleanEntryLine(e.Title)}, {"By", cleanEntryLine(e.By)}, {"Line", cleanEntryLine(e.Line)}, {"Opens", asciiAddress(e.Address)},
		{"Trailer", asciiAddress(e.Trailer)}, {"Shop", asciiAddress(e.Shop)}} {
		if f[1] != "" || f[0] != "Trailer" && f[0] != "Shop" {
			b.WriteString("> " + f[0] + ": " + defang(f[1]) + "\n")
		}
	}
}

func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// defang breaks whatever a mail program would make a link of, as security teams write the addresses that they
// warn of. The full stops of other scripts and sizes count as one, since browsers read them so.
func defang(s string) string {
	runes := []rune(strings.ReplaceAll(s, "://", "[:]//"))
	stop := func(r rune) bool { return slices.Contains([]rune{'.', 0x2024, 0x3002, 0xfe52, 0xff0e, 0xff61}, r) }
	var b strings.Builder
	for i, r := range runes {
		next := i+1 < len(runes) && !unicode.IsSpace(runes[i+1])
		switch {
		case stop(r) && i > 0 && !unicode.IsSpace(runes[i-1]) && next:
			b.WriteString("[.]")
		case r == '@', r == 0xff20:
			b.WriteString("[@]")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
